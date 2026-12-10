// Package shadow is an api.Dispatcher wrapper that runs nothing and records
// what the wrapped dispatcher would have been asked to do, so a team can
// watch the factory on its repo before it touches anything. Given a tracker,
// it also plans each dispatched ticket, verifies that plan and posts both as
// one issue comment; it never cuts a branch or opens a pull request.
package shadow

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/plan"
)

// Marker opens every shadow comment.
const Marker = "<!-- factory:shadow v1 -->"

// Action names what a record stands for.
type Action string

// The recorded actions.
const (
	ActionDispatch Action = "dispatch"
	ActionSteer    Action = "steer"
	ActionCancel   Action = "cancel"
)

// Record is one would-be action. Dispatcher is the inner dispatcher that
// would have run it.
type Record struct {
	Time       time.Time    `json:"time"`
	Action     Action       `json:"action"`
	Ticket     api.TicketID `json:"ticket"`
	Attempt    int          `json:"attempt"`
	Dispatcher string       `json:"dispatcher"`
	Brief      *api.Brief   `json:"brief,omitempty"`
	Session    *api.Session `json:"session,omitempty"`
	Message    string       `json:"message,omitempty"`
}

// Writer receives every record.
type Writer interface {
	Write(Record) error
}

// Poster is the tracker side of a shadow run: read the ticket, post the result. api.Tracker has both.
type Poster interface {
	Get(ctx context.Context, id api.TicketID) (api.Ticket, error)
	Comment(ctx context.Context, id api.TicketID, body string) error
}

// Option configures New and Wrap.
type Option func(*dispatcher)

// WithTracker makes every dispatch plan the ticket, verify the plan and post the result to p.
func WithTracker(p Poster) Option { return func(d *dispatcher) { d.post = p } }

type dispatcher struct {
	inner  api.Dispatcher
	w      Writer
	now    func() time.Time
	post   Poster
	mu     sync.Mutex
	posted map[string]bool // session keys already commented on, so a repeated Dispatch posts once
}

// New wraps inner so that no call reaches it except Name and Caps.
func New(inner api.Dispatcher, w Writer, opts ...Option) api.Dispatcher {
	return NewWithClock(inner, w, time.Now, opts...)
}

// NewWithClock is New with the clock that stamps records.
func NewWithClock(inner api.Dispatcher, w Writer, now func() time.Time, opts ...Option) api.Dispatcher {
	d := &dispatcher{inner: inner, w: w, now: now, posted: map[string]bool{}}
	for _, o := range opts {
		o(d)
	}
	return d
}

func (d *dispatcher) Name() string   { return "shadow:" + d.inner.Name() }
func (d *dispatcher) Caps() api.Caps { return d.inner.Caps() }

// sessionFor is a pure function of the brief's ticket and attempt (Symphony 7.4).
func (d *dispatcher) sessionFor(t api.TicketID, attempt int) api.Session {
	key := fmt.Sprintf("shadow-%s-a%d", t, attempt)
	return api.Session{Key: key, ID: "shadow_" + key, Ticket: t, Attempt: attempt, Dispatcher: d.Name()}
}

func (d *dispatcher) Dispatch(ctx context.Context, b api.Brief) (api.Session, error) {
	s := d.sessionFor(b.Ticket, b.Attempt)
	err := d.w.Write(Record{Time: d.now(), Action: ActionDispatch, Ticket: b.Ticket, Attempt: b.Attempt,
		Dispatcher: d.inner.Name(), Brief: &b, Session: &s})
	if err != nil {
		return api.Session{}, fmt.Errorf("shadow: record dispatch: %w", err)
	}
	if err := d.comment(ctx, b.Attempt, s); err != nil {
		return api.Session{}, err
	}
	return s, nil
}

// comment posts the plan and verify result for the session's ticket once per session key.
func (d *dispatcher) comment(ctx context.Context, attempt int, s api.Session) error {
	if d.post == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.posted[s.Key] {
		return nil
	}
	t, err := d.post.Get(ctx, s.Ticket)
	if err != nil {
		return fmt.Errorf("shadow: read ticket %s: %w", s.Ticket, err)
	}
	if err := d.post.Comment(ctx, s.Ticket, Review(t).Comment(attempt)); err != nil {
		return fmt.Errorf("shadow: post to ticket %s: %w", s.Ticket, err)
	}
	d.posted[s.Key] = true
	return nil
}

// Result is a ticket's plan and the verify verdict on it.
type Result struct {
	Goal     plan.Goal
	Files    []string
	Depends  []string
	Problems []string // nil when the plan verifies
}

// Review plans t from its body (the acceptance rows and the declared files) and verifies that plan:
// a planned body must pass plan.Plan.Problems as a one-ticket plan whose blockers are other tickets,
// and any body must have acceptance rows for a build to tick. Nothing is run.
func Review(t api.Ticket) Result {
	r := Result{Goal: plan.ParseGoal(t.Body), Files: t.Files}
	pt, err := plan.NewTicket(string(t.ID), t.Title, t.Body)
	if err == nil {
		r.Files, r.Depends, pt.Depends = pt.Files, pt.Depends, nil
		r.Problems = plan.Plan{Tickets: []plan.Ticket{pt}}.Problems()
	}
	if len(r.Goal.Rows) == 0 && err != nil {
		r.Problems = append(r.Problems, plan.ErrNoAcceptance.Error())
	}
	return r
}

// Verdict is pass when the plan verifies and reject otherwise.
func (r Result) Verdict() string {
	if len(r.Problems) == 0 {
		return "pass"
	}
	return "reject"
}

// Comment renders the result as the issue comment a shadow run posts for attempt.
func (r Result) Comment(attempt int) string {
	var s strings.Builder
	fmt.Fprintf(&s, "%s\nShadow run, attempt %d: planned and verified only. No branch or pull request was made.\n\n## Plan\n\n", Marker, attempt)
	if len(r.Goal.Rows) == 0 {
		s.WriteString("No acceptance rows.\n")
	}
	for _, row := range r.Goal.Rows {
		fmt.Fprintf(&s, "- [ ] %s: %s\n", row.ID, row.Text)
	}
	files := "none declared"
	if len(r.Files) > 0 {
		files = "`" + strings.Join(r.Files, "`, `") + "`"
	}
	fmt.Fprintf(&s, "\nFiles: %s\n", files)
	if len(r.Depends) > 0 {
		fmt.Fprintf(&s, "Blocked by: %s\n", strings.Join(r.Depends, ", "))
	}
	fmt.Fprintf(&s, "\n## Verify\n\nVerdict: %s\n", r.Verdict())
	for _, p := range r.Problems {
		fmt.Fprintf(&s, "- %s\n", p)
	}
	return s.String()
}

func (d *dispatcher) Steer(_ context.Context, s api.Session, message string) error {
	return d.record(ActionSteer, s, message)
}

func (d *dispatcher) Cancel(_ context.Context, s api.Session) error {
	return d.record(ActionCancel, s, "")
}

func (d *dispatcher) Usage(context.Context, api.Session) (api.Usage, error) {
	return api.Usage{}, nil
}

func (d *dispatcher) record(a Action, s api.Session, msg string) error {
	err := d.w.Write(Record{Time: d.now(), Action: a, Ticket: s.Ticket, Attempt: s.Attempt,
		Dispatcher: d.inner.Name(), Session: &s, Message: msg})
	if err != nil {
		return fmt.Errorf("shadow: record %s: %w", a, err)
	}
	return nil
}

// Wrap returns d routed per workflow under cfg.ShadowMode: a brief whose workflow observes goes to
// the shadow dispatcher over d, recording to w, one whose workflow is off is refused, and one whose
// workflow is on reaches d. When no workflow can observe or be off, Wrap returns d itself. The legacy
// `shadow: true` with no workflow off returns the shadow
// dispatcher whole, so its name and records stay as they were before per-workflow modes.
func Wrap(d api.Dispatcher, cfg config.Config, w Writer, opts ...Option) api.Dispatcher {
	if cfg.Shadow && !anyOff(cfg.ShadowModes) {
		return New(d, w, opts...)
	}
	if !cfg.Shadow && !anyNotOn(cfg.ShadowModes) {
		return d
	}
	return &perWorkflow{on: d, observe: New(d, w, opts...), mode: cfg.ShadowMode}
}

func anyOff(modes map[string]string) bool {
	for _, m := range modes {
		if m == config.ShadowOff {
			return true
		}
	}
	return false
}

func anyNotOn(modes map[string]string) bool {
	for _, m := range modes {
		if m != config.ShadowOn {
			return true
		}
	}
	return false
}

// ErrWorkflowOff is returned by Dispatch for a brief whose workflow's shadow mode is off.
var ErrWorkflowOff = errors.New("shadow mode is off for this workflow")

// perWorkflow picks the dispatcher for each brief from its workflow's shadow mode. A session keeps
// the dispatcher that started it: a shadow session (Dispatcher "shadow:...") is steered and cancelled
// by the shadow dispatcher, any other by the real one.
type perWorkflow struct {
	on, observe api.Dispatcher
	mode        func(workflow string) string
}

func (p *perWorkflow) Name() string   { return p.on.Name() }
func (p *perWorkflow) Caps() api.Caps { return p.on.Caps() }

func (p *perWorkflow) Dispatch(ctx context.Context, b api.Brief) (api.Session, error) {
	switch m := p.mode(b.Workflow); m {
	case config.ShadowOn:
		return p.on.Dispatch(ctx, b)
	case config.ShadowObserve:
		return p.observe.Dispatch(ctx, b)
	default:
		return api.Session{}, fmt.Errorf("dispatch %s (workflow %q): %w", b.Ticket, b.Workflow, ErrWorkflowOff)
	}
}

func (p *perWorkflow) of(s api.Session) api.Dispatcher {
	if s.Dispatcher == p.observe.Name() {
		return p.observe
	}
	return p.on
}

func (p *perWorkflow) Steer(ctx context.Context, s api.Session, message string) error {
	return p.of(s).Steer(ctx, s, message)
}

func (p *perWorkflow) Cancel(ctx context.Context, s api.Session) error {
	return p.of(s).Cancel(ctx, s)
}

func (p *perWorkflow) Usage(ctx context.Context, s api.Session) (api.Usage, error) {
	return p.of(s).Usage(ctx, s)
}
