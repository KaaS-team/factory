package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/KaaS-team/factory/internal/merge"
)

// DefaultWindow is how long main is watched after a landing.
const DefaultWindow = 60 * time.Minute

// MainCI reads the CI state of a commit on main.
type MainCI interface {
	Status(ctx context.Context, sha string) (merge.CI, error)
}

// Reverter reverts a merge commit on main and returns the revert commit.
type Reverter interface {
	Revert(ctx context.Context, sha string) (string, error)
}

// Outcome is how a watch ended.
type Outcome string

const (
	// Held means main never went red inside the window.
	Held Outcome = "held"
	// Reverted means main went red and the landing was reverted.
	Reverted Outcome = "reverted"
)

// Watch is the result of watching one landing.
type Watch struct {
	Outcome   Outcome
	RevertSHA string
	// LastCI is the last state read; pending here means CI never answered inside the window.
	LastCI merge.CI
}

// Watcher watches main after a landing and reverts it on a red build.
type Watcher struct {
	CI      MainCI
	Revert  Reverter
	Tickets Tickets
	// Window defaults to DefaultWindow and Every, the poll interval, to one minute.
	Window time.Duration
	Every  time.Duration
	// Now and Sleep default to the wall clock; tests pass a fake clock.
	Now   func() time.Time
	Sleep func(context.Context, time.Duration) error
}

// Watch polls main's CI for the landed commit until the window closes. A red build at any point in
// the window reverts the landing and files a fix ticket on each landed branch. A build that is still
// pending when the window closes is not reverted: no evidence, no revert.
func (w *Watcher) Watch(ctx context.Context, sha string, landed []Item) (Watch, error) {
	now, sleep := w.Now, w.Sleep
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = sleepCtx
	}
	window, every := w.Window, w.Every
	if window <= 0 {
		window = DefaultWindow
	}
	if every <= 0 {
		every = time.Minute
	}
	end := now().Add(window)
	res := Watch{Outcome: Held, LastCI: merge.CIPending}
	for {
		st, err := w.CI.Status(ctx, sha)
		if err != nil {
			return res, fmt.Errorf("ci status %s: %w", sha, err)
		}
		res.LastCI = st
		if st == merge.CIRed {
			return w.revert(ctx, sha, landed, res)
		}
		if !now().Before(end) {
			return res, nil
		}
		if err := sleep(ctx, min(every, end.Sub(now()))); err != nil {
			return res, err
		}
	}
}

func (w *Watcher) revert(ctx context.Context, sha string, landed []Item, res Watch) (Watch, error) {
	rs, err := w.Revert.Revert(ctx, sha)
	if err != nil {
		return res, fmt.Errorf("revert %s: %w", sha, err)
	}
	res.Outcome, res.RevertSHA = Reverted, rs
	if w.Tickets == nil {
		return res, nil
	}
	for _, it := range landed {
		f := Fix{ChangeID: it.Change.ID, Branch: it.Branch, Reason: fmt.Sprintf("main went red after %s landed and was reverted by %s", sha, rs)}
		if err := w.Tickets.FileFix(ctx, f); err != nil {
			return res, fmt.Errorf("file fix for %s: %w", it.Change.ID, err)
		}
	}
	return res, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
