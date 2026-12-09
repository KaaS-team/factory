package intake

import (
	"context"
	"fmt"
	"slices"

	"github.com/KaaS-team/factory/internal/api"
)

// LabelSpecApproved is the label a person puts on a ticket to approve its spec. With the
// spec_approval config key on, `factory run` starts no ticket that lacks it.
const LabelSpecApproved = "spec-approved"

// ErrSpecNotApproved is the error a dispatch returns for a ticket whose spec has no approval.
type ErrSpecNotApproved struct{ Ticket api.TicketID }

func (e ErrSpecNotApproved) Error() string {
	return fmt.Sprintf("spec approval: ticket %s is not started because its spec is not approved; "+
		"a person approves it by adding the %q label (config key spec_approval is on)", e.Ticket, LabelSpecApproved)
}

// RequireSpecApproval returns d unchanged when on is false. Otherwise every Dispatch first reads
// the ticket from tickets and refuses with ErrSpecNotApproved unless a person labelled it
// LabelSpecApproved, so both the loop and a manual dispatch stop before a session starts.
func RequireSpecApproval(d api.Dispatcher, tickets api.Tracker, on bool) api.Dispatcher {
	if !on {
		return d
	}
	return specGate{Dispatcher: d, tickets: tickets}
}

type specGate struct {
	api.Dispatcher
	tickets api.Tracker
}

func (g specGate) Dispatch(ctx context.Context, b api.Brief) (api.Session, error) {
	t, err := g.tickets.Get(ctx, b.Ticket)
	if err != nil {
		return api.Session{}, fmt.Errorf("spec approval: read ticket %s: %w", b.Ticket, err)
	}
	if !slices.Contains(t.Labels, LabelSpecApproved) {
		return api.Session{}, ErrSpecNotApproved{Ticket: b.Ticket}
	}
	return g.Dispatcher.Dispatch(ctx, b)
}
