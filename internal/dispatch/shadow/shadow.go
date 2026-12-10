// Package shadow is an api.Dispatcher wrapper that runs nothing and records
// what the wrapped dispatcher would have been asked to do, so a team can
// watch the factory on its repo before it touches anything.
package shadow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/config"
)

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

type dispatcher struct {
	inner api.Dispatcher
	w     Writer
	now   func() time.Time
}

// New wraps inner so that no call reaches it except Name and Caps.
func New(inner api.Dispatcher, w Writer) api.Dispatcher {
	return NewWithClock(inner, w, time.Now)
}

// NewWithClock is New with the clock that stamps records.
func NewWithClock(inner api.Dispatcher, w Writer, now func() time.Time) api.Dispatcher {
	return &dispatcher{inner: inner, w: w, now: now}
}

func (d *dispatcher) Name() string   { return "shadow:" + d.inner.Name() }
func (d *dispatcher) Caps() api.Caps { return d.inner.Caps() }

// sessionFor is a pure function of the brief's ticket and attempt (Symphony 7.4).
func (d *dispatcher) sessionFor(t api.TicketID, attempt int) api.Session {
	key := fmt.Sprintf("shadow-%s-a%d", t, attempt)
	return api.Session{Key: key, ID: "shadow_" + key, Ticket: t, Attempt: attempt, Dispatcher: d.Name()}
}

func (d *dispatcher) Dispatch(_ context.Context, b api.Brief) (api.Session, error) {
	s := d.sessionFor(b.Ticket, b.Attempt)
	err := d.w.Write(Record{Time: d.now(), Action: ActionDispatch, Ticket: b.Ticket, Attempt: b.Attempt,
		Dispatcher: d.inner.Name(), Brief: &b, Session: &s})
	if err != nil {
		return api.Session{}, fmt.Errorf("shadow: record dispatch: %w", err)
	}
	return s, nil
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
// `shadow: true`, under which cfg.ShadowMode is observe for every workflow, returns the shadow
// dispatcher whole, so its name and records stay as they were before per-workflow modes.
func Wrap(d api.Dispatcher, cfg config.Config, w Writer) api.Dispatcher {
	if cfg.Shadow {
		return New(d, w)
	}
	if !anyNotOn(cfg.ShadowModes) {
		return d
	}
	return &perWorkflow{on: d, observe: New(d, w), mode: cfg.ShadowMode}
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
