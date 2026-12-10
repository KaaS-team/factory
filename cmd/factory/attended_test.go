package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/dispatch/shadow"
)

// TestDashboardShowsAttention runs `factory dashboard` and reads the inbox and the board: the
// Control the command serves keeps the attention store, so the inbox lists the items most urgent
// first and the board card carries its evidence badge.
func TestDashboardShowsAttention(t *testing.T) {
	t.Chdir(t.TempDir())
	st, err := attention.Open(attentionFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Raise(attention.PlanApproval, "101", "plan waits"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Raise(attention.BudgetStop, "202", "budget hit"); err != nil {
		t.Fatal(err)
	}
	old := newControl
	newControl = func(config.Config) (api.Control, error) {
		return porttest.NewControl(api.Board{Slots: []api.Slot{{Ticket: api.Ticket{ID: "101", Title: "Alpha task"}, Phase: api.PhaseRunning}}}), nil
	}
	t.Cleanup(func() { newControl = old })
	base := serveDashboard(t)

	inbox := getURL(t, base+"/attention")
	b, p := strings.Index(inbox, "Stopped at its budget"), strings.Index(inbox, "Plan to approve")
	if b < 0 || p < 0 || b > p {
		t.Errorf("inbox: want the budget stop listed before the plan approval, got budget at %d, plan at %d\n%s", b, p, inbox)
	}
	if board := getURL(t, base+"/"); !strings.Contains(board, "Plan waiting") {
		t.Errorf("board: want the Plan waiting badge on ticket 101\n%s", board)
	}
}

// serveDashboard runs `factory dashboard` until the test ends and returns its base URL.
func serveDashboard(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	root := newRoot()
	root.SetOut(pw)
	root.SetArgs([]string{"dashboard", "--addr", "127.0.0.1:0"})
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return strings.TrimSpace(strings.TrimPrefix(line, "dashboard on "))
}

// outcomeTracker is the porttest tracker that also reports a human outcome per ticket.
type outcomeTracker struct {
	*porttest.Tracker
	out map[api.TicketID]api.HumanOutcome
}

func (o outcomeTracker) Outcome(_ context.Context, id api.TicketID) (api.HumanOutcome, error) {
	return o.out[id], nil
}

// TestDashboardShowsObserveRuns runs `factory dashboard` in a repo whose shadow log holds an observe
// run: the API and the page list it beside the human outcome the configured tracker reports.
func TestDashboardShowsObserveRuns(t *testing.T) {
	t.Chdir(t.TempDir())
	d := shadow.New(porttest.NewDispatcher(1), shadow.NewFileWriter(shadow.DefaultPath))
	if _, err := d.Dispatch(context.Background(), api.Brief{Ticket: "7", Attempt: 1, Repo: "acme/shop", Branch: "factory/7-a1"}); err != nil {
		t.Fatal(err)
	}
	trk := outcomeTracker{porttest.NewTracker(api.Ticket{ID: "7", Title: "Seven", Repo: "acme/shop"}),
		map[api.TicketID]api.HumanOutcome{"7": {State: api.OutcomeCompleted, By: "dana"}}}
	trackers["fake-observe"] = func(config.Config) (api.Tracker, error) { return trk, nil }
	t.Cleanup(func() { delete(trackers, "fake-observe") })
	t.Setenv("FACTORY_TRACKER", "fake-observe")
	old := newControl
	newControl = func(config.Config) (api.Control, error) { return porttest.NewControl(api.Board{}), nil }
	t.Cleanup(func() { newControl = old })
	base := serveDashboard(t)

	var got struct{ Runs []api.ObserveRun }
	if err := json.Unmarshal([]byte(getURL(t, base+"/api/observe")), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 1 || got.Runs[0].Ticket != "7" || got.Runs[0].Title != "Seven" || got.Runs[0].Branch != "factory/7-a1" ||
		got.Runs[0].Human.State != api.OutcomeCompleted || got.Runs[0].Human.By != "dana" {
		t.Errorf("/api/observe: %+v", got.Runs)
	}
	page := getURL(t, base+"/observe")
	for _, want := range []string{`id="observe-7"`, "factory/7-a1", "Closed as done", "by dana"} {
		if !strings.Contains(page, want) {
			t.Errorf("/observe lacks %q\n%s", want, page)
		}
	}
}

func getURL(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	return string(body)
}
