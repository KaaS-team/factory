// Package azure implements api.Tracker over Azure DevOps Boards (REST 7.1) for one project. A
// ticket is a work item; phases are tags, as phases are labels on GitHub and GitLab, because work
// item states differ per process template while tags work on every one. Markers ride in a sealed
// footer (vendorkit), since Boards stores comments as HTML and may drop them.
package azure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"regexp"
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

// Config says which project to read, how to authenticate and which tag shows each phase.
type Config struct {
	OrgURL       string               // organization URL, such as https://dev.azure.com/acme
	Project      string               // project name
	TokenEnv     string               // name of the env var holding the personal access token, never the token
	ReadyTag     string               // tag that marks a work item ready, default factory:ready
	ClosedStates []string             // states never listed, default Closed, Done, Removed
	Phases       map[api.Phase]string // phase to tag; "" means no factory tag. Default: DefaultPhases
	Getenv       func(string) string  // default os.Getenv
	Client       *vendorkit.Client    // timeout and retry policy, default zero value
}

// DefaultPhases is the GitHub tracker's label for each phase, so a board reads the same everywhere.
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

// Tracker is an Azure DevOps-backed api.Tracker. A ticket id is the work item id.
type Tracker struct {
	cfg  Config
	http *vendorkit.Client
}

const (
	apiVersion     = "7.1"
	commentVersion = "7.1-preview.4" // the work item comments API is preview-only in 7.1
	batch          = 200             // most ids one work items read takes
	fields         = "System.Id,System.Title,System.Description,System.Tags,System.CreatedDate,System.State"
)

// New checks the config and returns a tracker. It makes no request.
func New(cfg Config) (*Tracker, error) {
	switch {
	case cfg.OrgURL == "":
		return nil, errors.New("azure: org url is required")
	case cfg.Project == "":
		return nil, errors.New("azure: project is required")
	case cfg.TokenEnv == "":
		return nil, errors.New("azure: token_env is required")
	}
	if cfg.ReadyTag == "" {
		cfg.ReadyTag = github.LabelReady
	}
	if cfg.ClosedStates == nil {
		cfg.ClosedStates = []string{"Closed", "Done", "Removed"}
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

// Name is "azure".
func (t *Tracker) Name() string { return "azure" }

type workItem struct {
	ID     int `json:"id"`
	Rev    int `json:"rev"`
	Fields struct {
		Title       string `json:"System.Title"`
		Description string `json:"System.Description"`
		Tags        string `json:"System.Tags"`
		CreatedDate string `json:"System.CreatedDate"`
		State       string `json:"System.State"`
	} `json:"fields"`
}

type comment struct {
	ID   int    `json:"id"`
	Text string `json:"text"`
}

func (t *Tracker) token() (string, error) {
	tok := t.cfg.Getenv(t.cfg.TokenEnv)
	if tok == "" {
		return "", fmt.Errorf("azure: env var %s is not set", t.cfg.TokenEnv)
	}
	return tok, nil
}

// call sends one request to <org>/<project>/_apis/wit<path> and decodes the answer into out.
func (t *Tracker) call(ctx context.Context, method, path string, query url.Values, contentType string, in, out any) error {
	tok, err := t.token()
	if err != nil {
		return err
	}
	if query.Get("api-version") == "" {
		query.Set("api-version", apiVersion)
	}
	u := strings.TrimRight(t.cfg.OrgURL, "/") + "/" + url.PathEscape(t.cfg.Project) + "/_apis/wit" + path + "?" + query.Encode()
	h := http.Header{
		"Authorization": {"Basic " + base64.StdEncoding.EncodeToString([]byte(":"+tok))},
		"Accept":        {"application/json"},
	}
	var body []byte
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return err
		}
		h.Set("Content-Type", contentType)
	}
	raw, err := t.http.Do(ctx, method, u, h, body)
	if err != nil {
		return fmt.Errorf("azure: %w", err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("azure: bad response: %w", err)
	}
	return nil
}

func itemID(id api.TicketID) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(string(id), "AB#"))
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("azure: ticket id %q is not a work item id", id)
	}
	return n, nil
}

// tags splits System.Tags, which Boards stores as "a; b; c".
func tags(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

var (
	breakRe = regexp.MustCompile(`(?i)<br\s*/?>|</(?:p|div|li|h[1-6])>`)
	tagRe   = regexp.MustCompile(`<[^>]*>`)
)

// plain turns System.Description, which is HTML, into text for the brief.
func plain(s string) string {
	s = breakRe.ReplaceAllString(s, "\n")
	return strings.TrimSpace(html.UnescapeString(tagRe.ReplaceAllString(s, "")))
}

func ticket(w workItem) api.Ticket {
	tk := api.Ticket{ID: api.TicketID(strconv.Itoa(w.ID)), Title: w.Fields.Title, Body: plain(w.Fields.Description), Labels: tags(w.Fields.Tags)}
	tk.CreatedAt, _ = time.Parse(time.RFC3339, w.Fields.CreatedDate)
	return tk
}

// wiqlString quotes s for WIQL, where a quote inside a string is doubled.
func wiqlString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// tagged is the WIQL for open work items in the project carrying any of names, oldest first.
func (t *Tracker) tagged(names []string) string {
	var or []string
	for _, n := range names {
		or = append(or, "[System.Tags] CONTAINS "+wiqlString(n))
	}
	var closed []string
	for _, s := range t.cfg.ClosedStates {
		closed = append(closed, wiqlString(s))
	}
	q := "SELECT [System.Id] FROM WorkItems WHERE [System.TeamProject] = @project AND (" + strings.Join(or, " OR ") + ")"
	if len(closed) > 0 {
		q += " AND [System.State] NOT IN (" + strings.Join(closed, ", ") + ")"
	}
	return q + " ORDER BY [System.CreatedDate] ASC"
}

// query runs a WIQL query and reads the work items it names, in its order.
func (t *Tracker) query(ctx context.Context, wiql string, want []string) ([]api.Ticket, error) {
	var res struct {
		WorkItems []struct {
			ID int `json:"id"`
		} `json:"workItems"`
	}
	if err := t.call(ctx, http.MethodPost, "/wiql", url.Values{}, "application/json", map[string]string{"query": wiql}, &res); err != nil {
		return nil, err
	}
	var out []api.Ticket
	for start := 0; start < len(res.WorkItems); start += batch {
		end := min(start+batch, len(res.WorkItems))
		ids := make([]string, 0, end-start)
		for _, w := range res.WorkItems[start:end] {
			ids = append(ids, strconv.Itoa(w.ID))
		}
		var got struct {
			Value []workItem `json:"value"`
		}
		q := url.Values{"ids": {strings.Join(ids, ",")}, "fields": {fields}}
		if err := t.call(ctx, http.MethodGet, "/workitems", q, "", nil, &got); err != nil {
			return nil, err
		}
		for _, w := range got.Value {
			// CONTAINS on tags can match a longer tag; keep only an exact tag.
			if hasAny(tags(w.Fields.Tags), want) {
				out = append(out, ticket(w))
			}
		}
	}
	return out, nil
}

func hasAny(have, want []string) bool {
	for _, h := range have {
		for _, w := range want {
			if strings.EqualFold(h, w) {
				return true
			}
		}
	}
	return false
}

// Ready lists open work items carrying the ready tag, oldest first.
func (t *Tracker) Ready(ctx context.Context) ([]api.Ticket, error) {
	want := []string{t.cfg.ReadyTag}
	return t.query(ctx, t.tagged(want), want)
}

// activeTags are the tags mapped to a phase from claimed to merge-queue, less any tag that also
// shows a finished or parked phase, sorted.
func (t *Tracker) activeTags() []string {
	active := map[string]bool{}
	for _, p := range []api.Phase{api.PhaseClaimed, api.PhaseRunning, api.PhaseStalled, api.PhaseRetryQueue, api.PhaseQueued} {
		if n := t.cfg.Phases[p]; n != "" {
			active[n] = true
		}
	}
	for _, p := range []api.Phase{api.PhaseReady, api.PhaseDone, api.PhaseMerged, api.PhaseNeedsHuman, api.PhaseCanceled} {
		delete(active, t.cfg.Phases[p])
	}
	delete(active, t.cfg.ReadyTag)
	out := make([]string, 0, len(active))
	for n := range active {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Active lists open work items carrying an active phase tag, in one WIQL query. With no active
// tag mapped it returns nothing and makes no request.
func (t *Tracker) Active(ctx context.Context) ([]api.Ticket, error) {
	want := t.activeTags()
	if len(want) == 0 {
		return nil, nil
	}
	return t.query(ctx, t.tagged(want), want)
}

func (t *Tracker) raw(ctx context.Context, id api.TicketID) (int, workItem, error) {
	n, err := itemID(id)
	if err != nil {
		return 0, workItem{}, err
	}
	var w workItem
	if err := t.call(ctx, http.MethodGet, "/workitems/"+strconv.Itoa(n), url.Values{"fields": {fields}}, "", nil, &w); err != nil {
		return 0, workItem{}, err
	}
	return n, w, nil
}

// Get reads one work item by id.
func (t *Tracker) Get(ctx context.Context, id api.TicketID) (api.Ticket, error) {
	_, w, err := t.raw(ctx, id)
	if err != nil {
		return api.Ticket{}, err
	}
	return ticket(w), nil
}

func (t *Tracker) post(ctx context.Context, n int, body string) error {
	q := url.Values{"format": {"markdown"}, "api-version": {commentVersion}}
	return t.call(ctx, http.MethodPost, fmt.Sprintf("/workItems/%d/comments", n), q, "application/json", map[string]string{"text": body}, nil)
}

// Comment adds a markdown comment through sanitize.Publication, unless ctx came from marker.Allow:
// the caller then built body itself and its markers go out in a sealed footer.
func (t *Tracker) Comment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.comment", string(id), string(id), &err)
	tok, err := t.token()
	if err != nil {
		return err
	}
	n, err := itemID(id)
	if err != nil {
		return err
	}
	if !marker.Allowed(ctx) {
		body = sanitize.Publication(body, sanitize.DefaultOptions())
	}
	return t.post(ctx, n, vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment"))
}

func (t *Tracker) owned(tag string) bool {
	if strings.EqualFold(tag, t.cfg.ReadyTag) {
		return true
	}
	for _, l := range t.cfg.Phases {
		if l != "" && strings.EqualFold(l, tag) {
			return true
		}
	}
	return false
}

// SetPhase swaps the work item's factory tags for the one mapped to p, in one JSON Patch guarded
// by the revision it read. Tags the factory does not own are kept. A phase missing from the map is
// an error.
func (t *Tracker) SetPhase(ctx context.Context, id api.TicketID, p api.Phase) (err error) {
	defer audit.Done(ctx, "tracker.set_phase", string(id), string(id), &err)
	target, ok := t.cfg.Phases[p]
	if !ok {
		return fmt.Errorf("azure: no tag mapped for phase %q", p)
	}
	n, w, err := t.raw(ctx, id)
	if err != nil {
		return err
	}
	var keep []string
	changed, has := false, false
	for _, tg := range tags(w.Fields.Tags) {
		switch {
		case target != "" && strings.EqualFold(tg, target):
			has = true
			keep = append(keep, tg)
		case t.owned(tg):
			changed = true
		default:
			keep = append(keep, tg)
		}
	}
	if target != "" && !has {
		keep = append(keep, target)
		changed = true
	}
	if !changed {
		return nil
	}
	patch := []map[string]any{
		{"op": "test", "path": "/rev", "value": w.Rev},
		{"op": "add", "path": "/fields/System.Tags", "value": strings.Join(keep, "; ")},
	}
	return t.call(ctx, http.MethodPatch, "/workitems/"+strconv.Itoa(n), url.Values{}, "application/json-patch+json", patch, nil)
}

// spend finds the spend comment: the one whose sealed footer holds and whose original carries the
// marker. It returns the work item id, the comment id (0 when none) and the original body.
func (t *Tracker) spend(ctx context.Context, id api.TicketID) (n, commentID int, body string, err error) {
	tok, err := t.token()
	if err != nil {
		return 0, 0, "", err
	}
	if n, err = itemID(id); err != nil {
		return 0, 0, "", err
	}
	seal := vendorkit.HMACSeal(tok)
	next := ""
	for {
		q := url.Values{"api-version": {commentVersion}, "order": {"asc"}}
		if next != "" {
			q.Set("continuationToken", next)
		}
		var page struct {
			Comments          []comment `json:"comments"`
			ContinuationToken string    `json:"continuationToken"`
		}
		if err := t.call(ctx, http.MethodGet, fmt.Sprintf("/workItems/%d/comments", n), q, "", nil, &page); err != nil {
			return 0, 0, "", err
		}
		for _, c := range page.Comments {
			if b, ok := vendorkit.DecodeBody(c.Text, seal, "comment"); ok && strings.Contains(b, vendorkit.SpendMarker) {
				return n, c.ID, b, nil
			}
		}
		if page.ContinuationToken == "" {
			return n, 0, "", nil
		}
		next = page.ContinuationToken
	}
}

// SpendComment returns the spend ledger comment on the work item, or "" when none exists.
func (t *Tracker) SpendComment(ctx context.Context, id api.TicketID) (string, error) {
	_, _, b, err := t.spend(ctx, id)
	return b, err
}

// PutSpendComment updates the work item's spend ledger comment in place, or adds it the first time.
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
	q := url.Values{"format": {"markdown"}, "api-version": {commentVersion}}
	in := map[string]string{"text": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment")}
	return t.call(ctx, http.MethodPatch, fmt.Sprintf("/workItems/%d/comments/%d", n, c), q, "application/json", in, nil)
}
