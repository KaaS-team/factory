package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/core"
	"github.com/KaaS-team/factory/internal/ledger"
	"github.com/KaaS-team/factory/internal/meter"
	"github.com/KaaS-team/factory/internal/reconcile"
	"github.com/KaaS-team/factory/internal/store"
)

// briefLog records the brief of every dispatch, so the test can read which prompt variant each ran.
type briefLog struct {
	*porttest.Dispatcher
	mu     sync.Mutex
	briefs map[api.TicketID]api.Brief
}

func (d *briefLog) Dispatch(ctx context.Context, b api.Brief) (api.Session, error) {
	d.mu.Lock()
	d.briefs[b.Ticket] = b
	d.mu.Unlock()
	return d.Dispatcher.Dispatch(ctx, b)
}

// TestRunLedgerRecordsWorkflowVariantAndOutcome walks `factory run`'s production parts (stagesFor,
// which picks a prompt variant per ticket, and endRun, which writes the ledger) over eight tickets of
// a workflow with two prompt variants, through to a merged PR. Every run's ledger line names the
// workflow, the variant whose prompt it ran and the merged PR outcome, and both variants ran.
func TestRunLedgerRecordsWorkflowVariantAndOutcome(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := filepath.Join(".factory", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"a", "b"} {
		body := fmt.Sprintf("Prompt %s, attempt {{ attempt }}.\n", v)
		if err := os.WriteFile(filepath.Join(dir, "w@"+v+".md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var tickets []api.Ticket
	for i := range 8 {
		tickets = append(tickets, api.Ticket{ID: api.TicketID(fmt.Sprint(100 + i)), Repo: "team/r", Title: "t",
			Body: "## Acceptance\n- AC-1: it works\n", Workflow: "w"})
	}
	tr := porttest.NewTracker(tickets...)
	obs := porttest.NewObserver()
	disp := &briefLog{Dispatcher: porttest.NewDispatcher(len(tickets)), briefs: map[api.TicketID]api.Brief{}}
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	stages, err := stagesFor(config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := core.New(core.Deps{Tracker: tr, Dispatcher: disp, Observer: obs, Store: st,
		Meter: meter.New(meter.Budgets{}, time.Now), Queue: &trackerQueue{}, Stages: stages,
		Clock: core.RealClock{}, EndRun: endRun, OnError: func(err error) { t.Error(err) }},
		core.Config{Team: "team", Reconcile: reconcile.Config{Tick: time.Minute}, EventBuffer: 64})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	c.Tick(ctx) // dispatch every ticket
	green := true
	for i, tk := range tickets {
		obs.Set(api.Observation{Ticket: tk.ID, Attempt: 1, Branch: "factory/" + string(tk.ID) + "-a1", HasReport: true,
			PR: 10 + i, ChecksGreen: &green, DiffFiles: []string{"a.go"}, LastPush: time.Now()})
	}
	c.Tick(ctx) // every report is in: each ticket's PR lands

	entries, err := ledger.Entries(".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(tickets) {
		t.Fatalf("ledger has %d runs, want %d", len(entries), len(tickets))
	}
	ran := map[string]int{}
	for _, e := range entries {
		b := disp.briefs[api.TicketID(e.Ticket.ID)]
		if e.Workflow != "w" || e.Variant == "" || e.Variant != b.Variant {
			t.Errorf("run %s: workflow %q variant %q, want w and the dispatched variant %q", e.RunID, e.Workflow, e.Variant, b.Variant)
		}
		if !strings.HasPrefix(b.Text, "Prompt "+e.Variant+",") {
			t.Errorf("run %s: variant %q ran prompt %q", e.RunID, e.Variant, b.Text)
		}
		if e.Outcome == nil || e.Outcome.Kind != "pr" || e.Outcome.State != "merged" || e.Status != "merged" {
			t.Errorf("run %s: status %q outcome %+v, want a merged pr", e.RunID, e.Status, e.Outcome)
		}
		ran[e.Variant]++
	}
	if ran["a"] == 0 || ran["b"] == 0 {
		t.Errorf("variants ran %v, want both a and b", ran)
	}
	if rows := ledger.Score(entries, ledger.ByVariant); len(rows) != 2 || rows[0].Accepted+rows[1].Accepted != len(tickets) {
		t.Errorf("metrics by variant = %+v, want two variants with every run accepted", rows)
	}
}
