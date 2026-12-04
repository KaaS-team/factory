package steer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
)

// agentControl is a Control whose Steer reaches a fake agent session through a fake Dispatcher,
// the path the core takes for a running ticket.
type agentControl struct {
	*porttest.Control
	agent    *porttest.Dispatcher
	session  api.Session
	approved []api.TicketID
}

func (c *agentControl) Steer(ctx context.Context, _ api.TicketID, m string) error {
	return c.agent.Steer(ctx, c.session, m)
}

// approving adds the optional Approver.
type approving struct{ *agentControl }

func (c approving) Approve(_ context.Context, id api.TicketID) error {
	c.approved = append(c.approved, id)
	return nil
}

func newAgent(t *testing.T) *agentControl {
	t.Helper()
	d := porttest.NewDispatcher(1)
	s, err := d.Dispatch(context.Background(), api.Brief{Ticket: "101", Attempt: 1})
	if err != nil {
		t.Fatal(err)
	}
	return &agentControl{Control: porttest.NewControl(api.Board{}), agent: d, session: s}
}

func TestCommentReachesTheAgent(t *testing.T) {
	c := newAgent(t)
	r := Review{Verdict: RequestChanges, Summary: "Close, two things.", Comments: []Comment{
		{File: "internal/web/diff.go", Line: 12, Body: "Bound this loop.\nIt reads user input."},
		{File: "README.md", Line: 3, Body: "Typo"},
	}}
	recorded, err := Send(context.Background(), c, "101", r)
	if err != nil || recorded {
		t.Fatalf("send: recorded=%v err=%v", recorded, err)
	}
	want := "101-a1: Review: changes requested. Address each comment, then push.\n\nClose, two things." +
		"\n\ninternal/web/diff.go:12\n  Bound this loop.\n  It reads user input.\n\nREADME.md:3\n  Typo"
	if len(c.agent.Steers) != 1 || c.agent.Steers[0] != want {
		t.Fatalf("agent got %q\nwant %q", c.agent.Steers, want)
	}
}

func TestApproveRecordsWhenSupported(t *testing.T) {
	c := newAgent(t)
	recorded, err := Send(context.Background(), c, "101", Review{Verdict: Approve})
	if err != nil || recorded {
		t.Fatalf("plain control: recorded=%v err=%v", recorded, err)
	}
	if len(c.agent.Steers) != 1 || !strings.HasSuffix(c.agent.Steers[0], "Review: approved.") {
		t.Fatalf("agent got %q", c.agent.Steers)
	}
	a := approving{c}
	recorded, err = Send(context.Background(), a, "101", Review{Verdict: Approve})
	if err != nil || !recorded || len(c.approved) != 1 {
		t.Fatalf("approver: recorded=%v err=%v approved=%v", recorded, err, c.approved)
	}
	if _, err := Send(context.Background(), a, "101", Review{Verdict: RequestChanges, Summary: "no"}); err != nil || len(c.approved) != 1 {
		t.Fatalf("a request for changes approved: %v %v", err, c.approved)
	}
}

func TestValidate(t *testing.T) {
	long := strings.Repeat("x", MaxText+1)
	many := make([]Comment, MaxComments+1)
	for i := range many {
		many[i] = Comment{File: "a", Line: 1, Body: "b"}
	}
	cases := []struct {
		name string
		r    Review
		want error
	}{
		{"empty request", Review{Verdict: RequestChanges, Summary: "  "}, ErrEmpty},
		{"long summary", Review{Verdict: Approve, Summary: long}, ErrTooLarge},
		{"long comment", Review{Verdict: Approve, Comments: []Comment{{File: "a", Line: 1, Body: long}}}, ErrTooLarge},
		{"too many", Review{Verdict: RequestChanges, Comments: many}, ErrTooLarge},
		{"no line", Review{Verdict: RequestChanges, Comments: []Comment{{File: "a", Body: "b"}}}, ErrBadComment},
		{"approve alone", Review{Verdict: Approve}, nil},
	}
	for _, c := range cases {
		if err := Validate(c.r); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if Validate(Review{Verdict: "merge"}) == nil {
		t.Error("an unknown verdict passed")
	}
	ctl := newAgent(t)
	if _, err := Send(context.Background(), ctl, "101", Review{Verdict: RequestChanges}); !errors.Is(err, ErrEmpty) || len(ctl.agent.Steers) != 0 {
		t.Errorf("an invalid review was sent: %v %v", err, ctl.agent.Steers)
	}
}
