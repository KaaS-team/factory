package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"reflect"
	"strings"
	"testing"
)

// capture is a fixture endpoint that records one request.
type capture struct {
	path string
	hdr  http.Header
	raw  []byte
	json map[string]any
}

func fixture(t *testing.T, status int) (*httptest.Server, *capture) {
	t.Helper()
	c := &capture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.path, c.hdr = r.URL.Path, r.Header.Clone()
		c.raw, _ = io.ReadAll(r.Body)
		_ = json.Unmarshal(c.raw, &c.json)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, c
}

var alert = Message{Kind: KindStalled, Severity: Warning, Ticket: "42", Title: "Ticket 42 has stalled", Text: "token ghp_" + strings.Repeat("a", 36)}

func TestSlackPostsTextAndApprovalButtons(t *testing.T) {
	srv, c := fixture(t, 200)
	key := []byte("k")
	a := &Approval{Item: "a1", Repo: "o/r", PR: 7, SHA: "abc123"}
	if err := (Slack{WebhookURL: srv.URL + "/hook", TokenKey: key}).Notify(context.Background(), Message{Kind: KindApproval, Title: "Merge o/r#7?", Approval: a}); err != nil {
		t.Fatal(err)
	}
	blocks := c.json["blocks"].([]any)
	if c.path != "/hook" || len(blocks) != 2 {
		t.Fatalf("path %q blocks %d", c.path, len(blocks))
	}
	els := blocks[1].(map[string]any)["elements"].([]any)
	ids := map[string]string{}
	for _, e := range els {
		m := e.(map[string]any)
		ids[m["action_id"].(string)] = m["value"].(string)
	}
	for _, id := range []string{ActionApprove, ActionReject} {
		got, err := ParseToken(key, ids[id])
		if err != nil || !reflect.DeepEqual(got, *a) {
			t.Fatalf("%s button carries %+v, %v", id, got, err)
		}
	}
	if err := (Slack{WebhookURL: srv.URL}).Notify(context.Background(), Message{Approval: a}); err == nil {
		t.Fatal("approval without a token key was sent")
	}
}

func TestEveryChannelRedactsSecrets(t *testing.T) {
	srv, c := fixture(t, 200)
	for _, n := range []Notifier{Slack{WebhookURL: srv.URL}, Telegram{BaseURL: srv.URL, Token: "T", ChatID: "1"}, Discord{WebhookURL: srv.URL}, Webhook{URL: srv.URL}, PagerDuty{URL: srv.URL, RoutingKey: "r"}} {
		if err := n.Notify(context.Background(), alert); err != nil {
			t.Fatalf("%s: %v", n.Name(), err)
		}
		if strings.Contains(string(c.raw), "ghp_aaaa") || !strings.Contains(string(c.raw), "stalled") {
			t.Fatalf("%s sent %s", n.Name(), c.raw)
		}
	}
}

func TestTelegramSendMessage(t *testing.T) {
	srv, c := fixture(t, 200)
	if err := (Telegram{BaseURL: srv.URL + "/", Token: "123:abc", ChatID: "-100"}).Notify(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	if c.path != "/bot123:abc/sendMessage" || c.json["chat_id"] != "-100" {
		t.Fatalf("path %q body %v", c.path, c.json)
	}
}

func TestTransportErrorHidesTokenURL(t *testing.T) {
	err := (Telegram{BaseURL: "http://127.0.0.1:1", Token: "SECRET-TOKEN", ChatID: "1"}).Notify(context.Background(), alert)
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("error %v", err)
	}
}

func TestDiscordDisablesMentions(t *testing.T) {
	srv, c := fixture(t, 204)
	if err := (Discord{WebhookURL: srv.URL}).Notify(context.Background(), Message{Title: "@everyone hi"}); err != nil {
		t.Fatal(err)
	}
	if p := c.json["allowed_mentions"].(map[string]any)["parse"].([]any); len(p) != 0 || c.json["content"] != "@everyone hi" {
		t.Fatalf("body %v", c.json)
	}
}

func TestWebhookSignsBody(t *testing.T) {
	srv, c := fixture(t, 200)
	if err := (Webhook{URL: srv.URL, Secret: []byte("s")}).Notify(context.Background(), alert); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("s"))
	mac.Write(c.raw)
	if c.hdr.Get(SignatureHeader) != "sha256="+hex.EncodeToString(mac.Sum(nil)) || c.json["kind"] != KindStalled || c.json["ticket"] != "42" {
		t.Fatalf("header %q body %v", c.hdr.Get(SignatureHeader), c.json)
	}
}

func TestPagerDutyTriggersWithDedupKey(t *testing.T) {
	srv, c := fixture(t, 202)
	if err := (PagerDuty{URL: srv.URL, RoutingKey: "rk"}).Notify(context.Background(), Message{Kind: KindFailures, Severity: Critical, Ticket: "9", Title: "Ticket 9 failed 3 times"}); err != nil {
		t.Fatal(err)
	}
	p := c.json["payload"].(map[string]any)
	if c.json["routing_key"] != "rk" || c.json["event_action"] != "trigger" || c.json["dedup_key"] != "factory/failures/9" || p["severity"] != "critical" || p["source"] != "factory" {
		t.Fatalf("body %v", c.json)
	}
}

func TestNon2xxIsAnError(t *testing.T) {
	srv, _ := fixture(t, 500)
	if err := (Discord{WebhookURL: srv.URL}).Notify(context.Background(), alert); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("error %v", err)
	}
}

func TestEmailBuildsMessageWithoutHeaderInjection(t *testing.T) {
	var got []byte
	var gotTo []string
	e := Email{Addr: "smtp:25", From: "f@x", To: []string{"a@x", "b@x"}, Send: func(addr string, _ smtp.Auth, from string, to []string, msg []byte) error {
		got, gotTo = msg, to
		return nil
	}}
	if err := e.Notify(context.Background(), Message{Title: "hi\r\nBcc: evil@x", Text: "body"}); err != nil {
		t.Fatal(err)
	}
	s := string(got)
	head, _, _ := strings.Cut(s, "\r\n\r\n")
	if len(gotTo) != 2 || strings.Contains(head, "\r\nBcc:") || !strings.Contains(s, "Subject: [factory] hi  Bcc: evil@x\r\n") || !strings.HasSuffix(s, "body\r\n") {
		t.Fatalf("message %q to %v", s, gotTo)
	}
	if err := (Email{}).Notify(context.Background(), alert); err == nil {
		t.Fatal("no recipients sent")
	}
}

type failing struct{ name string }

func (f failing) Name() string                        { return f.name }
func (failing) Notify(context.Context, Message) error { return io.ErrUnexpectedEOF }

func TestFanoutContinuesPastAFailure(t *testing.T) {
	srv, c := fixture(t, 200)
	err := Fanout{failing{"down"}, Discord{WebhookURL: srv.URL}}.Notify(context.Background(), alert)
	if err == nil || !strings.Contains(err.Error(), "down:") || c.raw == nil {
		t.Fatalf("error %v, sent %s", err, c.raw)
	}
}
