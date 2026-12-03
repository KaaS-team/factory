// Package gitlab implements api.Tracker over GitLab's REST API v4 for one project. Phases are
// labels, as on GitHub: SetPhase swaps the one factory label that shows the phase and leaves every
// other label alone. Markers ride in a sealed footer (vendorkit), so a stranger cannot forge one.
package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/audit"
	"github.com/KaaS-team/factory/internal/marker"
	"github.com/KaaS-team/factory/internal/tracker/github"
	"github.com/KaaS-team/factory/internal/tracker/sanitize"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

// Config says which project to read, how to authenticate and which label shows each phase.
type Config struct {
	BaseURL    string               // instance URL, default https://gitlab.com
	Project    string               // "group/project" path or numeric project id
	TokenEnv   string               // name of the env var holding the access token, never the token
	ReadyLabel string               // label that marks an issue ready, default factory:ready
	Phases     map[api.Phase]string // phase to label; "" means no factory label. Default: DefaultPhases
	Getenv     func(string) string  // default os.Getenv
	Client     *vendorkit.Client    // timeout and retry policy, default zero value
}

// DefaultPhases is the GitHub tracker's label for each phase, so a board reads the same on both.
var DefaultPhases = map[api.Phase]string{
	api.PhaseReady:      github.LabelReady,
	api.PhaseClaimed:    github.LabelBuilding,
	api.PhaseRunning:    github.LabelBuilding,
	api.PhaseStalled:    github.LabelBuilding,
	api.PhaseRetryQueue: github.LabelBuilding,
	api.PhaseDone:       github.LabelInReview,
	api.PhaseQueued:     github.LabelInReview,
	api.PhaseMerged:     "",
	api.PhaseNeedsHuman: github.LabelNeedsHuman,
	api.PhaseCanceled:   "",
}

var (
	_ api.Lister = (*Tracker)(nil)
	_ api.Thread = (*Tracker)(nil)
)

// Tracker is a GitLab-backed api.Tracker. A ticket id is the issue's project-scoped iid.
type Tracker struct {
	cfg  Config
	http *vendorkit.Client
}

const perPage = 100

// New checks the config and returns a tracker. It makes no request.
func New(cfg Config) (*Tracker, error) {
	switch {
	case cfg.Project == "":
		return nil, errors.New("gitlab: project is required")
	case cfg.TokenEnv == "":
		return nil, errors.New("gitlab: token_env is required")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://gitlab.com"
	}
	if cfg.ReadyLabel == "" {
		cfg.ReadyLabel = github.LabelReady
	}
	if cfg.Phases == nil {
		cfg.Phases = DefaultPhases
	}
	if cfg.Getenv == nil {
		cfg.Getenv = os.Getenv
	}
	c := cfg.Client
	if c == nil {
		c = &vendorkit.Client{}
	}
	return &Tracker{cfg: cfg, http: c}, nil
}

// Name is "gitlab".
func (t *Tracker) Name() string { return "gitlab" }

type issue struct {
	IID         int      `json:"iid"`
	Title       string   `json:"title"`
	Description *string  `json:"description"`
	Labels      []string `json:"labels"`
	CreatedAt   string   `json:"created_at"`
}

type note struct {
	ID   int    `json:"id"`
	Body string `json:"body"`
}

func (t *Tracker) token() (string, error) {
	tok := t.cfg.Getenv(t.cfg.TokenEnv)
	if tok == "" {
		return "", fmt.Errorf("gitlab: env var %s is not set", t.cfg.TokenEnv)
	}
	return tok, nil
}

// call sends one request to /api/v4/projects/<project><path> and decodes the answer into out.
func (t *Tracker) call(ctx context.Context, method, path string, query url.Values, in, out any) error {
	tok, err := t.token()
	if err != nil {
		return err
	}
	u := strings.TrimRight(t.cfg.BaseURL, "/") + "/api/v4/projects/" + url.PathEscape(t.cfg.Project) + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	h := http.Header{"Private-Token": {tok}, "Accept": {"application/json"}}
	var body []byte
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return err
		}
		h.Set("Content-Type", "application/json")
	}
	raw, err := t.http.Do(ctx, method, u, h, body)
	if err != nil {
		return fmt.Errorf("gitlab: %w", err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("gitlab: bad response: %w", err)
	}
	return nil
}

func iid(id api.TicketID) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(string(id), "#"))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("gitlab: ticket id %q is not an issue iid", id)
	}
	return n, nil
}

func ticket(i issue) api.Ticket {
	tk := api.Ticket{ID: api.TicketID(strconv.Itoa(i.IID)), Title: i.Title, Labels: i.Labels}
	if i.Description != nil {
		tk.Body = *i.Description
	}
	tk.CreatedAt, _ = time.Parse(time.RFC3339, i.CreatedAt)
	return tk
}

// labeled lists open issues carrying label, oldest first, page by page.
func (t *Tracker) labeled(ctx context.Context, label string) ([]api.Ticket, error) {
	var out []api.Ticket
	for page := 1; ; page++ {
		q := url.Values{"state": {"opened"}, "labels": {label}, "order_by": {"created_at"}, "sort": {"asc"},
			"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}
		var got []issue
		if err := t.call(ctx, http.MethodGet, "/issues", q, nil, &got); err != nil {
			return nil, err
		}
		for _, i := range got {
			out = append(out, ticket(i))
		}
		if len(got) < perPage {
			return out, nil
		}
	}
}

// Ready lists open issues that carry the ready label, oldest first.
func (t *Tracker) Ready(ctx context.Context) ([]api.Ticket, error) {
	return t.labeled(ctx, t.cfg.ReadyLabel)
}

// activeLabels are the labels mapped to a phase from claimed to merge-queue, less any label that
// also shows a finished or parked phase, sorted.
func (t *Tracker) activeLabels() []string {
	active := map[string]bool{}
	for _, p := range []api.Phase{api.PhaseClaimed, api.PhaseRunning, api.PhaseStalled, api.PhaseRetryQueue, api.PhaseQueued} {
		if n := t.cfg.Phases[p]; n != "" {
			active[n] = true
		}
	}
	for _, p := range []api.Phase{api.PhaseReady, api.PhaseDone, api.PhaseMerged, api.PhaseNeedsHuman, api.PhaseCanceled} {
		delete(active, t.cfg.Phases[p])
	}
	delete(active, t.cfg.ReadyLabel)
	out := make([]string, 0, len(active))
	for n := range active {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Active lists open issues carrying an active phase label, oldest first. The issues API ANDs its
// labels filter, so it asks once per label and merges.
func (t *Tracker) Active(ctx context.Context) ([]api.Ticket, error) {
	seen := map[api.TicketID]bool{}
	var out []api.Ticket
	for _, l := range t.activeLabels() {
		got, err := t.labeled(ctx, l)
		if err != nil {
			return nil, err
		}
		for _, tk := range got {
			if !seen[tk.ID] {
				seen[tk.ID] = true
				out = append(out, tk)
			}
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out, nil
}

func (t *Tracker) raw(ctx context.Context, id api.TicketID) (int, issue, error) {
	n, err := iid(id)
	if err != nil {
		return 0, issue{}, err
	}
	var i issue
	if err := t.call(ctx, http.MethodGet, "/issues/"+strconv.Itoa(n), nil, nil, &i); err != nil {
		return 0, issue{}, err
	}
	return n, i, nil
}

// Get reads one issue by iid.
func (t *Tracker) Get(ctx context.Context, id api.TicketID) (api.Ticket, error) {
	_, i, err := t.raw(ctx, id)
	if err != nil {
		return api.Ticket{}, err
	}
	return ticket(i), nil
}

// Comment adds a note through sanitize.Publication, unless ctx came from marker.Allow: the caller
// then built body itself and its markers go out in a sealed footer.
func (t *Tracker) Comment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.comment", string(id), string(id), &err)
	tok, err := t.token()
	if err != nil {
		return err
	}
	n, err := iid(id)
	if err != nil {
		return err
	}
	if !marker.Allowed(ctx) {
		body = sanitize.Publication(body, sanitize.DefaultOptions())
	}
	in := map[string]string{"body": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment")}
	return t.call(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/notes", n), nil, in, nil)
}

func (t *Tracker) owned(label string) bool {
	if label == "" {
		return false
	}
	if label == t.cfg.ReadyLabel {
		return true
	}
	for _, l := range t.cfg.Phases {
		if l == label {
			return true
		}
	}
	return false
}

// SetPhase swaps the issue's factory labels for the one mapped to p, in one update. Labels the
// factory does not own are never touched. A phase missing from the map is an error.
func (t *Tracker) SetPhase(ctx context.Context, id api.TicketID, p api.Phase) (err error) {
	defer audit.Done(ctx, "tracker.set_phase", string(id), string(id), &err)
	target, ok := t.cfg.Phases[p]
	if !ok {
		return fmt.Errorf("gitlab: no label mapped for phase %q", p)
	}
	n, i, err := t.raw(ctx, id)
	if err != nil {
		return err
	}
	var remove []string
	has := false
	for _, l := range i.Labels {
		switch {
		case l == target:
			has = true
		case t.owned(l):
			remove = append(remove, l)
		}
	}
	in := map[string]string{}
	if len(remove) > 0 {
		in["remove_labels"] = strings.Join(remove, ",")
	}
	if target != "" && !has {
		in["add_labels"] = target
	}
	if len(in) == 0 {
		return nil
	}
	return t.call(ctx, http.MethodPut, "/issues/"+strconv.Itoa(n), nil, in, nil)
}

// spend finds the spend note: the one whose sealed footer holds and whose original carries the
// marker. It returns the issue iid, the note id (0 when none) and the original body.
func (t *Tracker) spend(ctx context.Context, id api.TicketID) (n, noteID int, body string, err error) {
	tok, err := t.token()
	if err != nil {
		return 0, 0, "", err
	}
	if n, err = iid(id); err != nil {
		return 0, 0, "", err
	}
	seal := vendorkit.HMACSeal(tok)
	for page := 1; ; page++ {
		q := url.Values{"sort": {"asc"}, "order_by": {"created_at"}, "per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}
		var got []note
		if err := t.call(ctx, http.MethodGet, fmt.Sprintf("/issues/%d/notes", n), q, nil, &got); err != nil {
			return 0, 0, "", err
		}
		for _, c := range got {
			if b, ok := vendorkit.DecodeBody(c.Body, seal, "comment"); ok && strings.Contains(b, vendorkit.SpendMarker) {
				return n, c.ID, b, nil
			}
		}
		if len(got) < perPage {
			return n, 0, "", nil
		}
	}
}

// SpendComment returns the spend ledger note on the issue, or "" when none exists.
func (t *Tracker) SpendComment(ctx context.Context, id api.TicketID) (string, error) {
	_, _, b, err := t.spend(ctx, id)
	return b, err
}

// PutSpendComment updates the issue's spend ledger note in place, or adds it the first time.
func (t *Tracker) PutSpendComment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.put_spend_comment", string(id), string(id), &err)
	n, c, _, err := t.spend(ctx, id)
	if err != nil {
		return err
	}
	if c == 0 {
		return t.Comment(marker.Allow(ctx), id, body)
	}
	tok, _ := t.token()
	in := map[string]string{"body": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment")}
	return t.call(ctx, http.MethodPut, fmt.Sprintf("/issues/%d/notes/%d", n, c), nil, in, nil)
}
