package intake

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/notify"
	"github.com/KaaS-team/factory/internal/proof"
	"github.com/KaaS-team/factory/internal/risk"
)

const actionSecret = "slack-signing-fixture"

var (
	tokenKey    = []byte("token-key-fixture")
	actionClock = time.Unix(1_800_000_000, 0)
)

// heads is a fake forge: the current head SHA of the one PR.
type heads string

func (h *heads) Head(context.Context, string, int) (string, error) { return string(*h), nil }

// strictPolicy auto-merges no risk class, so every PR needs a person.
type strictPolicy struct{}

func (strictPolicy) Evaluate(context.Context, contract.PolicyRequest) contract.Decision {
	return contract.Decision{Reason: contract.ReasonPolicyNotAllowlisted}
}
func (strictPolicy) Budgets() []contract.BudgetLimit { return nil }

// buttons sends an approval through notify.Slack to a fixture webhook and returns the button values
// by action id, exactly as Slack echoes them back on a click.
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
func click(user, action, value string, at time.Time, secret string) *http.Request {
	payload, _ := json.Marshal(map[string]any{
		"type":    "block_actions",
		"user":    map[string]string{"id": user},
		"actions": []map[string]string{{"action_id": action, "value": value}},
	})
	body := url.Values{"payload": {string(payload)}}.Encode()
	r := httptest.NewRequest(http.MethodPost, "/slack/actions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Slack-Request-Timestamp", strconv.FormatInt(at.Unix(), 10))
	r.Header.Set("X-Slack-Signature", SignSlack(secret, at, []byte(body)))
	return r
}

// fixture is a merge queue guard and attention store with one PR held for merge approval.
type fixture struct {
	store *attention.Store
	guard *mergeq.Guard
	item  attention.Item
	head  heads
}

func newFixture(t *testing.T, head string) *fixture {
	t.Helper()
	store, err := attention.Open("")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{store: store, head: heads(head)}
	f.guard = &mergeq.Guard{Policy: strictPolicy{}, Attention: store, Facts: func(context.Context, mergeq.Entry) (mergeq.Facts, error) {
		return mergeq.Facts{Proof: proof.Evidence{GateKnown: true, GateGreen: true}, Change: risk.Change{Files: []risk.File{{Path: "internal/x.go", Added: 5}}}}, nil
	}}
	l := f.land(t)
	if l.Land || l.Kind != attention.MergeApproval {
		t.Fatalf("fixture PR lands without approval: %+v", l)
	}
	if f.item, err = store.Raise(l.Kind, "T1", l.Reason); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) land(t *testing.T) mergeq.Landing {
	t.Helper()
	l, err := f.guard.Check(context.Background(), mergeq.Entry{ID: "T1", Head: string(f.head)})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (f *fixture) handler(t *testing.T) *SlackActions {
	t.Helper()
	r := notify.Resolver{Items: f.store, Heads: &f.head, Allowed: func(who string) bool { return who == "slack:U1" }}
	h, err := NewSlackActions(actionSecret, tokenKey, r, func() time.Time { return actionClock })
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
	f := newFixture(t, "abc123def456")
	b := buttons(t, notify.Approval{Item: f.item.ID, Repo: "o/r", PR: 12, SHA: "abc123def456"})
	code, body := serve(f.handler(t), click("U1", notify.ActionApprove, b[notify.ActionApprove], actionClock, actionSecret))
	if code != http.StatusOK || !strings.Contains(body, "approved o/r#12 at abc123def456") {
		t.Fatalf("code %d body %s", code, body)
	}
	if l := f.land(t); !l.Land {
		t.Fatalf("the merge queue guard still holds the PR: %+v", l)
	}
	if open, _ := f.store.Open(context.Background()); len(open) != 0 {
		t.Fatalf("the web inbox still shows %+v", open)
	}
}

func TestSlackRejectDoesNotMerge(t *testing.T) {
	f := newFixture(t, "abc")
	b := buttons(t, notify.Approval{Item: f.item.ID, Repo: "o/r", PR: 12, SHA: "abc"})
	code, _ := serve(f.handler(t), click("U1", notify.ActionReject, b[notify.ActionReject], actionClock, actionSecret))
	if code != http.StatusOK || f.land(t).Land {
		t.Fatalf("code %d, lands after reject", code)
	}
}

func TestSlackRefusesWithoutMerging(t *testing.T) {
	approval := notify.Approval{Item: "a1", Repo: "o/r", PR: 12, SHA: "abc"}
	val := buttons(t, approval)[notify.ActionApprove]
	for name, tc := range map[string]struct {
		head string
		req  *http.Request
		code int
	}{
		"bad signature":  {"abc", click("U1", notify.ActionApprove, val, actionClock, "wrong"), http.StatusUnauthorized},
		"replayed":       {"abc", click("U1", notify.ActionApprove, val, actionClock.Add(-6*time.Minute), actionSecret), http.StatusUnauthorized},
		"stranger":       {"abc", click("U9", notify.ActionApprove, val, actionClock, actionSecret), http.StatusForbidden},
		"pushed since":   {"def", click("U1", notify.ActionApprove, val, actionClock, actionSecret), http.StatusConflict},
		"forged token":   {"abc", click("U1", notify.ActionApprove, approval.Token([]byte("guessed")), actionClock, actionSecret), http.StatusBadRequest},
		"unknown action": {"abc", click("U1", "other", val, actionClock, actionSecret), http.StatusBadRequest},
	} {
		f := newFixture(t, tc.head)
		if code, body := serve(f.handler(t), tc.req); code != tc.code || f.land(t).Land {
			t.Errorf("%s: code %d body %s, lands %v", name, code, body, f.land(t).Land)
		}
	}
}

// TestSlackRetryAndDismiss clicks the Retry and Dismiss buttons notify.Slack posts for an external
// failure item and checks they close it, with the same signature and allowlist checks.
func TestSlackRetryAndDismiss(t *testing.T) {
	for _, d := range []struct {
		id   string
		want attention.Action
	}{{notify.ActionRetry, attention.Retry}, {notify.ActionDismiss, attention.Dismiss}} {
		f := newFixture(t, "abc")
		it, err := f.store.Raise(attention.ExternalFailure, "T2", "CI provider is down")
		if err != nil {
			t.Fatal(err)
		}
		b := buttons(t, notify.Approval{Item: it.ID, Repo: "o/r", PR: 13, SHA: "abc", Actions: it.Actions})
		if _, ok := b[notify.ActionApprove]; ok || b[d.id] == "" {
			t.Fatalf("buttons %v", b)
		}
		h := f.handler(t)
		if code, _ := serve(h, click("U1", d.id, b[d.id], actionClock, "wrong")); code != http.StatusUnauthorized {
			t.Fatalf("%s bad signature: %d", d.id, code)
		}
		if code, _ := serve(h, click("U9", d.id, b[d.id], actionClock, actionSecret)); code != http.StatusForbidden {
			t.Fatalf("%s stranger: %d", d.id, code)
		}
		if code, _ := serve(h, click("U1", notify.ActionApprove, b[d.id], actionClock, actionSecret)); code != http.StatusBadRequest {
			t.Fatalf("approve with a %s token: %d", d.id, code)
		}
		code, body := serve(h, click("U1", d.id, b[d.id], actionClock, actionSecret))
		if code != http.StatusOK || !strings.Contains(body, string(d.want)+" recorded for o/r#13") {
			t.Fatalf("%s: code %d body %s", d.id, code, body)
		}
		open, _ := f.store.Open(context.Background())
		if len(open) != 1 || open[0].ID != f.item.ID || f.land(t).Land {
			t.Fatalf("%s: open %+v", d.id, open)
		}
	}
}

func TestNewSlackActionsRefusesEmptySecrets(t *testing.T) {
	if _, err := NewSlackActions("", tokenKey, notify.Resolver{}, nil); err == nil {
		t.Fatal("empty signing secret accepted")
	}
	if _, err := NewSlackActions(actionSecret, nil, notify.Resolver{}, nil); err == nil {
		t.Fatal("empty token key accepted")
	}
}
