package intake

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/notify"
)

var (
	signing  = []byte("slack-signing-fixture")
	tokenKey = []byte("token-key-fixture")
	clock    = time.Unix(1_800_000_000, 0)
)

// fakePR is one open PR; Merge refuses a head other than the current one, as GitHub's sha parameter does.
type fakePR struct {
	head   string
	merged string
}

func (f *fakePR) Head(context.Context, string, int) (string, error) { return f.head, nil }
func (f *fakePR) Merge(_ context.Context, _ string, _ int, sha string) error {
	if sha != f.head {
		return errors.New("head moved")
	}
	f.merged = sha
	return nil
}

// buttons sends an approval through notify.Slack to a fixture webhook and returns the button values
// by action id, exactly as Slack would echo them back on a click.
func buttons(t *testing.T, a notify.Approval) map[string]string {
	t.Helper()
	var posted struct {
		Blocks []struct {
			Elements []struct {
				ActionID string `json:"action_id"`
				Value    string `json:"value"`
			} `json:"elements"`
		} `json:"blocks"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &posted)
	}))
	defer srv.Close()
	msg := notify.Message{Kind: notify.KindApproval, Title: "Merge?", Approval: &a}
	if err := (notify.Slack{WebhookURL: srv.URL, TokenKey: tokenKey}).Notify(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, b := range posted.Blocks {
		for _, e := range b.Elements {
			out[e.ActionID] = e.Value
		}
	}
	return out
}

// click is a signed Slack block_actions request, as Slack's interactivity endpoint sends it.
func click(t *testing.T, user, action, value string, at time.Time, secret []byte) *http.Request {
	t.Helper()
	payload, _ := json.Marshal(map[string]any{
		"type":    "block_actions",
		"user":    map[string]string{"id": user},
		"actions": []map[string]string{{"action_id": action, "value": value}},
	})
	body := url.Values{"payload": {string(payload)}}.Encode()
	ts := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("v0:" + ts + ":" + body))
	r := httptest.NewRequest(http.MethodPost, "/slack/interactivity", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return r
}

func handler(t *testing.T, pr *fakePR) *Slack {
	t.Helper()
	h, err := NewSlack(signing, tokenKey, notify.Resolver{PRs: pr, Allowed: func(who string) bool { return who == "slack:U1" }}, func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func serve(h http.Handler, r *http.Request) (int, string) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func TestSlackApprovalMergesThePR(t *testing.T) {
	pr := &fakePR{head: "abc123def456"}
	b := buttons(t, notify.Approval{Repo: "o/r", PR: 12, SHA: pr.head})
	code, body := serve(handler(t, pr), click(t, "U1", notify.ActionApprove, b[notify.ActionApprove], clock, signing))
	if code != http.StatusOK || pr.merged != "abc123def456" || !strings.Contains(body, "approved o/r#12 at abc123def456") {
		t.Fatalf("code %d body %s merged %q", code, body, pr.merged)
	}
}

func TestSlackRejectDoesNotMerge(t *testing.T) {
	pr := &fakePR{head: "abc"}
	b := buttons(t, notify.Approval{Repo: "o/r", PR: 12, SHA: "abc"})
	code, _ := serve(handler(t, pr), click(t, "U1", notify.ActionReject, b[notify.ActionReject], clock, signing))
	if code != http.StatusOK || pr.merged != "" {
		t.Fatalf("code %d merged %q", code, pr.merged)
	}
}

func TestSlackRefusesWithoutMerging(t *testing.T) {
	val := buttons(t, notify.Approval{Repo: "o/r", PR: 12, SHA: "abc"})[notify.ActionApprove]
	forged := notify.Approval{Repo: "o/r", PR: 12, SHA: "abc"}.Token([]byte("guessed"))
	for name, tc := range map[string]struct {
		head string
		req  *http.Request
		code int
	}{
		"bad signature":  {"abc", click(t, "U1", notify.ActionApprove, val, clock, []byte("wrong")), http.StatusUnauthorized},
		"replayed":       {"abc", click(t, "U1", notify.ActionApprove, val, clock.Add(-MaxSkew-time.Second), signing), http.StatusUnauthorized},
		"stranger":       {"abc", click(t, "U9", notify.ActionApprove, val, clock, signing), http.StatusForbidden},
		"pushed since":   {"def", click(t, "U1", notify.ActionApprove, val, clock, signing), http.StatusConflict},
		"forged token":   {"abc", click(t, "U1", notify.ActionApprove, forged, clock, signing), http.StatusBadRequest},
		"unknown action": {"abc", click(t, "U1", "other", val, clock, signing), http.StatusBadRequest},
	} {
		pr := &fakePR{head: tc.head}
		if code, body := serve(handler(t, pr), tc.req); code != tc.code || pr.merged != "" {
			t.Errorf("%s: code %d body %s merged %q", name, code, body, pr.merged)
		}
	}
}

func TestNewSlackRefusesEmptySecrets(t *testing.T) {
	if _, err := NewSlack(nil, tokenKey, notify.Resolver{}, nil); err == nil {
		t.Fatal("empty signing secret accepted")
	}
	if _, err := NewSlack(signing, nil, notify.Resolver{}, nil); err == nil {
		t.Fatal("empty token key accepted")
	}
}
