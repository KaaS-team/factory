package web

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	ui "github.com/KaaS-team/ui"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/api"
)

// outcomeLabel and outcomeStatus show each api.HumanOutcome state; TestEveryOutcomeHasALabel
// holds them to every state.
var (
	outcomeLabel = map[string]string{
		api.OutcomeOpen: "Still open", api.OutcomeCompleted: "Closed as done", api.OutcomeNotPlanned: "Closed as not planned",
		api.OutcomeClosed: "Closed", api.OutcomeUnknown: "Not known",
	}
	outcomeStatus = map[string]ui.Status{
		api.OutcomeOpen: ui.StatusWait, api.OutcomeCompleted: ui.StatusPass, api.OutcomeNotPlanned: ui.StatusFail,
		api.OutcomeClosed: ui.StatusInfo, api.OutcomeUnknown: "",
	}
)

// observeRow is one observe run beside the human outcome, as the page shows it.
type observeRow struct {
	Ticket  api.TicketID
	Title   string
	Repo    string
	Branch  string
	Attempt int
	When    string
	Human   ui.Chip
	By      string
	At      string
}

type observeView struct {
	Rows        []observeRow
	Unavailable bool   // the Control keeps no observe runs
	Error       string // the runs could not be read
}

// observeRuns returns the observe runs p may read, and whether the Control keeps them at all.
func (s *server) observeRuns(r *http.Request) (runs []api.ObserveRun, kept bool, err error) {
	o, ok := s.ctl.(api.Observed)
	if !ok {
		return nil, false, nil
	}
	all, err := o.ObserveRuns(r.Context())
	if err != nil {
		return nil, true, err
	}
	p := principal(r)
	for _, run := range all {
		if s.can(r.Context(), p, contract.ActionRunRead, run.Repo) {
			runs = append(runs, run)
		}
	}
	return runs, true, nil
}

func utc(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.DateTime)
}

// observe is the page: each observe run, what the factory would have done beside what a person did.
func (s *server) observe(w http.ResponseWriter, r *http.Request) {
	runs, kept, err := s.observeRuns(r)
	v := observeView{Unavailable: !kept}
	code := http.StatusOK
	if err != nil {
		v.Error = "The observe runs could not be loaded. Reload to try again."
		code = http.StatusBadGateway
	}
	for _, run := range runs {
		label, ok := outcomeLabel[run.Human.State]
		if !ok {
			label = outcomeLabel[api.OutcomeUnknown]
		}
		v.Rows = append(v.Rows, observeRow{
			Ticket: run.Ticket, Title: run.Title, Repo: run.Repo, Branch: run.Branch, Attempt: run.Attempt,
			When: utc(run.Time), Human: ui.Chip{Label: label, Status: outcomeStatus[run.Human.State]},
			By: run.Human.By, At: utc(run.Human.At),
		})
	}
	s.render(w, r, code, "observe", page{Title: "Observe", Nav: "observe", Data: v})
}

// observeResponse is the body of GET /api/observe.
type observeResponse struct {
	Available bool             `json:"available"`
	Runs      []api.ObserveRun `json:"runs"`
}

// observeAPI is the same list as JSON for a script or another dashboard.
func (s *server) observeAPI(w http.ResponseWriter, r *http.Request) {
	runs, kept, err := s.observeRuns(r)
	if err != nil {
		apiError(w, http.StatusBadGateway, "unavailable", "the observe runs could not be loaded")
		return
	}
	if runs == nil {
		runs = []api.ObserveRun{}
	}
	writeJSON(w, http.StatusOK, observeResponse{Available: kept, Runs: runs})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// apiError writes the one JSON error envelope: code, message and a request id. It never carries the cause.
func apiError(w http.ResponseWriter, status int, code, message string) {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	writeJSON(w, status, map[string]string{"code": code, "message": message, "requestId": hex.EncodeToString(b)})
}
