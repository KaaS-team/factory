// Package steer turns a person's review of a run's diff into a message the agent reads. A review
// is a verdict (approve or request changes), an optional summary and line comments; Send delivers
// it through api.Control.Steer, which reaches a running session or queues for the next attempt.
package steer

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/KaaS-team/factory/internal/api"
)

// Verdict is what the reviewer decided.
type Verdict string

// The two verdicts a review page offers.
const (
	Approve        Verdict = "approve"
	RequestChanges Verdict = "request_changes"
)

// MaxComments bounds one review, so a crafted form cannot send the agent an unbounded message.
const MaxComments = 200

// MaxText bounds the summary and each comment body, in bytes.
const MaxText = 4000

// Comment is one comment on a line of the new side of a diff.
type Comment struct {
	File string
	Line int
	Body string
}

// Review is one submitted review.
type Review struct {
	Verdict  Verdict
	Summary  string
	Comments []Comment
}

// Differ is the optional Control read for a run's diff against its base, as unified diff text.
// Clients type-assert it; a Control without it serves no diff.
type Differ interface {
	Diff(ctx context.Context, id api.TicketID) (string, error)
}

// Approver is the optional Control write that records a person's approval of a run, so the
// factory can move it on. Send calls it on an approving review when the Control has it.
type Approver interface {
	Approve(ctx context.Context, id api.TicketID) error
}

// ErrEmpty means a request for changes carried no summary and no comment: nothing to tell the agent.
var ErrEmpty = errors.New("steer: a request for changes needs a summary or a comment")

// ErrTooLarge means the review is over MaxComments or a text is over MaxText.
var ErrTooLarge = errors.New("steer: the review is too large")

// ErrBadComment means a comment names no file or no line.
var ErrBadComment = errors.New("steer: a comment needs a file and a line")

// Validate checks r before it is sent.
func Validate(r Review) error {
	if r.Verdict != Approve && r.Verdict != RequestChanges {
		return fmt.Errorf("steer: unknown verdict %q", r.Verdict)
	}
	if len(r.Comments) > MaxComments || len(r.Summary) > MaxText {
		return ErrTooLarge
	}
	for _, c := range r.Comments {
		if c.File == "" || c.Line < 1 {
			return ErrBadComment
		}
		if len(c.Body) > MaxText {
			return ErrTooLarge
		}
	}
	if r.Verdict == RequestChanges && strings.TrimSpace(r.Summary) == "" && len(r.Comments) == 0 {
		return ErrEmpty
	}
	return nil
}

// Message is the review as the agent reads it: the verdict, the summary, then one entry per
// comment as file:line followed by the comment, indented.
func Message(r Review) string {
	var b strings.Builder
	if r.Verdict == Approve {
		b.WriteString("Review: approved.")
	} else {
		b.WriteString("Review: changes requested. Address each comment, then push.")
	}
	if s := strings.TrimSpace(r.Summary); s != "" {
		b.WriteString("\n\n")
		b.WriteString(s)
	}
	for _, c := range r.Comments {
		fmt.Fprintf(&b, "\n\n%s:%d\n", c.File, c.Line)
		for i, l := range strings.Split(strings.TrimSpace(c.Body), "\n") {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("  " + strings.TrimRight(l, "\r"))
		}
	}
	return b.String()
}

// Send validates r, steers the run with Message(r) and, for an approval, records it when ctl is an
// Approver. It reports whether the approval was recorded.
func Send(ctx context.Context, ctl api.Control, id api.TicketID, r Review) (recorded bool, err error) {
	if err := Validate(r); err != nil {
		return false, err
	}
	if err := ctl.Steer(ctx, id, Message(r)); err != nil {
		return false, err
	}
	if r.Verdict != Approve {
		return false, nil
	}
	a, ok := ctl.(Approver)
	if !ok {
		return false, nil
	}
	return true, a.Approve(ctx, id)
}
