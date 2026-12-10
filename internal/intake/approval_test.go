package intake_test

import (
	"context"
	"errors"
	"path/filepath"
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
	d := intake.RequireSpecApproval(fake, tr, approvals(t), true)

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

	if off := intake.RequireSpecApproval(fake, tr, approvals(t), false); off != api.Dispatcher(fake) {
		t.Fatal("spec_approval off must leave the dispatcher unchanged")
	}
}

func approvals(t *testing.T) *intake.FileApprovals {
	t.Helper()
	a, err := intake.OpenFileApprovals(filepath.Join(t.TempDir(), "spec-approvals.json"))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// actorTracker is the fake tracker plus the LabelActor read, as the GitHub tracker has it.
type actorTracker struct{ *porttest.Tracker }

func (actorTracker) LabeledBy(context.Context, api.TicketID, string) (string, error) {
	return "alice", nil
}

// #824 follow-up: an approval binds to the spec's title and body. An approved spec edited after
// approval stops the run and the refusal names the approver; removing and re-adding the label
// approves the new text.
func TestSpecEditedAfterApprovalStopsTheRun(t *testing.T) {
	ctx := context.Background()
	tr := porttest.NewTracker(api.Ticket{ID: "T-1", Title: "Export", Body: "## Acceptance\n- CSV",
		Labels: []string{intake.LabelSpecApproved}})
	fake := porttest.NewDispatcher(3)
	store := approvals(t)
	d := intake.RequireSpecApproval(fake, actorTracker{tr}, store, true)

	if _, err := d.Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: 1}); err != nil {
		t.Fatalf("the approved spec must start: %v", err)
	}
	if a, ok, _ := store.Get("T-1"); !ok || a.Approver != "alice" || a.Hash != intake.SpecHash(tr.Tickets["T-1"]) {
		t.Fatalf("the approval must record the spec hash and the approver, got %+v %v", a, ok)
	}

	edited := tr.Tickets["T-1"]
	edited.Body = "## Acceptance\n- CSV\n- and delete every row"
	tr.Tickets["T-1"] = edited
	_, err := d.Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: 2})
	var changed intake.ErrSpecChanged
	if !errors.As(err, &changed) || changed.Ticket != "T-1" || changed.Approver != "alice" {
		t.Fatalf("a spec edited after approval must stop the run, got %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "changed after alice approved") || !strings.Contains(msg, intake.LabelSpecApproved) {
		t.Fatalf("the message must say the spec changed and how to re-approve: %q", msg)
	}
	if len(fake.Sessions) != 1 {
		t.Fatalf("no session may start for the edited spec: %v", fake.Sessions)
	}

	// Re-approve: the label comes off (the gate drops the record) and goes back on.
	edited.Labels = nil
	tr.Tickets["T-1"] = edited
	if _, err := d.Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: 3}); !errors.As(err, new(intake.ErrSpecNotApproved)) {
		t.Fatalf("without the label the spec is not approved, got %v", err)
	}
	edited.Labels = []string{intake.LabelSpecApproved}
	tr.Tickets["T-1"] = edited
	if _, err := d.Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: 4}); err != nil {
		t.Fatalf("re-adding the label approves the new text: %v", err)
	}
}

// An approved spec whose title and body are unchanged keeps running, also across a restart that
// reopens the approvals file.
func TestUnchangedApprovedSpecStillRuns(t *testing.T) {
	ctx := context.Background()
	tr := porttest.NewTracker(api.Ticket{ID: "T-1", Title: "Export", Body: "## Acceptance\n- CSV",
		Labels: []string{intake.LabelSpecApproved}})
	fake := porttest.NewDispatcher(3)
	path := filepath.Join(t.TempDir(), "spec-approvals.json")
	first, err := intake.OpenFileApprovals(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.RequireSpecApproval(fake, tr, first, true).Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	if a, _, _ := first.Get("T-1"); a.Approver != "unknown" {
		t.Fatalf("a tracker that cannot say who labelled records approver unknown, got %q", a.Approver)
	}
	reopened, err := intake.OpenFileApprovals(path)
	if err != nil {
		t.Fatal(err)
	}
	d := intake.RequireSpecApproval(fake, tr, reopened, true)
	for attempt := 2; attempt <= 3; attempt++ {
		if _, err := d.Dispatch(ctx, api.Brief{Ticket: "T-1", Attempt: attempt}); err != nil {
			t.Fatalf("attempt %d: an unchanged approved spec must still run: %v", attempt, err)
		}
	}
	if len(fake.Sessions) != 3 {
		t.Fatalf("every attempt must start a session: %v", fake.Sessions)
	}
}
