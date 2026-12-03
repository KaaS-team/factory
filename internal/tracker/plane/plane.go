// Package plane implements api.Tracker over Plane's REST API v1 for one project. Phases are work
// item labels, held by id: SetPhase swaps the one factory label that shows the phase, in one update,
// and creates a missing label first. Plane stores comments as HTML, so a comment goes out as escaped
// paragraphs and is read back as text. Markers ride in a sealed footer (vendorkit).
package plane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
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
	BaseURL    string               // instance URL, default https://api.plane.so
	Workspace  string               // workspace slug
	Project    string               // project id (a UUID)
	TokenEnv   string               // name of the env var holding the API key, never the key
	ReadyLabel string               // label that marks a work item ready, default factory:ready
	Phases     map[api.Phase]string // phase to label; "" means no factory label. Default: github.PhaseLabels()
	Getenv     func(string) string  // default os.Getenv
	Client     *vendorkit.Client    // timeout and retry policy, default zero value
}

var (
	_ api.Lister = (*Tracker)(nil)
	_ api.Thread = (*Tracker)(nil)
)

// Tracker is a Plane-backed api.Tracker. A ticket id is the work item id (a UUID).
type Tracker struct {
	cfg  Config
	http *vendorkit.Client
}

const perPage = 100

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// New checks the config and returns a tracker. It makes no request.
func New(cfg Config) (*Tracker, error) {
	switch {
	case cfg.Workspace == "":
		return nil, errors.New("plane: workspace is required")
	case cfg.Project == "":
		return nil, errors.New("plane: project is required")
	case cfg.TokenEnv == "":
		return nil, errors.New("plane: token_env is required")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.plane.so"
	}
	if cfg.ReadyLabel == "" {
		cfg.ReadyLabel = github.LabelReady
	}
	if cfg.Phases == nil {
		cfg.Phases = github.PhaseLabels()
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

// Name is "plane".
func (t *Tracker) Name() string { return "plane" }

type item struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description_html"`
	Labels      []string `json:"labels"` // label ids
	CreatedAt   string   `json:"created_at"`
	State       struct {
		Group string `json:"group"`
	} `json:"state"` // asked for with expand=state
}

type label struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type comment struct {
	ID   string `json:"id"`
	HTML string `json:"comment_html"`
}

// page is Plane's cursor envelope around a list.
type page[T any] struct {
	Results     []T    `json:"results"`
	NextCursor  string `json:"next_cursor"`
	NextResults bool   `json:"next_page_results"`
}

func (t *Tracker) token() (string, error) {
	tok := t.cfg.Getenv(t.cfg.TokenEnv)
	if tok == "" {
		return "", fmt.Errorf("plane: env var %s is not set", t.cfg.TokenEnv)
	}
	return tok, nil
}

// call sends one request to /api/v1/workspaces/<slug>/projects/<project><path> and decodes the
// answer into out.
func (t *Tracker) call(ctx context.Context, method, path string, query url.Values, in, out any) error {
	tok, err := t.token()
	if err != nil {
		return err
	}
	u := strings.TrimRight(t.cfg.BaseURL, "/") + "/api/v1/workspaces/" + url.PathEscape(t.cfg.Workspace) +
		"/projects/" + url.PathEscape(t.cfg.Project) + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	h := http.Header{"X-Api-Key": {tok}, "Accept": {"application/json"}}
	var body []byte
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return err
		}
		h.Set("Content-Type", "application/json")
	}
	raw, err := t.http.Do(ctx, method, u, h, body)
	if err != nil {
		return fmt.Errorf("plane: %w", err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("plane: bad response: %w", err)
	}
	return nil
}

// all reads every page of a cursor-paged list.
func all[T any](ctx context.Context, t *Tracker, path string, query url.Values) ([]T, error) {
	var out []T
	cursor := ""
	for {
		q := url.Values{"per_page": {fmt.Sprint(perPage)}}
		for k, v := range query {
			q[k] = v
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var got page[T]
		if err := t.call(ctx, http.MethodGet, path, q, nil, &got); err != nil {
			return nil, err
		}
		out = append(out, got.Results...)
		if !got.NextResults || got.NextCursor == "" || got.NextCursor == cursor {
			return out, nil
		}
		cursor = got.NextCursor
	}
}

func checkID(id api.TicketID) (string, error) {
	s := string(id)
	if !uuidRe.MatchString(s) {
		return "", fmt.Errorf("plane: ticket id %q is not a work item id", id)
	}
	return s, nil
}

// labels maps label id to name and name to id for the project.
func (t *Tracker) labels(ctx context.Context) (byID, byName map[string]string, err error) {
	ls, err := all[label](ctx, t, "/labels/", nil)
	if err != nil {
		return nil, nil, err
	}
	byID, byName = map[string]string{}, map[string]string{}
	for _, l := range ls {
		byID[l.ID] = l.Name
		byName[l.Name] = l.ID
	}
	return byID, byName, nil
}

func ticket(i item, byID map[string]string) api.Ticket {
	tk := api.Ticket{ID: api.TicketID(i.ID), Title: i.Name, Body: textOf(i.Description)}
	for _, l := range i.Labels {
		if n, ok := byID[l]; ok {
			tk.Labels = append(tk.Labels, n)
		}
	}
	tk.CreatedAt, _ = time.Parse(time.RFC3339Nano, i.CreatedAt)
	return tk
}

func open(i item) bool { return i.State.Group != "completed" && i.State.Group != "cancelled" }

// withLabels lists open work items that carry any of names, oldest first. Plane has no label
// filter on this route, so it reads the project's items and filters here.
func (t *Tracker) withLabels(ctx context.Context, names ...string) ([]api.Ticket, error) {
	byID, byName, err := t.labels(ctx)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, n := range names {
		if id, ok := byName[n]; ok {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil, nil
	}
	items, err := all[item](ctx, t, "/work-items/", url.Values{"expand": {"state"}, "order_by": {"created_at"}})
	if err != nil {
		return nil, err
	}
	var out []api.Ticket
	for _, i := range items {
		if open(i) && slices.ContainsFunc(i.Labels, func(l string) bool { return want[l] }) {
			out = append(out, ticket(i, byID))
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out, nil
}

// Ready lists open work items that carry the ready label, oldest first.
func (t *Tracker) Ready(ctx context.Context) ([]api.Ticket, error) {
	return t.withLabels(ctx, t.cfg.ReadyLabel)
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

// Active lists open work items carrying an active phase label, oldest first.
func (t *Tracker) Active(ctx context.Context) ([]api.Ticket, error) {
	return t.withLabels(ctx, t.activeLabels()...)
}

func (t *Tracker) raw(ctx context.Context, id api.TicketID) (string, item, error) {
	s, err := checkID(id)
	if err != nil {
		return "", item{}, err
	}
	var i item
	if err := t.call(ctx, http.MethodGet, "/work-items/"+s+"/", url.Values{"expand": {"state"}}, nil, &i); err != nil {
		return "", item{}, err
	}
	return s, i, nil
}

// Get reads one work item by id.
func (t *Tracker) Get(ctx context.Context, id api.TicketID) (api.Ticket, error) {
	_, i, err := t.raw(ctx, id)
	if err != nil {
		return api.Ticket{}, err
	}
	byID, _, err := t.labels(ctx)
	if err != nil {
		return api.Ticket{}, err
	}
	return ticket(i, byID), nil
}

// htmlOf renders text as one escaped paragraph per line, so nothing in it is taken for markup.
func htmlOf(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString("<p>" + html.EscapeString(line) + "</p>")
	}
	return b.String()
}

var (
	breakRe = regexp.MustCompile(`(?i)</p>|<br\s*/?>`)
	tagRe   = regexp.MustCompile(`<[^>]*>`)
)

// textOf reads HTML back as text: a paragraph end or line break is a newline, other tags go.
func textOf(s string) string {
	s = breakRe.ReplaceAllString(s, "\n")
	return strings.TrimRight(html.UnescapeString(tagRe.ReplaceAllString(s, "")), "\n")
}

// Comment adds a work item comment through sanitize.Publication, unless ctx came from
// marker.Allow: the caller then built body itself and its markers go out in a sealed footer.
func (t *Tracker) Comment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.comment", string(id), string(id), &err)
	tok, err := t.token()
	if err != nil {
		return err
	}
	s, err := checkID(id)
	if err != nil {
		return err
	}
	if !marker.Allowed(ctx) {
		body = sanitize.Publication(body, sanitize.DefaultOptions())
	}
	in := map[string]string{"comment_html": htmlOf(vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment"))}
	return t.call(ctx, http.MethodPost, "/work-items/"+s+"/comments/", nil, in, nil)
}

func (t *Tracker) owned(name string) bool {
	if name == "" {
		return false
	}
	if name == t.cfg.ReadyLabel {
		return true
	}
	for _, l := range t.cfg.Phases {
		if l == name {
			return true
		}
	}
	return false
}

// SetPhase swaps the work item's factory labels for the one mapped to p, in one update, creating
// the target label in the project when it is missing. Labels the factory does not own are never
// touched. A phase missing from the map is an error.
func (t *Tracker) SetPhase(ctx context.Context, id api.TicketID, p api.Phase) (err error) {
	defer audit.Done(ctx, "tracker.set_phase", string(id), string(id), &err)
	target, ok := t.cfg.Phases[p]
	if !ok {
		return fmt.Errorf("plane: no label mapped for phase %q", p)
	}
	s, i, err := t.raw(ctx, id)
	if err != nil {
		return err
	}
	byID, byName, err := t.labels(ctx)
	if err != nil {
		return err
	}
	keep := []string{}
	has, changed := false, false
	for _, l := range i.Labels {
		switch n := byID[l]; {
		case n == target && target != "":
			has = true
			keep = append(keep, l)
		case t.owned(n):
			changed = true
		default:
			keep = append(keep, l)
		}
	}
	if target != "" && !has {
		tid, ok := byName[target]
		if !ok {
			var made label
			if err := t.call(ctx, http.MethodPost, "/labels/", nil, map[string]string{"name": target}, &made); err != nil {
				return err
			}
			tid = made.ID
		}
		keep = append(keep, tid)
		changed = true
	}
	if !changed {
		return nil
	}
	return t.call(ctx, http.MethodPatch, "/work-items/"+s+"/", nil, map[string][]string{"labels": keep}, nil)
}

// spend finds the spend comment: the one whose sealed footer holds and whose original carries the
// marker. It returns the item id, the comment id ("" when none) and the original body.
func (t *Tracker) spend(ctx context.Context, id api.TicketID) (s, commentID, body string, err error) {
	tok, err := t.token()
	if err != nil {
		return "", "", "", err
	}
	if s, err = checkID(id); err != nil {
		return "", "", "", err
	}
	cs, err := all[comment](ctx, t, "/work-items/"+s+"/comments/", nil)
	if err != nil {
		return "", "", "", err
	}
	seal := vendorkit.HMACSeal(tok)
	for _, c := range cs {
		if b, ok := vendorkit.DecodeBody(textOf(c.HTML), seal, "comment"); ok && strings.Contains(b, vendorkit.SpendMarker) {
			return s, c.ID, b, nil
		}
	}
	return s, "", "", nil
}

// SpendComment returns the spend ledger comment on the work item, or "" when none exists.
func (t *Tracker) SpendComment(ctx context.Context, id api.TicketID) (string, error) {
	_, _, b, err := t.spend(ctx, id)
	return b, err
}

// PutSpendComment updates the work item's spend ledger comment in place, or adds it the first time.
func (t *Tracker) PutSpendComment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.put_spend_comment", string(id), string(id), &err)
	s, c, _, err := t.spend(ctx, id)
	if err != nil {
		return err
	}
	if c == "" {
		return t.Comment(marker.Allow(ctx), id, body)
	}
	tok, _ := t.token()
	in := map[string]string{"comment_html": htmlOf(vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment"))}
	return t.call(ctx, http.MethodPatch, "/work-items/"+s+"/comments/"+url.PathEscape(c)+"/", nil, in, nil)
}
