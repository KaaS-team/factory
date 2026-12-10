package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/smtp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/intake"
	"github.com/KaaS-team/factory/internal/notify"
)

// The environment variables the notify channels read. The notify.* config keys hold only ids,
// addresses and endpoints; every secret comes from here. Not FACTORY_*: that prefix is config keys.
const (
	envSlackWebhook   = "KAAS_SLACK_WEBHOOK_URL"
	envSlackSigning   = "KAAS_SLACK_SIGNING_SECRET"
	envApprovalKey    = "KAAS_APPROVAL_TOKEN_KEY"
	envTelegramToken  = "KAAS_TELEGRAM_BOT_TOKEN"
	envDiscordWebhook = "KAAS_DISCORD_WEBHOOK_URL"
	envWebhookURL     = "KAAS_NOTIFY_WEBHOOK_URL"
	envWebhookSecret  = "KAAS_NOTIFY_WEBHOOK_SECRET"
	envPagerDutyKey   = "KAAS_PAGERDUTY_ROUTING_KEY"
	envSMTPUser       = "KAAS_SMTP_USER"
	envSMTPPassword   = "KAAS_SMTP_PASSWORD"
)

// slackActionsPath is Slack's interactivity request URL on the serve listener.
const slackActionsPath = "/intake/slack/actions"

// attentionFile is the attention store the web inbox and `factory attention` share.
const attentionFile = ".factory/attention.json"

// notifyChannels builds the channels notify.channels lists. An unknown name, or a listed channel
// whose setting or secret is missing, is an error, so a typo never silently sends nothing.
func notifyChannels(c config.Notify, getenv func(string) string) ([]notify.Notifier, error) {
	var out []notify.Notifier
	var errs []error
	need := func(ch, env string) string {
		v := getenv(env)
		if v == "" {
			errs = append(errs, fmt.Errorf("%s: env var %s is not set", ch, env))
		}
		return v
	}
	for _, ch := range c.Channels {
		switch ch {
		case "slack":
			out = append(out, notify.Slack{WebhookURL: need(ch, envSlackWebhook), TokenKey: []byte(getenv(envApprovalKey))})
		case "telegram":
			if c.TelegramChatID == "" {
				errs = append(errs, errors.New("telegram: notify.telegram_chat_id is not set"))
			}
			out = append(out, notify.Telegram{BaseURL: c.TelegramAPI, Token: need(ch, envTelegramToken), ChatID: c.TelegramChatID})
		case "discord":
			out = append(out, notify.Discord{WebhookURL: need(ch, envDiscordWebhook)})
		case "webhook":
			out = append(out, notify.Webhook{URL: need(ch, envWebhookURL), Secret: []byte(getenv(envWebhookSecret))})
		case "pagerduty":
			out = append(out, notify.PagerDuty{URL: c.PagerDutyURL, RoutingKey: need(ch, envPagerDutyKey)})
		case "email":
			if c.EmailSMTP == "" || c.EmailFrom == "" || len(c.EmailTo) == 0 {
				errs = append(errs, errors.New("email: notify.email_smtp, notify.email_from and notify.email_to are required"))
			}
			e := notify.Email{Addr: c.EmailSMTP, From: c.EmailFrom, To: c.EmailTo}
			if u := getenv(envSMTPUser); u != "" {
				host, _, _ := strings.Cut(c.EmailSMTP, ":")
				e.Auth = smtp.PlainAuth("", u, getenv(envSMTPPassword), host)
			}
			out = append(out, e)
		default:
			errs = append(errs, fmt.Errorf("unknown channel %q (want slack, telegram, discord, email, webhook or pagerduty)", ch))
		}
	}
	return out, errors.Join(errs...)
}

// notifyCheck is the doctor row: which channels are on, and whether Slack approvals are.
func notifyCheck(c config.Notify, getenv func(string) string) checkRow {
	if len(c.Channels) == 0 {
		return checkRow{Name: "notify", Status: statusPass, Detail: "no channel configured (notify.channels is empty)"}
	}
	if _, err := notifyChannels(c, getenv); err != nil {
		return checkRow{"notify", statusFail, strings.ReplaceAll(err.Error(), "\n", "; "), "set the named notify.* keys and environment variables, or remove the channel from notify.channels"}
	}
	detail := "channels: " + strings.Join(c.Channels, ", ")
	if slackApprovals(c, getenv) {
		detail += "; slack approvals on " + slackActionsPath
	}
	return checkRow{Name: "notify", Status: statusPass, Detail: detail}
}

// slackApprovals reports whether Slack approve and reject buttons are served: Slack is a channel and
// both the signing secret and the token key are set.
func slackApprovals(c config.Notify, getenv func(string) string) bool {
	slack := false
	for _, ch := range c.Channels {
		slack = slack || ch == "slack"
	}
	return slack && getenv(envSlackSigning) != "" && getenv(envApprovalKey) != ""
}

// notifier sends the run's alerts and merge approval requests, and serves Slack's answers.
type notifier struct {
	alerter  notify.Alerter
	out      notify.Fanout
	logs     io.Writer
	heads    notify.Heads
	items    string // attention store file
	approve  bool   // approval requests are sent: every channel can carry them
	actions  http.Handler
	mu       sync.Mutex
	asked    map[string]bool // attention item ids already sent as approval requests
	tokenKey []byte
}

// newNotifier returns nil when no channel is configured: notification is off unless asked for.
func newNotifier(cfg config.Config, logs io.Writer, getenv func(string) string) (*notifier, error) {
	chans, err := notifyChannels(cfg.Notify, getenv)
	if err != nil {
		return nil, fmt.Errorf("notify: %w", err)
	}
	if len(chans) == 0 {
		return nil, nil
	}
	n := &notifier{out: chans, logs: logs, items: attentionFile, asked: map[string]bool{}, tokenKey: []byte(getenv(envApprovalKey)),
		heads: ghHeads{base: getenv(envGitHubURL), token: getenv(envGitHubToken)}}
	n.alerter = notify.Alerter{Out: n.out, Rules: notify.Rules{Sensitive: cfg.Notify.Sensitive}}
	// An approval message needs the token key on Slack; without Slack every channel sends it as text.
	n.approve = len(n.tokenKey) > 0 || !contains(cfg.Notify.Channels, "slack")
	if slackApprovals(cfg.Notify, getenv) {
		allowed := map[string]bool{}
		for _, a := range cfg.Notify.Approvers {
			allowed[a] = true
		}
		r := notify.Resolver{Items: fileItems(n.items), Heads: n.heads, Allowed: func(who string) bool { return allowed[who] }}
		a, err := intake.NewSlackActions(getenv(envSlackSigning), n.tokenKey, r, nil)
		if err != nil {
			return nil, fmt.Errorf("notify: %w", err)
		}
		n.actions = a
	}
	return n, nil
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (n *notifier) report(err error) {
	if err != nil {
		_, _ = fmt.Fprintf(n.logs, "factory: notify: %v\n", err)
	}
}

// event alerts on one core event: a stall, repeated failures of one ticket, or a push that changes
// a sensitive file.
func (n *notifier) event(ctx context.Context, e api.Event) {
	n.report(n.alerter.Event(ctx, e))
}

// budgetAlerts is set by the ee build: it sends out the day and month budget alerts the repo's
// spend has newly reached. Nil in the open build.
var budgetAlerts func(ctx context.Context, out notify.Notifier) error

// budgets sends the ee budget alerts through the configured channels.
func (n *notifier) budgets(ctx context.Context) {
	if budgetAlerts != nil {
		n.report(budgetAlerts(ctx, n.out))
	}
}

// watchBudgets runs budgets now and then every interval until ctx ends: factory run has no tick of
// its own.
func (n *notifier) watchBudgets(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	n.budgets(ctx)
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				n.budgets(ctx)
			}
		}
	}()
}

// tick alerts on budget fractions the board shows and the ee budgets, and asks for every open merge
// approval once.
func (n *notifier) tick(ctx context.Context, c api.Control) {
	if b, err := c.Board(ctx); err == nil {
		n.report(n.alerter.Board(ctx, b))
	}
	n.budgets(ctx)
	if n.approve {
		n.report(n.askApprovals(ctx))
	}
}

// askApprovals sends one chat request per open item that links a GitHub PR and is a merge_approval
// or offers Retry or Dismiss, pinned to the PR's head SHA now: a later push makes an Approve stale.
// The buttons are the item's own actions.
func (n *notifier) askApprovals(ctx context.Context) error {
	st, err := attention.Open(n.items)
	if err != nil {
		return err
	}
	items, err := st.Open(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, it := range items {
		if it.Kind != attention.MergeApproval && !slices.Contains(it.Actions, attention.Retry) && !slices.Contains(it.Actions, attention.Dismiss) {
			continue
		}
		n.mu.Lock()
		done := n.asked[it.ID]
		n.mu.Unlock()
		if done {
			continue
		}
		repo, pr, ok := linkedPR(it.Links)
		if !ok {
			continue
		}
		sha, err := n.heads.Head(ctx, repo, pr)
		if err != nil {
			errs = append(errs, fmt.Errorf("head of %s#%d: %w", repo, pr, err))
			continue
		}
		title := fmt.Sprintf("%s#%d waits on a merge approval", repo, pr)
		var offered []attention.Action
		if it.Kind != attention.MergeApproval {
			title, offered = fmt.Sprintf("%s#%d needs you: %s", repo, pr, it.Kind), it.Actions
		}
		m := notify.Message{Kind: notify.KindApproval, Severity: notify.Warning, Ticket: api.TicketID(it.Ticket),
			Title: title, Text: it.Why,
			Approval: &notify.Approval{Item: it.ID, Repo: repo, PR: pr, SHA: sha, Actions: offered}}
		if err := n.out.Notify(ctx, m); err != nil {
			errs = append(errs, err)
		}
		n.mu.Lock()
		n.asked[it.ID] = true
		n.mu.Unlock()
	}
	return errors.Join(errs...)
}

// watch runs beside `factory serve`'s loop: every event, and a tick every interval, until ctx ends.
func (n *notifier) watch(ctx context.Context, c api.Control, interval time.Duration) error {
	ev, err := c.Events(ctx)
	if err != nil {
		return err
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			n.tick(ctx, c)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go func() {
		for e := range ev {
			n.event(ctx, e)
		}
	}()
	return nil
}

// wrap serves Slack's button clicks on slackActionsPath outside inner: Slack cannot hold the serve
// password, and SlackActions checks Slack's request signature and the button's signed token itself.
func (n *notifier) wrap(inner func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	if n == nil || n.actions == nil {
		return inner
	}
	return func(h http.Handler) http.Handler {
		if inner != nil {
			h = inner(h)
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == slackActionsPath {
				n.actions.ServeHTTP(w, r)
				return
			}
			h.ServeHTTP(w, r)
		})
	}
}

// linkedPR finds the first GitHub pull request URL in links.
func linkedPR(links []string) (string, int, bool) {
	for _, l := range links {
		u, err := url.Parse(l)
		if err != nil {
			continue
		}
		p := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(p) == 4 && p[2] == "pull" {
			if n, err := strconv.Atoi(p[3]); err == nil && n > 0 {
				return p[0] + "/" + p[1], n, true
			}
		}
	}
	return "", 0, false
}

// fileItems resolves an attention item in the store file, reopened per call so a write another
// process made is seen.
type fileItems string

func (f fileItems) Resolve(id string, a attention.Action, by string) error {
	st, err := attention.Open(string(f))
	if err != nil {
		return err
	}
	return st.Resolve(id, a, by)
}

// ghHeads reads a PR's head SHA from the GitHub REST API.
type ghHeads struct {
	base  string // https://api.github.com when empty
	token string
}

func (g ghHeads) Head(ctx context.Context, repo string, pr int) (string, error) {
	base := g.base
	if base == "" {
		base = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/repos/%s/pulls/%d", strings.TrimRight(base, "/"), repo, pr), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if g.token != "" {
		req.Header.Set("Authorization", "Bearer "+g.token)
	}
	resp, err := (&http.Client{Timeout: notify.Timeout}).Do(req)
	if err != nil {
		return "", errors.New("github: request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("github: status %d", resp.StatusCode)
	}
	var out struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || out.Head.SHA == "" {
		return "", errors.New("github: no head sha")
	}
	return out.Head.SHA, nil
}
