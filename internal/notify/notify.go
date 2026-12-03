// Package notify sends factory alerts and approval requests to chat, email, webhooks and paging.
//
// Every channel implements Notifier. Fanout sends one Message to several channels. Alerter turns the
// core's events, the board and observations into alerts; Resolver settles a SHA-pinned PR approval,
// whichever channel the answer came from.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/redact"
)

// Severity orders how loud a message is.
type Severity string

// Severities, quietest first.
const (
	Info     Severity = "info"
	Warning  Severity = "warning"
	Critical Severity = "critical"
)

// Message kinds.
const (
	KindApproval  = "approval"  // a PR waits on a person; Approval is set
	KindStalled   = "stalled"   // a run has not pushed for stall_after
	KindFailures  = "failures"  // a ticket failed Rules.FailureLimit times
	KindBudget    = "budget"    // a ticket crossed a budget fraction
	KindSensitive = "sensitive" // a run changed a sensitive file
)

// Message is one notification. Text is plain; each channel formats it.
type Message struct {
	Kind     string       `json:"kind"`
	Severity Severity     `json:"severity"`
	Ticket   api.TicketID `json:"ticket,omitempty"`
	Title    string       `json:"title"`
	Text     string       `json:"text,omitempty"`
	Approval *Approval    `json:"approval,omitempty"`
}

// Notifier is one channel.
type Notifier interface {
	Name() string
	Notify(ctx context.Context, m Message) error
}

// Fanout sends to every channel and joins the failures, each named by its channel.
type Fanout []Notifier

// Name is "fanout".
func (Fanout) Name() string { return "fanout" }

// Notify sends m to every channel, continuing past a failed one.
func (f Fanout) Notify(ctx context.Context, m Message) error {
	var errs []error
	for _, n := range f {
		if err := n.Notify(ctx, m); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", n.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// Timeout bounds every outbound call a channel makes when it has no client of its own.
const Timeout = 10 * time.Second

var defaultClient = &http.Client{Timeout: Timeout}

// body renders the title and text with secrets redacted, the one text every channel sends.
func body(m Message) string {
	s := m.Title
	if m.Text != "" {
		s += "\n" + m.Text
	}
	return redact.Secrets(s)
}

// postJSON posts v to target. A transport error drops the URL, which can carry a token.
func postJSON(ctx context.Context, c *http.Client, target string, v any, hdr map[string]string) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return post(ctx, c, target, raw, hdr)
}

func post(ctx context.Context, c *http.Client, target string, raw []byte, hdr map[string]string) error {
	if c == nil {
		c = defaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return errors.New("bad endpoint url")
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}
