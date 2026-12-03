package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/merge"
)

// fakeCI answers from a timeline: the state at a moment is the last entry at or before it.
type fakeCI struct {
	clock    *fakeClock
	timeline []step
	reads    int
}

type step struct {
	at time.Duration
	ci merge.CI
}

func (f *fakeCI) Status(context.Context, string) (merge.CI, error) {
	f.reads++
	st := merge.CIPending
	for _, s := range f.timeline {
		if f.clock.elapsed() >= s.at {
			st = s.ci
		}
	}
	return st, nil
}

type fakeClock struct{ start, now time.Time }

func (c *fakeClock) Now() time.Time         { return c.now }
func (c *fakeClock) elapsed() time.Duration { return c.now.Sub(c.start) }
func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

type fakeRevert struct{ reverted []string }

func (f *fakeRevert) Revert(_ context.Context, sha string) (string, error) {
	f.reverted = append(f.reverted, sha)
	return "revert-" + sha, nil
}

func watcher(timeline ...step) (*Watcher, *fakeCI, *fakeRevert, *sim, *fakeClock) {
	t0 := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	clock := &fakeClock{start: t0, now: t0}
	ci := &fakeCI{clock: clock, timeline: timeline}
	rev := &fakeRevert{}
	tickets := &sim{}
	w := &Watcher{CI: ci, Revert: rev, Tickets: tickets, Now: clock.Now, Sleep: clock.Sleep}
	return w, ci, rev, tickets, clock
}

func TestWatchRevertsOnRedInsideWindow(t *testing.T) {
	w, _, rev, tickets, clock := watcher(step{0, merge.CIPending}, step{10 * time.Minute, merge.CIGreen}, step{45 * time.Minute, merge.CIRed})
	res, err := w.Watch(context.Background(), "m1", items("a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Reverted || res.RevertSHA != "revert-m1" || len(rev.reverted) != 1 {
		t.Fatalf("got %+v reverts %v, want one revert of m1", res, rev.reverted)
	}
	if clock.elapsed() != 45*time.Minute {
		t.Fatalf("reverted at %v, want at 45m", clock.elapsed())
	}
	if len(tickets.fixes) != 2 || tickets.fixes[0].Branch != "cloud/a" || tickets.fixes[1].Branch != "cloud/b" {
		t.Fatalf("fixes %v, want one on each landed branch", tickets.fixes)
	}
}

func TestWatchHoldsWhenGreenForTheWindow(t *testing.T) {
	w, ci, rev, tickets, clock := watcher(step{5 * time.Minute, merge.CIGreen}, step{61 * time.Minute, merge.CIRed})
	res, err := w.Watch(context.Background(), "m1", items("a"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Held || res.LastCI != merge.CIGreen || len(rev.reverted)+len(tickets.fixes) != 0 {
		t.Fatalf("got %+v reverts %v fixes %v, want held", res, rev.reverted, tickets.fixes)
	}
	if clock.elapsed() != DefaultWindow || ci.reads != 61 {
		t.Fatalf("stopped at %v after %d reads, want 60m and 61 reads", clock.elapsed(), ci.reads)
	}
}

func TestWatchDoesNotRevertWhenCINeverAnswers(t *testing.T) {
	w, _, rev, _, _ := watcher()
	res, err := w.Watch(context.Background(), "m1", items("a"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Held || res.LastCI != merge.CIPending || len(rev.reverted) != 0 {
		t.Fatalf("got %+v reverts %v, want held with pending CI", res, rev.reverted)
	}
}

func TestWatchStopsOnCancel(t *testing.T) {
	w, _, _, _, _ := watcher()
	w.Sleep = sleepCtx
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Watch(ctx, "m1", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
