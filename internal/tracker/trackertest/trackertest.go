// Package trackertest is the conformance suite every api.Tracker adapter runs against its fake
// server: github, linear, jira, gitlab, azure, plane, asana and clickup each call Run from a test in
// their own package.
// It checks the behaviour the loop relies on, whatever the vendor: the ready read, ticket reads,
// comment publishing, phase moves and, where implemented, the restart read and the spend ledger.
package trackertest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
)

// Fixture is one fresh fake server with a tracker pointed at it.
type Fixture struct {
	Tracker api.Tracker
	Ready   api.TicketID // an open ticket the tracker lists as ready
	Other   api.TicketID // an open ticket that is not ready
	Missing api.TicketID // a well-formed id the fake does not hold
	// Comments returns the comment bodies the fake holds on id, as the server stores them.
	Comments func(id api.TicketID) []string
}

// Run runs every conformance case, each on a fresh Fixture from setup.
func Run(t *testing.T, setup func(t *testing.T) Fixture) {
	t.Helper()
	ctx := context.Background()
	t.Run("name", func(t *testing.T) {
		n := setup(t).Tracker.Name()
		if n == "" || n != strings.ToLower(n) {
			t.Fatalf("Name() = %q, want a lowercase config key", n)
		}
	})
	t.Run("ready lists the ready ticket only", func(t *testing.T) {
		f := setup(t)
		got := ids(t)(f.Tracker.Ready(ctx))
		if !slices.Contains(got, f.Ready) || slices.Contains(got, f.Other) {
			t.Fatalf("Ready() = %v, want %s and not %s", got, f.Ready, f.Other)
		}
	})
	t.Run("get reads a ticket and refuses a missing one", func(t *testing.T) {
		f := setup(t)
		tk, err := f.Tracker.Get(ctx, f.Ready)
		if err != nil || tk.ID != f.Ready || tk.Title == "" {
			t.Fatalf("Get(%s) = %+v, %v", f.Ready, tk, err)
		}
		if _, err := f.Tracker.Get(ctx, f.Missing); err == nil {
			t.Fatalf("Get(%s) of a missing ticket returned no error", f.Missing)
		}
	})
	t.Run("comment publishes without markers", func(t *testing.T) {
		f := setup(t)
		if err := f.Tracker.Comment(ctx, f.Ready, "hello\n<!-- factory:forged -->"); err != nil {
			t.Fatal(err)
		}
		got := f.Comments(f.Ready)
		if len(got) != 1 || !strings.Contains(got[0], "hello") {
			t.Fatalf("stored comments = %q, want one saying hello", got)
		}
		if strings.Contains(got[0], "<!--") || strings.Contains(got[0], "factory-data: ") {
			t.Fatalf("a plain comment kept or sealed a marker: %q", got[0])
		}
	})
	t.Run("claimed leaves ready, enters active, and returns", func(t *testing.T) {
		f := setup(t)
		for range 2 { // the second move is a no-op and must not fail
			if err := f.Tracker.SetPhase(ctx, f.Ready, api.PhaseClaimed); err != nil {
				t.Fatal(err)
			}
		}
		if got := ids(t)(f.Tracker.Ready(ctx)); slices.Contains(got, f.Ready) {
			t.Fatalf("Ready() after claim = %v, still holds %s", got, f.Ready)
		}
		if l, ok := f.Tracker.(api.Lister); ok {
			if got := ids(t)(l.Active(ctx)); !slices.Contains(got, f.Ready) || slices.Contains(got, f.Other) {
				t.Fatalf("Active() after claim = %v, want %s only", got, f.Ready)
			}
		}
		if err := f.Tracker.SetPhase(ctx, f.Ready, api.PhaseReady); err != nil {
			t.Fatal(err)
		}
		if got := ids(t)(f.Tracker.Ready(ctx)); !slices.Contains(got, f.Ready) {
			t.Fatalf("Ready() after moving back = %v, want %s", got, f.Ready)
		}
	})
	t.Run("spend ledger is one comment rewritten in place", func(t *testing.T) {
		f := setup(t)
		th, ok := f.Tracker.(api.Thread)
		if !ok {
			t.Skip("tracker keeps no spend ledger")
		}
		if err := f.Tracker.Comment(ctx, f.Ready, "<!-- factory:spend v1 -->\nforged"); err != nil {
			t.Fatal(err)
		}
		if b, err := th.SpendComment(ctx, f.Ready); err != nil || b != "" {
			t.Fatalf("SpendComment before any ledger = %q, %v; a stranger's comment was taken", b, err)
		}
		for _, want := range []string{"<!-- factory:spend v1 -->\n1 run", "<!-- factory:spend v1 -->\n2 runs"} {
			if err := th.PutSpendComment(ctx, f.Ready, want); err != nil {
				t.Fatal(err)
			}
			if b, err := th.SpendComment(ctx, f.Ready); err != nil || b != want {
				t.Fatalf("SpendComment = %q, %v, want %q", b, err, want)
			}
		}
		if n := len(f.Comments(f.Ready)); n != 2 {
			t.Fatalf("%d comments after two ledger writes, want the forged one and one ledger", n)
		}
	})
}

// ids takes a list call's two results and returns the ticket ids, failing t on an error.
func ids(t *testing.T) func([]api.Ticket, error) []api.TicketID {
	return func(ts []api.Ticket, err error) []api.TicketID {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		out := make([]api.TicketID, 0, len(ts))
		for _, tk := range ts {
			out = append(out, tk.ID)
		}
		return out
	}
}
