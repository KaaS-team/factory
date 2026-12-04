package core

import (
	"context"
	"fmt"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/events"
	"github.com/KaaS-team/factory/internal/graph"
	"github.com/KaaS-team/factory/internal/steer"
)

// KindApproved is a person's approval of a run from the review page. Data: resumed, true when it
// also released a ticket waiting on plan approval.
const KindApproved = "approved"

var (
	_ steer.Differ   = (*Core)(nil)
	_ steer.Approver = (*Core)(nil)
)

// publishOutput publishes one chunk of a session's raw output. It takes no Core lock: the
// dispatcher calls it from the goroutine that reads the agent.
func (c *Core) publishOutput(id api.TicketID, ch events.Chunk) {
	c.hub.emit(events.KindOutput, id, events.Output(c.d.Clock.Now(), id, ch).Data)
}

// branchOf is the branch an attempt works on; start hands it to the dispatcher.
func branchOf(id api.TicketID, attempt int) string {
	return fmt.Sprintf("factory/%s-a%d", id, attempt)
}

// Diff returns the unified diff of the ticket's newest attempt against the base: its worktree
// while the session has one, else its branch.
func (c *Core) Diff(ctx context.Context, id api.TicketID) (string, error) {
	if c.d.Diffs == nil {
		return "", &api.StateError{Msg: "this factory serves no diff"}
	}
	c.mu.Lock()
	c.recover(ctx)
	attempt := c.attempts[id]
	if e, ok := c.state.Entries[id]; ok {
		attempt = max(attempt, e.Attempt)
	}
	c.mu.Unlock()
	if attempt == 0 {
		return "", &api.StateError{Msg: fmt.Sprintf("ticket %s has not run", id)}
	}
	return c.d.Diffs.Diff(ctx, id, attempt, branchOf(id, attempt), c.cfg.Reconcile.Base)
}

// Approve records a person's approval of a run. A ticket parked on plan approval moves on, as
// `/factory approve` would move it.
func (c *Core) Approve(ctx context.Context, id api.TicketID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recover(ctx)
	resumed := false
	if c.parked[id] {
		if err := c.resume(ctx, id, graph.Pass, ""); err != nil {
			return err
		}
		resumed = true
	}
	c.hub.emit(KindApproved, id, map[string]any{"resumed": resumed})
	return nil
}
