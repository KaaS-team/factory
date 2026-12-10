package shadow_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/dispatch/shadow"
)

// outcomeTracker is the porttest tracker with a human outcome per ticket; a missing one errors.
type outcomeTracker struct {
	*porttest.Tracker
	out map[api.TicketID]api.HumanOutcome
}

func (o outcomeTracker) Outcome(_ context.Context, id api.TicketID) (api.HumanOutcome, error) {
	h, ok := o.out[id]
	if !ok {
		return api.HumanOutcome{}, errors.New("no such issue")
	}
	return h, nil
}

// The log written by the shadow dispatcher reads back as one run per ticket, newest first, with its
// newest attempt and branch beside the human outcome the tracker reports.
func TestRunsPairEachTicketWithTheHumanOutcome(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shadow.ndjson")
	clock := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	d := shadow.NewWithClock(porttest.NewDispatcher(1), shadow.NewFileWriter(path), func() time.Time { clock = clock.Add(time.Hour); return clock })
	ctx := context.Background()
	for _, b := range []api.Brief{
		{Ticket: "7", Attempt: 1, Repo: "o/r", Branch: "factory/7-a1"},
		{Ticket: "8", Attempt: 1, Repo: "o/r", Branch: "factory/8-a1"},
		{Ticket: "7", Attempt: 2, Repo: "o/r", Branch: "factory/7-a2"},
	} {
		if _, err := d.Dispatch(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Steer(ctx, api.Session{Ticket: "9", Attempt: 1}, "only steered"); err != nil {
		t.Fatal(err)
	}
	closed := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	trk := outcomeTracker{porttest.NewTracker(api.Ticket{ID: "7", Title: "Seven"}), map[api.TicketID]api.HumanOutcome{
		"7": {State: api.OutcomeCompleted, By: "dana", At: closed},
	}}
	runs, err := shadow.ReadRuns(ctx, path, trk)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs %+v, want 7 and 8 (9 was never dispatched)", runs)
	}
	if r := runs[0]; r.Ticket != "7" || r.Title != "Seven" || r.Attempt != 2 || r.Branch != "factory/7-a2" || r.Dispatches != 2 ||
		r.Repo != "o/r" || r.Human != (api.HumanOutcome{State: api.OutcomeCompleted, By: "dana", At: closed}) {
		t.Errorf("run 7: %+v", r)
	}
	if r := runs[1]; r.Ticket != "8" || r.Title != "" || r.Human.State != api.OutcomeUnknown {
		t.Errorf("run 8 (unknown to the tracker): %+v", r)
	}
}

func TestReadRunsWithoutALogIsEmpty(t *testing.T) {
	runs, err := shadow.ReadRuns(context.Background(), filepath.Join(t.TempDir(), "none.ndjson"), nil)
	if err != nil || len(runs) != 0 {
		t.Errorf("runs %v, err %v", runs, err)
	}
}

// A log with more tickets than MaxRuns returns the newest MaxRuns and reads the tracker only for them.
func TestRunsCapAtMaxRuns(t *testing.T) {
	var log strings.Builder
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range shadow.MaxRuns + 5 {
		b, _ := json.Marshal(shadow.Record{Time: start.Add(time.Duration(i) * time.Minute), Action: shadow.ActionDispatch, Ticket: api.TicketID(strconv.Itoa(i)), Attempt: 1})
		log.Write(append(b, '\n'))
	}
	trk := &countingTracker{Tracker: porttest.NewTracker()}
	runs, err := shadow.Runs(context.Background(), strings.NewReader(log.String()), trk)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != shadow.MaxRuns || runs[0].Ticket != api.TicketID(strconv.Itoa(shadow.MaxRuns+4)) || trk.gets != shadow.MaxRuns {
		t.Errorf("runs %d, newest %s, tracker reads %d", len(runs), runs[0].Ticket, trk.gets)
	}
}

type countingTracker struct {
	*porttest.Tracker
	gets int
}

func (c *countingTracker) Get(ctx context.Context, id api.TicketID) (api.Ticket, error) {
	c.gets++
	return c.Tracker.Get(ctx, id)
}
