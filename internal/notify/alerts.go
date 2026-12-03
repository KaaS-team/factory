package notify

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"

	"github.com/KaaS-team/factory/internal/api"
)

// Core event kinds the Alerter reads. alerts_test pins each to its internal/core constant.
const (
	eventStalled    = "stalled"
	eventPushed     = "pushed"
	eventRetried    = "retried"
	eventNeedsHuman = "needs_human"
	eventMerged     = "merged"
)

// Rules sets when the Alerter fires. A zero field takes its Default.
type Rules struct {
	FailureLimit int       // failed attempts of one ticket before an alert
	Budget       []float64 // fractions of a ticket's budget that each alert once
	Sensitive    []string  // an entry ending in "/" is a top directory; any other is a glob on the path or its base name
}

// DefaultRules is what a zero Rules field becomes.
var DefaultRules = Rules{
	FailureLimit: 3,
	Budget:       []float64{0.8, 1},
	Sensitive:    []string{".env", ".env.*", "*.env", ".github/", "ci/", "infra/", "deploy/", "terraform/", "k8s/", "helm/"},
}

// Alerter turns events, boards and observations into messages on Out, each alert once. It keeps its
// counts in memory, so it belongs in the one process that runs the core loop.
type Alerter struct {
	Rules Rules
	Out   Notifier

	mu       sync.Mutex
	sent     map[string]bool
	failures map[api.TicketID]int
}

func (a *Alerter) rules() Rules {
	r := a.Rules
	if r.FailureLimit <= 0 {
		r.FailureLimit = DefaultRules.FailureLimit
	}
	if len(r.Budget) == 0 {
		r.Budget = DefaultRules.Budget
	}
	if len(r.Sensitive) == 0 {
		r.Sensitive = DefaultRules.Sensitive
	}
	return r
}

// lock takes mu and makes the maps.
func (a *Alerter) lock() {
	a.mu.Lock()
	if a.sent == nil {
		a.sent, a.failures = map[string]bool{}, map[api.TicketID]int{}
	}
}

// once reports whether key is new and marks it sent. The caller holds mu.
func (a *Alerter) once(key string) bool {
	if a.sent[key] {
		return false
	}
	a.sent[key] = true
	return true
}

func (a *Alerter) send(ctx context.Context, ms []Message) error {
	var errs []error
	for _, m := range ms {
		if err := a.Out.Notify(ctx, m); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Event reads one core event: a stall alerts until the next push, and FailureLimit retries or
// give-ups of one ticket alert until it merges.
func (a *Alerter) Event(ctx context.Context, e api.Event) error {
	r := a.rules()
	a.lock()
	var out []Message
	switch e.Kind {
	case eventStalled:
		if a.once("stalled/" + string(e.Ticket)) {
			out = append(out, Message{Kind: KindStalled, Severity: Warning, Ticket: e.Ticket,
				Title: fmt.Sprintf("Ticket %s has stalled", e.Ticket), Text: "Its session has not pushed within stall_after."})
		}
	case eventPushed:
		delete(a.sent, "stalled/"+string(e.Ticket))
	case eventRetried, eventNeedsHuman:
		if manual, _ := e.Data["manual"].(bool); manual {
			break
		}
		a.failures[e.Ticket]++
		if a.failures[e.Ticket] >= r.FailureLimit && a.once("failures/"+string(e.Ticket)) {
			out = append(out, Message{Kind: KindFailures, Severity: Critical, Ticket: e.Ticket,
				Title: fmt.Sprintf("Ticket %s failed %d times", e.Ticket, a.failures[e.Ticket])})
		}
	case eventMerged:
		delete(a.failures, e.Ticket)
		delete(a.sent, "failures/"+string(e.Ticket))
	}
	a.mu.Unlock()
	return a.send(ctx, out)
}

// Board alerts once per ticket and budget fraction its usage reaches, by tokens or by dollars. The
// message names the fraction only, never the counts.
func (a *Alerter) Board(ctx context.Context, b api.Board) error {
	r := a.rules()
	a.lock()
	var out []Message
	for _, s := range b.Slots {
		used := spent(s.Usage, s.Budget)
		for _, f := range r.Budget {
			if used < f || !a.once(fmt.Sprintf("budget/%s/%g", s.Ticket.ID, f)) {
				continue
			}
			sev := Warning
			if f >= 1 {
				sev = Critical
			}
			out = append(out, Message{Kind: KindBudget, Severity: sev, Ticket: s.Ticket.ID,
				Title: fmt.Sprintf("Ticket %s reached %.0f%% of its budget", s.Ticket.ID, f*100)})
		}
	}
	a.mu.Unlock()
	return a.send(ctx, out)
}

// spent is the larger of the token and dollar fractions used; a zero cap does not count.
func spent(u api.Usage, b api.Budget) float64 {
	var f float64
	if b.Tokens > 0 {
		f = float64(u.InputTokens+u.OutputTokens) / float64(b.Tokens)
	}
	if b.USD > 0 {
		f = max(f, u.CostUSD/b.USD)
	}
	return f
}

// Observation alerts once per ticket and sensitive file in its diff.
func (a *Alerter) Observation(ctx context.Context, o api.Observation) error {
	r := a.rules()
	a.lock()
	var out []Message
	for _, f := range o.DiffFiles {
		if Sensitive(r.Sensitive, f) && a.once("sensitive/"+string(o.Ticket)+"/"+f) {
			out = append(out, Message{Kind: KindSensitive, Severity: Warning, Ticket: o.Ticket,
				Title: fmt.Sprintf("Ticket %s changed a sensitive file", o.Ticket), Text: f})
		}
	}
	a.mu.Unlock()
	return a.send(ctx, out)
}

// Sensitive reports whether file matches one of patterns (see Rules.Sensitive).
func Sensitive(patterns []string, file string) bool {
	file = strings.TrimPrefix(path.Clean(file), "./")
	for _, p := range patterns {
		if strings.HasSuffix(p, "/") {
			if strings.HasPrefix(file, p) {
				return true
			}
			continue
		}
		if ok, _ := path.Match(p, file); ok {
			return true
		}
		if ok, _ := path.Match(p, path.Base(file)); ok {
			return true
		}
	}
	return false
}
