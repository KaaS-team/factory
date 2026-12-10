package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
)

// sampleObserved is two observe runs: 101, which a person closed as done, and 103, still open.
func sampleObserved() []api.ObserveRun {
	return []api.ObserveRun{
		{Ticket: "101", Repo: "acme/api", Title: "Add retry to webhook", Attempt: 1, Branch: "factory/101-a1", Dispatches: 1,
			Time:  time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
			Human: api.HumanOutcome{State: api.OutcomeCompleted, By: "dana", At: time.Date(2026, 12, 2, 16, 30, 0, 0, time.UTC)}},
		{Ticket: "103", Repo: "acme/web", Title: "Login page", Attempt: 2, Branch: "factory/103-a2", Dispatches: 2,
			Time: time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC), Human: api.HumanOutcome{State: api.OutcomeOpen}},
	}
}

func TestEveryOutcomeHasALabel(t *testing.T) {
	for _, st := range []string{api.OutcomeOpen, api.OutcomeCompleted, api.OutcomeNotPlanned, api.OutcomeClosed, api.OutcomeUnknown} {
		if outcomeLabel[st] == "" {
			t.Errorf("outcome %q has no label", st)
		}
		if _, ok := outcomeStatus[st]; !ok {
			t.Errorf("outcome %q has no status", st)
		}
	}
	if len(outcomeLabel) != 5 || len(outcomeStatus) != 5 {
		t.Errorf("labels %d, statuses %d: a state was added without a test case", len(outcomeLabel), len(outcomeStatus))
	}
}

// The API lists each observe run with the human outcome for the same ticket, and only the runs the
// caller's repos allow.
func TestObserveAPIListsRunBesideHumanOutcome(t *testing.T) {
	h := enterprise(newFleet(t))
	rec := call(t, h, http.MethodGet, "/api/observe", "viewer", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /api/observe: %d %s\n%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	var got observeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Available || len(got.Runs) != 2 {
		t.Fatalf("got %+v, want two runs", got)
	}
	r := got.Runs[0]
	if r.Ticket != "101" || r.Branch != "factory/101-a1" || r.Human.State != api.OutcomeCompleted || r.Human.By != "dana" {
		t.Errorf("run 101: %+v, want the would-be branch beside the human outcome", r)
	}
	if got.Runs[1].Ticket != "103" || got.Runs[1].Human.State != api.OutcomeOpen {
		t.Errorf("run 103: %+v", got.Runs[1])
	}

	rec = call(t, h, http.MethodGet, "/api/observe", "web-only", nil)
	got = observeResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Runs) != 1 || got.Runs[0].Ticket != "103" {
		t.Errorf("web-only sees %+v, want only 103 in acme/web", got.Runs)
	}

	rec = call(t, h, http.MethodGet, "/api/observe", "", nil)
	var env map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || rec.Code != http.StatusUnauthorized || env["code"] != "unauthenticated" || env["requestId"] == "" {
		t.Errorf("signed out: %d %s, want the 401 envelope", rec.Code, rec.Body)
	}
}

// The page shows the would-be run and the human outcome in the same row.
func TestObservePageListsRunBesideHumanOutcome(t *testing.T) {
	rec := call(t, enterprise(newFleet(t)), http.MethodGet, "/observe", "viewer", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /observe: %d\n%s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	row := regexp.MustCompile(`(?s)<tr id="observe-101".*?</tr>`).FindString(body)
	for _, want := range []string{"Add retry to webhook", "factory/101-a1", `data-col="human"`, "Closed as done", "by dana", "2026-12-02 16:30:00"} {
		if !strings.Contains(row, want) {
			t.Errorf("row 101 lacks %q:\n%s", want, row)
		}
	}
	if row := regexp.MustCompile(`(?s)<tr id="observe-103".*?</tr>`).FindString(body); !strings.Contains(row, "Still open") {
		t.Errorf("row 103 lacks the open outcome:\n%s", row)
	}
	if !strings.Contains(body, `href="/observe" aria-current="page"`) {
		t.Error("the nav does not mark Observe current")
	}
}

// A Control that keeps no observe runs gets the empty state, and the API says so.
func TestObserveUnavailable(t *testing.T) {
	h := Handler(porttest.NewControl(sampleBoard()), Options{})
	if rec := call(t, h, http.MethodGet, "/observe", "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No observe runs kept") {
		t.Errorf("page: %d\n%s", rec.Code, rec.Body)
	}
	rec := call(t, h, http.MethodGet, "/api/observe", "", nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"available":false,"runs":[]}` {
		t.Errorf("api: %d %s", rec.Code, rec.Body)
	}
}

// brokenObserve is a fleet whose observe runs cannot be read.
type brokenObserve struct{ *fleet }

func (brokenObserve) ObserveRuns(context.Context) ([]api.ObserveRun, error) {
	return nil, errors.New("log unreadable")
}
