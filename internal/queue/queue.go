// Package queue runs one round of a speculative merge queue under a merge.Policy, files a fix ticket
// when a change's CI fails, and watches main after a landing. Every outside system is a small
// interface so a simulation can drive it.
package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/KaaS-team/factory/internal/merge"
)

// Item is one queued change and the branch it came from.
type Item struct {
	Change merge.Change
	Branch string
}

// Tester runs the gate on the given changes stacked on main, in order. Green means every check passed.
type Tester interface {
	Test(ctx context.Context, ids []string) (green bool, err error)
}

// Lander lands the given changes on main, in order, and returns the merge commit.
type Lander interface {
	Land(ctx context.Context, ids []string) (sha string, err error)
}

// Fix is a ticket asking for a red change to be fixed on its own branch.
type Fix struct {
	ChangeID string
	Branch   string
	Reason   string
}

// Tickets files fix tickets.
type Tickets interface {
	FileFix(ctx context.Context, f Fix) error
}

// Queue is one repository's merge queue.
type Queue struct {
	Policy  merge.Policy
	Test    Tester
	Land    Lander
	Tickets Tickets
	// MaxBatch caps how many changes one round stacks; zero means 8.
	MaxBatch int
}

// Round is what one round did.
type Round struct {
	Decisions map[string]merge.Decision
	// Tested is every stacked prefix the round ran, shortest first.
	Tested [][]string
	// Landed is the changes that landed, in order, and LandedSHA the merge commit.
	Landed    []string
	LandedSHA string
	// WouldLand is what Trial mode would have landed.
	WouldLand []string
	// Ejected is the changes taken off the queue, each with a fix ticket on its branch outside Trial.
	Ejected []string
}

// Run decides every item, tests the eligible ones as stacked prefixes in parallel, lands the longest
// green prefix and ejects the change that turned the next prefix red. It returns the round so far and
// the first error from a Tester, Lander or Tickets call.
func (q *Queue) Run(ctx context.Context, items []Item) (Round, error) {
	r := Round{Decisions: map[string]merge.Decision{}}
	var batch []Item
	// Trial runs the gate but changes nothing outside it: no landing and no fix tickets.
	trial := q.Policy.Mode == merge.ModeTrial
	limit := q.MaxBatch
	if limit <= 0 {
		limit = 8
	}
	for _, it := range items {
		d := q.Policy.Decide(it.Change)
		r.Decisions[it.Change.ID] = d
		switch d.Action {
		case merge.Reject:
			if it.Change.CI == merge.CIRed {
				if err := q.eject(ctx, &r, it, "CI is red", trial); err != nil {
					return r, err
				}
			}
		case merge.Trial, merge.Land:
			if len(batch) < limit {
				batch = append(batch, it)
			}
		}
	}
	if len(batch) == 0 {
		return r, nil
	}
	green, err := q.speculate(ctx, &r, batch)
	if err != nil {
		return r, err
	}
	landing := ids(batch[:green])
	if trial {
		r.WouldLand = landing
	} else if green > 0 {
		sha, err := q.Land.Land(ctx, landing)
		if err != nil {
			return r, fmt.Errorf("land %v: %w", landing, err)
		}
		r.Landed, r.LandedSHA = landing, sha
	}
	if green < len(batch) {
		culprit := batch[green]
		why := fmt.Sprintf("the gate went red when %s was stacked on %v", culprit.Change.ID, landing)
		if err := q.eject(ctx, &r, culprit, why, trial); err != nil {
			return r, err
		}
	}
	return r, nil
}

// speculate tests every prefix of batch at once and returns the length of the longest green prefix
// that has no red prefix before it; a longer green prefix past a red one is luck, not proof.
func (q *Queue) speculate(ctx context.Context, r *Round, batch []Item) (int, error) {
	n := len(batch)
	green := make([]bool, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for k := 1; k <= n; k++ {
		r.Tested = append(r.Tested, ids(batch[:k]))
		wg.Add(1)
		go func() {
			defer wg.Done()
			green[k-1], errs[k-1] = q.Test.Test(ctx, ids(batch[:k]))
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return 0, fmt.Errorf("test: %w", err)
	}
	k := 0
	for k < n && green[k] {
		k++
	}
	return k, nil
}

func (q *Queue) eject(ctx context.Context, r *Round, it Item, why string, trial bool) error {
	r.Ejected = append(r.Ejected, it.Change.ID)
	if trial || q.Tickets == nil {
		return nil
	}
	f := Fix{ChangeID: it.Change.ID, Branch: it.Branch, Reason: why}
	if err := q.Tickets.FileFix(ctx, f); err != nil {
		return fmt.Errorf("file fix for %s: %w", it.Change.ID, err)
	}
	return nil
}

func ids(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Change.ID
	}
	return out
}
