package intake_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/intake"
)

// #767: with spec_approval on, a ticket whose spec no person approved is not started and the
// refusal says why; an approved one starts. Off (the default), nothing changes.
func TestSpecApprovalGatesTheRun(t *testing.T) {
	ctx := context.Background()
	spec := "## Acceptance\n- the board exports as CSV"
	tr := porttest.NewTracker(
		api.Ticket{ID: "T-1", Title: "Export", Body: spec},
		api.Ticket{ID: "T-2", Title: "Export", Body: spec, Labels: []string{intake.LabelSpecApproved}},
	)
	fake := porttest.NewDispatcher(2)
	d := intake.RequireSpecApproval(fake, tr, true)

	_, err := d.Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: 1})
	var refused intake.ErrSpecNotApproved
	if !errors.As(err, &refused) || refused.Ticket != "T-1" {
		t.Fatalf("an unapproved spec must stop the run, got %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "not approved") || !strings.Contains(msg, intake.LabelSpecApproved) {
		t.Fatalf("the message must say the spec is not approved and how to approve it: %q", msg)
	}
	if len(fake.Sessions) != 0 {
		t.Fatalf("no session may start for an unapproved spec: %v", fake.Sessions)
	}

	if _, err := d.Dispatch(ctx, api.Brief{Ticket: "T-2", Attempt: 1}); err != nil {
		t.Fatalf("an approved spec must proceed: %v", err)
	}
	if len(fake.Sessions) != 1 {
		t.Fatalf("the approved ticket must start one session: %v", fake.Sessions)
	}

	if _, err := d.Dispatch(ctx, api.Brief{Ticket: "T-404", Attempt: 1}); err == nil {
		t.Fatal("a ticket that cannot be read must not start")
	}

	if off := intake.RequireSpecApproval(fake, tr, false); off != api.Dispatcher(fake) {
		t.Fatal("spec_approval off must leave the dispatcher unchanged")
	}
}
