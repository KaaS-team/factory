package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/config"
)

// recorder is a fake chat or webhook endpoint that keeps every request body.
type recorder struct {
	mu     sync.Mutex
	bodies []string
}

func (r *recorder) server(t *testing.T) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.bodies = append(r.bodies, req.URL.Path+" "+string(b))
		r.mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(s.Close)
	return s
}

func (r *recorder) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.bodies, "\n")
}

func writeFactoryYAML(t *testing.T, body string) {
	t.Helper()
	if err := os.MkdirAll(".factory", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".factory/factory.yaml", []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestRunSendsAlertsToConfiguredChannels: `factory run` turns a stall and repeated failures into
// messages on every configured channel, with secrets from the environment only.
func TestRunSendsAlertsToConfiguredChannels(t *testing.T) {
	ev := []api.Event{
		{V: api.EventVersion, Kind: "stalled", Ticket: "7"},
		{V: api.EventVersion, Kind: "retried", Ticket: "8"},
		{V: api.EventVersion, Kind: "retried", Ticket: "8"},
		{V: api.EventVersion, Kind: "needs_human", Ticket: "8"},
	}
	use(t, &fakeControl{events: ev})
	var discord, hook, tg, pd recorder
	ds, hs, ts, ps := discord.server(t), hook.server(t), tg.server(t), pd.server(t)
	writeFactoryYAML(t, fmt.Sprintf("notify:\n  channels: [discord, webhook, telegram, pagerduty]\n  telegram_chat_id: \"42\"\n  telegram_api: %s\n  pagerduty_url: %s\n", ts.URL, ps.URL))
	t.Setenv(envDiscordWebhook, ds.URL)
	t.Setenv(envWebhookURL, hs.URL)
	t.Setenv(envWebhookSecret, "s3")
	t.Setenv(envTelegramToken, "tgtok")
	t.Setenv(envPagerDutyKey, "rk")
	if _, errOut, err := runCLI(t, "run", "--headless"); err != nil {
		t.Fatalf("%v: %s", err, errOut)
	}
	for name, r := range map[string]*recorder{"discord": &discord, "webhook": &hook, "telegram": &tg, "pagerduty": &pd} {
		got := r.all()
		if !strings.Contains(got, "Ticket 7 has stalled") || !strings.Contains(got, "Ticket 8 failed 3 times") {
			t.Errorf("%s got %q", name, got)
		}
	}
	if !strings.Contains(tg.all(), "/bottgtok/sendMessage") {
		t.Errorf("telegram path: %q", tg.all())
	}
}

// TestRunAlertsOnSensitiveFileChange: a push whose files match notify.sensitive sends one alert
// naming each matching file; a push that touches no listed file sends none, even a default-listed
// one once the list is configured (#765).
func TestRunAlertsOnSensitiveFileChange(t *testing.T) {
	ev := []api.Event{
		{V: api.EventVersion, Kind: "pushed", Ticket: "9", Data: map[string]any{"files": []string{"README.md", "secrets/db.yaml"}}},
		{V: api.EventVersion, Kind: "pushed", Ticket: "10", Data: map[string]any{"files": []string{"README.md", "internal/x.go", ".env"}}},
		{V: api.EventVersion, Kind: "pushed", Ticket: "9", Data: map[string]any{"files": []any{"secrets/db.yaml", "ops/run.sh"}}},
	}
	use(t, &fakeControl{events: ev})
	var hook recorder
	t.Setenv(envWebhookURL, hook.server(t).URL)
	writeFactoryYAML(t, "notify:\n  channels: [webhook]\n  sensitive: [secrets/, ops/*.sh]\n")
	if _, errOut, err := runCLI(t, "run", "--headless"); err != nil {
		t.Fatalf("%v: %s", err, errOut)
	}
	got := hook.all()
	if n := strings.Count(got, "changed a sensitive file"); n != 2 || !strings.Contains(got, "Ticket 9 changed") ||
		!strings.Contains(got, "secrets/db.yaml") || !strings.Contains(got, "ops/run.sh") {
		t.Fatalf("want two alerts for ticket 9, got %q", got)
	}
	if strings.Contains(got, "Ticket 10") || strings.Contains(got, "README.md") {
		t.Fatalf("alerted on a file not on the list: %q", got)
	}
}

// TestRunWithoutChannelsSendsNothing: notification is off unless notify.channels lists a channel,
// even when a channel's secret is in the environment.
func TestRunWithoutChannelsSendsNothing(t *testing.T) {
	use(t, &fakeControl{events: []api.Event{{V: api.EventVersion, Kind: "stalled", Ticket: "7"}}})
	var discord recorder
	t.Setenv(envDiscordWebhook, discord.server(t).URL)
	if _, _, err := runCLI(t, "run", "--headless"); err != nil {
		t.Fatal(err)
	}
	if got := discord.all(); got != "" {
		t.Fatalf("sent without config: %q", got)
	}
}

// TestRunRefusesChannelWithoutSecret: a listed channel whose env var is unset stops the command.
func TestRunRefusesChannelWithoutSecret(t *testing.T) {
	use(t, &fakeControl{})
	writeFactoryYAML(t, "notify:\n  channels: [slack, carrier_pigeon]\n")
	_, _, err := runCLI(t, "run", "--headless")
	if err == nil || !strings.Contains(err.Error(), envSlackWebhook) || !strings.Contains(err.Error(), "carrier_pigeon") {
		t.Fatalf("err = %v", err)
	}
}

func TestDoctorReportsNotifyChannels(t *testing.T) {
	env := map[string]string{envSlackWebhook: "https://example.invalid/h", envSlackSigning: "sig", envApprovalKey: "k"}
	get := func(k string) string { return env[k] }
	if r := notifyCheck(config.Notify{}, get); r.Status != statusPass || !strings.Contains(r.Detail, "no channel") {
		t.Fatalf("off: %+v", r)
	}
	if r := notifyCheck(config.Notify{Channels: []string{"slack"}}, get); r.Status != statusPass || !strings.Contains(r.Detail, "channels: slack") || !strings.Contains(r.Detail, "approvals on") {
		t.Fatalf("slack: %+v", r)
	}
	if r := notifyCheck(config.Notify{Channels: []string{"discord"}}, get); r.Status != statusFail || !strings.Contains(r.Detail, envDiscordWebhook) {
		t.Fatalf("discord without secret: %+v", r)
	}
	if strings.Contains(fmt.Sprint(notifyCheck(config.Notify{Channels: []string{"slack"}}, get)), "example.invalid") {
		t.Fatal("doctor printed a secret")
	}
}

// slackClick builds a signed Slack interactivity request for one button.
func slackClick(t *testing.T, secret, action, value, user string) *http.Request {
	t.Helper()
	p, _ := json.Marshal(map[string]any{"type": "block_actions", "user": map[string]string{"id": user},
		"actions": []map[string]string{{"action_id": action, "value": value}}})
	body := url.Values{"payload": {string(p)}}.Encode()
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + ts + ":" + body))
	req := httptest.NewRequest(http.MethodPost, slackActionsPath, strings.NewReader(body))
	req.Header.Set("X-Slack-Request-Timestamp", ts)
	req.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return req
}

// TestServeSlackApprovalRoundTrip drives what `factory serve` wires: an open merge approval goes to
// Slack with signed buttons pinned to the PR head; a click on the serve route closes the item, and a
// click after the head moved is refused as stale. The serve password guard does not see the route.
func TestServeSlackApprovalRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	var slack recorder
	ss := slack.server(t)
	var mu sync.Mutex
	head := "abc123"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/pulls/9" {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"head":{"sha":%q}}`, head)
	}))
	t.Cleanup(gh.Close)
	env := map[string]string{envSlackWebhook: ss.URL, envSlackSigning: "sig", envApprovalKey: "key", envGitHubURL: gh.URL}
	cfg := config.Config{Notify: config.Notify{Channels: []string{"slack"}, Approvers: []string{"slack:U1"}}}
	nt, err := newNotifier(cfg, io.Discard, func(k string) string { return env[k] })
	if err != nil || nt == nil {
		t.Fatalf("notifier %v %v", nt, err)
	}
	st, err := attention.Open(attentionFile)
	if err != nil {
		t.Fatal(err)
	}
	it, err := st.Raise(attention.MergeApproval, "9", "high risk", "https://github.com/o/r/pull/9")
	if err != nil {
		t.Fatal(err)
	}
	nt.tick(context.Background(), &fakeControl{})
	nt.tick(context.Background(), &fakeControl{}) // asked once only
	sent := slack.all()
	if strings.Count(sent, "factory_approve") != 1 {
		t.Fatalf("slack got %q", sent)
	}
	// Pull the signed token back out of the posted button.
	var msg struct {
		Blocks []struct {
			Elements []struct {
				Value string `json:"value"`
			} `json:"elements"`
		} `json:"blocks"`
	}
	_, raw, _ := strings.Cut(sent, " ")
	if err := json.Unmarshal([]byte(raw), &msg); err != nil || len(msg.Blocks) < 2 {
		t.Fatalf("message %q: %v", raw, err)
	}
	tok := msg.Blocks[1].Elements[0].Value

	guarded := nt.wrap(func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	})(http.NotFoundHandler())
	call := func(user string) int {
		w := httptest.NewRecorder()
		guarded.ServeHTTP(w, slackClick(t, "sig", "factory_approve", tok, user))
		return w.Code
	}
	if c := call("U2"); c != http.StatusForbidden {
		t.Fatalf("unlisted approver: %d", c)
	}
	mu.Lock()
	head = "def456"
	mu.Unlock()
	if c := call("U1"); c != http.StatusConflict {
		t.Fatalf("moved head: %d, want 409", c)
	}
	mu.Lock()
	head = "abc123"
	mu.Unlock()
	if c := call("U1"); c != http.StatusOK {
		t.Fatalf("approve: %d", c)
	}
	st, _ = attention.Open(attentionFile)
	if !st.Approved(attention.MergeApproval, it.Ticket) {
		t.Fatal("item not approved")
	}
	w := httptest.NewRecorder()
	guarded.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/events", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("other routes lost the guard: %d", w.Code)
	}
}

// TestServeSlackRetryRoundTrip: an open external failure that links a PR goes to Slack with Retry and
// Dismiss buttons (no Approve); a Retry click on the serve route from a listed approver closes it.
func TestServeSlackRetryRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	var slack recorder
	ss := slack.server(t)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"head":{"sha":"abc123"}}`)
	}))
	t.Cleanup(gh.Close)
	env := map[string]string{envSlackWebhook: ss.URL, envSlackSigning: "sig", envApprovalKey: "key", envGitHubURL: gh.URL}
	cfg := config.Config{Notify: config.Notify{Channels: []string{"slack"}, Approvers: []string{"slack:U1"}}}
	nt, err := newNotifier(cfg, io.Discard, func(k string) string { return env[k] })
	if err != nil || nt == nil {
		t.Fatalf("notifier %v %v", nt, err)
	}
	st, err := attention.Open(attentionFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Raise(attention.ExternalFailure, "9", "CI provider is down", "https://github.com/o/r/pull/9"); err != nil {
		t.Fatal(err)
	}
	nt.tick(context.Background(), &fakeControl{})
	sent := slack.all()
	if strings.Count(sent, "factory_retry") != 1 || strings.Count(sent, "factory_dismiss") != 1 || strings.Contains(sent, "factory_approve") {
		t.Fatalf("slack got %q", sent)
	}
	var msg struct {
		Blocks []struct {
			Elements []struct {
				ActionID string `json:"action_id"`
				Value    string `json:"value"`
			} `json:"elements"`
		} `json:"blocks"`
	}
	_, raw, _ := strings.Cut(sent, " ")
	if err := json.Unmarshal([]byte(raw), &msg); err != nil || len(msg.Blocks) < 2 {
		t.Fatalf("message %q: %v", raw, err)
	}
	tok := msg.Blocks[1].Elements[0].Value
	guarded := nt.wrap(func(h http.Handler) http.Handler { return h })(http.NotFoundHandler())
	w := httptest.NewRecorder()
	guarded.ServeHTTP(w, slackClick(t, "sig", "factory_retry", tok, "U2"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("unlisted approver: %d", w.Code)
	}
	w = httptest.NewRecorder()
	guarded.ServeHTTP(w, slackClick(t, "sig", "factory_retry", tok, "U1"))
	if w.Code != http.StatusOK {
		t.Fatalf("retry: %d %s", w.Code, w.Body)
	}
	st, _ = attention.Open(attentionFile)
	if open, _ := st.Open(context.Background()); len(open) != 0 {
		t.Fatalf("still open: %+v", open)
	}
}
