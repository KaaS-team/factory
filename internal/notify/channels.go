package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"github.com/KaaS-team/factory/internal/attention"
)

// Slack posts to an incoming webhook. An approval message carries one button per offered action
// (Approve and Reject, or the item's Retry, Approve and Dismiss). Each button's value is the
// approval's signed token; internal/intake.SlackActions reads the click.
type Slack struct {
	WebhookURL string
	TokenKey   []byte // signs approval tokens; required for an approval message
	Client     *http.Client
}

// Slack button action ids, read back by internal/intake.
const (
	ActionApprove = "factory_approve"
	ActionReject  = "factory_reject"
	ActionRetry   = "factory_retry"
	ActionDismiss = "factory_dismiss"
)

// slackButtons maps each attention action to its Slack action id, button text and style.
var slackButtons = map[attention.Action]struct{ id, text, style string }{
	attention.Approve: {ActionApprove, "Approve", "primary"},
	attention.Reject:  {ActionReject, "Reject", "danger"},
	attention.Retry:   {ActionRetry, "Retry", "primary"},
	attention.Dismiss: {ActionDismiss, "Dismiss", ""},
}

// SlackAction returns the attention action a Slack button's action id stands for.
func SlackAction(id string) (attention.Action, bool) {
	for a, b := range slackButtons {
		if b.id == id {
			return a, true
		}
	}
	return "", false
}

// Name is "slack".
func (Slack) Name() string { return "slack" }

// Notify posts m, with approval buttons when m.Approval is set.
func (s Slack) Notify(ctx context.Context, m Message) error {
	text := body(m)
	blocks := []map[string]any{{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text}}}
	if m.Approval != nil {
		if len(s.TokenKey) == 0 {
			return errors.New("approval message needs a token key")
		}
		tok := m.Approval.Token(s.TokenKey)
		var els []map[string]any
		for _, a := range m.Approval.Offered() {
			b, ok := slackButtons[a]
			if !ok {
				return fmt.Errorf("slack has no button for action %q", a)
			}
			el := map[string]any{"type": "button", "action_id": b.id, "value": tok, "text": map[string]any{"type": "plain_text", "text": b.text}}
			if b.style != "" {
				el["style"] = b.style
			}
			els = append(els, el)
		}
		blocks = append(blocks, map[string]any{"type": "actions", "elements": els})
	}
	return postJSON(ctx, s.Client, s.WebhookURL, map[string]any{"text": text, "blocks": blocks}, nil)
}

// Telegram sends through the Bot API's sendMessage.
type Telegram struct {
	BaseURL string // https://api.telegram.org when empty
	Token   string
	ChatID  string
	Client  *http.Client
}

// Name is "telegram".
func (Telegram) Name() string { return "telegram" }

// Notify sends m as plain text.
func (t Telegram) Notify(ctx context.Context, m Message) error {
	base := t.BaseURL
	if base == "" {
		base = "https://api.telegram.org"
	}
	target := strings.TrimRight(base, "/") + "/bot" + t.Token + "/sendMessage"
	return postJSON(ctx, t.Client, target, map[string]any{"chat_id": t.ChatID, "text": body(m)}, nil)
}

// Discord posts to a channel webhook.
type Discord struct {
	WebhookURL string
	Client     *http.Client
}

// Name is "discord".
func (Discord) Name() string { return "discord" }

// Notify posts m as the message content, with mentions disabled.
func (d Discord) Notify(ctx context.Context, m Message) error {
	return postJSON(ctx, d.Client, d.WebhookURL, map[string]any{
		"content":          body(m),
		"allowed_mentions": map[string]any{"parse": []string{}},
	}, nil)
}

// Webhook posts the Message as JSON. With Secret set, X-Factory-Signature is sha256=<hex HMAC of the body>.
type Webhook struct {
	URL    string
	Secret []byte
	Client *http.Client
}

// SignatureHeader carries a Webhook body's HMAC.
const SignatureHeader = "X-Factory-Signature"

// Name is "webhook".
func (Webhook) Name() string { return "webhook" }

// Notify posts m with its title and text redacted.
func (w Webhook) Notify(ctx context.Context, m Message) error {
	m.Title, m.Text = body(Message{Title: m.Title}), body(Message{Title: m.Text})
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	var hdr map[string]string
	if len(w.Secret) > 0 {
		mac := hmac.New(sha256.New, w.Secret)
		mac.Write(raw)
		hdr = map[string]string{SignatureHeader: "sha256=" + hex.EncodeToString(mac.Sum(nil))}
	}
	return post(ctx, w.Client, w.URL, raw, hdr)
}

// PagerDuty triggers an Events API v2 incident. One ticket's alerts of one kind share a dedup key.
type PagerDuty struct {
	URL        string // https://events.pagerduty.com/v2/enqueue when empty
	RoutingKey string
	Client     *http.Client
}

// Name is "pagerduty".
func (PagerDuty) Name() string { return "pagerduty" }

// Notify triggers an incident for m.
func (p PagerDuty) Notify(ctx context.Context, m Message) error {
	target := p.URL
	if target == "" {
		target = "https://events.pagerduty.com/v2/enqueue"
	}
	sev := string(m.Severity)
	if sev == "" {
		sev = string(Info)
	}
	return postJSON(ctx, p.Client, target, map[string]any{
		"routing_key":  p.RoutingKey,
		"event_action": "trigger",
		"dedup_key":    "factory/" + m.Kind + "/" + string(m.Ticket),
		"payload":      map[string]any{"summary": body(Message{Title: m.Title}), "source": "factory", "severity": sev, "custom_details": map[string]any{"text": body(Message{Title: m.Text})}},
	}, nil)
}

// Email sends through SMTP. Send defaults to SendMail; tests replace it.
type Email struct {
	Addr string // host:port
	From string
	To   []string
	Auth smtp.Auth
	Send func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

// Name is "email".
func (Email) Name() string { return "email" }

// Notify mails m. The subject is the title with line breaks removed, so it cannot add headers.
func (e Email) Notify(_ context.Context, m Message) error {
	if len(e.To) == 0 {
		return errors.New("no recipients")
	}
	send := e.Send
	if send == nil {
		send = SendMail
	}
	subject := strings.NewReplacer("\r", " ", "\n", " ").Replace(body(Message{Title: m.Title}))
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: [factory] %s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n",
		e.From, strings.Join(e.To, ", "), subject, body(m))
	return send(e.Addr, e.Auth, e.From, e.To, []byte(msg))
}

// SendMail is smtp.SendMail with Timeout on the whole exchange. It upgrades to TLS when the server
// offers STARTTLS.
func SendMail(addr string, a smtp.Auth, from string, to []string, msg []byte) error {
	conn, err := net.DialTimeout("tcp", addr, Timeout)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(Timeout)); err != nil {
		return err
	}
	host, _, _ := net.SplitHostPort(addr)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return err
		}
	}
	if a != nil {
		if err := c.Auth(a); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
