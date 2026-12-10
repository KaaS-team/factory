package shadow

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/KaaS-team/factory/internal/api"
)

// MaxRuns caps the tickets Runs returns, so a long log costs at most this many tracker reads.
const MaxRuns = 50

// Runs reads an NDJSON log and returns one api.ObserveRun per ticket the factory would have
// dispatched, newest first and at most MaxRuns: its newest attempt and branch, and the human outcome trk reports. A
// ticket the tracker cannot read keeps an empty title and the unknown outcome.
func Runs(ctx context.Context, r io.Reader, trk api.Tracker) ([]api.ObserveRun, error) {
	byTicket := map[api.TicketID]*api.ObserveRun{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var rec Record
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			return nil, fmt.Errorf("shadow: line %d: %w", n, err)
		}
		if rec.Action != ActionDispatch {
			continue
		}
		run := byTicket[rec.Ticket]
		if run == nil {
			run = &api.ObserveRun{Ticket: rec.Ticket}
			byTicket[rec.Ticket] = run
		}
		run.Dispatches++
		if rec.Attempt >= run.Attempt {
			run.Attempt, run.Time = rec.Attempt, rec.Time
			if rec.Brief != nil {
				run.Repo, run.Branch = rec.Brief.Repo, rec.Brief.Branch
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	out := make([]api.ObserveRun, 0, len(byTicket))
	for _, run := range byTicket {
		out = append(out, *run)
	}
	slices.SortFunc(out, func(a, b api.ObserveRun) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(string(a.Ticket), string(b.Ticket))
	})
	if len(out) > MaxRuns {
		out = out[:MaxRuns]
	}
	for i := range out {
		out[i].Human = api.HumanOutcome{State: api.OutcomeUnknown}
		if trk == nil {
			continue
		}
		if t, err := trk.Get(ctx, out[i].Ticket); err == nil {
			out[i].Title = t.Title
		}
		if o, ok := trk.(api.Outcomes); ok {
			if h, err := o.Outcome(ctx, out[i].Ticket); err == nil {
				out[i].Human = h
			}
		}
	}
	return out, nil
}

// ReadRuns is Runs over the log at path. A missing log means no observe runs yet.
func ReadRuns(ctx context.Context, path string, trk api.Tracker) ([]api.ObserveRun, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Runs(ctx, f, trk)
}
