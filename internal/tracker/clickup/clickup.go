// Package clickup implements api.Tracker over ClickUp's REST API v2 for one list. Phases are task
// tags: SetPhase swaps the one factory tag that shows the phase and leaves every other tag alone.
// Markers ride in a sealed footer (vendorkit), so a stranger cannot forge one.
package clickup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// Config says which list to read, how to authenticate and which tag shows each phase.
type Config struct {
	BaseURL  string               // API root, default https://api.clickup.com/api/v2
	List     string               // list id whose tasks are tickets
	TokenEnv string               // name of the env var holding the API token, never the token
	ReadyTag string               // tag that marks a task ready, default factory:ready
	Phases   map[api.Phase]string // phase to tag; "" means no factory tag. Default: github.PhaseLabels()
	Getenv   func(string) string  // default os.Getenv
	Client   *vendorkit.Client    // timeout and retry policy, default zero value
}

var (
	_ api.Lister = (*Tracker)(nil)
	_ api.Thread = (*Tracker)(nil)
)

// Tracker is a ClickUp-backed api.Tracker. A ticket id is the task id.
type Tracker struct {
	cfg  Config
	http *vendorkit.Client
}

// commentPage is how many comments ClickUp returns per page, newest first.
const commentPage = 25

var taskID = regexp.MustCompile(`^[0-9a-z]+$`)

// New checks the config and returns a tracker. It makes no request.
func New(cfg Config) (*Tracker, error) {
	switch {
	case cfg.List == "":
		return nil, errors.New("clickup: list is required")
	case cfg.TokenEnv == "":
		return nil, errors.New("clickup: token_env is required")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.clickup.com/api/v2"
	}
	if cfg.ReadyTag == "" {
		cfg.ReadyTag = github.LabelReady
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

// Name is "clickup".
func (t *Tracker) Name() string { return "clickup" }

type task struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	DateCreated string `json:"date_created"` // Unix milliseconds, as a string
	Tags        []struct {
		Name string `json:"name"`
	} `json:"tags"`
}

type comment struct {
	ID   string `json:"id"`
	Text string `json:"comment_text"`
	Date string `json:"date"`
}

func (t *Tracker) token() (string, error) {
	tok := t.cfg.Getenv(t.cfg.TokenEnv)
	if tok == "" {
		return "", fmt.Errorf("clickup: env var %s is not set", t.cfg.TokenEnv)
	}
	return tok, nil
}

// call sends one request to <base><path> and decodes the answer into out.
func (t *Tracker) call(ctx context.Context, method, path string, query url.Values, in, out any) error {
	tok, err := t.token()
	if err != nil {
		return err
	}
	u := strings.TrimRight(t.cfg.BaseURL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	h := http.Header{"Authorization": {tok}, "Accept": {"application/json"}}
	var body []byte
	if in != nil {
		if body, err = json.Marshal(in); err != nil {
			return err
		}
		h.Set("Content-Type", "application/json")
	}
	raw, err := t.http.Do(ctx, method, u, h, body)
	if err != nil {
		return fmt.Errorf("clickup: %w", err)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("clickup: bad response: %w", err)
	}
	return nil
}

func checkID(id api.TicketID) (string, error) {
	s := string(id)
	if !taskID.MatchString(s) {
		return "", fmt.Errorf("clickup: ticket id %q is not a task id", id)
	}
	return s, nil
}

func ticket(k task) api.Ticket {
	tk := api.Ticket{ID: api.TicketID(k.ID), Title: k.Name, Body: k.Description}
	for _, g := range k.Tags {
		tk.Labels = append(tk.Labels, g.Name)
	}
	if ms, err := strconv.ParseInt(k.DateCreated, 10, 64); err == nil {
		tk.CreatedAt = time.UnixMilli(ms).UTC()
	}
	return tk
}

// tagged lists open tasks in the list carrying tag, oldest first, page by page.
func (t *Tracker) tagged(ctx context.Context, tag string) ([]api.Ticket, error) {
	var out []api.Ticket
	for page := 0; ; page++ {
		q := url.Values{"archived": {"false"}, "include_closed": {"false"}, "subtasks": {"true"},
			"order_by": {"created"}, "reverse": {"true"}, "tags[]": {tag}, "page": {strconv.Itoa(page)}}
		var got struct {
			Tasks    []task `json:"tasks"`
			LastPage bool   `json:"last_page"`
		}
		if err := t.call(ctx, http.MethodGet, "/list/"+url.PathEscape(t.cfg.List)+"/task", q, nil, &got); err != nil {
			return nil, err
		}
		for _, k := range got.Tasks {
			out = append(out, ticket(k))
		}
		if got.LastPage || len(got.Tasks) == 0 {
			sort.SliceStable(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
			return out, nil
		}
	}
}

// Ready lists open tasks that carry the ready tag, oldest first.
func (t *Tracker) Ready(ctx context.Context) ([]api.Ticket, error) {
	return t.tagged(ctx, t.cfg.ReadyTag)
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

// Active lists open tasks carrying an active phase tag, oldest first. It asks once per tag and
// merges, which holds whether the tags[] filter ANDs or ORs.
func (t *Tracker) Active(ctx context.Context) ([]api.Ticket, error) {
	seen := map[api.TicketID]bool{}
	var out []api.Ticket
	for _, g := range t.activeTags() {
		got, err := t.tagged(ctx, g)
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

func (t *Tracker) raw(ctx context.Context, id api.TicketID) (task, error) {
	s, err := checkID(id)
	if err != nil {
		return task{}, err
	}
	var k task
	if err := t.call(ctx, http.MethodGet, "/task/"+s, nil, nil, &k); err != nil {
		return task{}, err
	}
	return k, nil
}

// Get reads one task by id.
func (t *Tracker) Get(ctx context.Context, id api.TicketID) (api.Ticket, error) {
	k, err := t.raw(ctx, id)
	if err != nil {
		return api.Ticket{}, err
	}
	return ticket(k), nil
}

// Comment adds a task comment through sanitize.Publication, unless ctx came from marker.Allow: the
// caller then built body itself and its markers go out in a sealed footer.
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
	in := map[string]any{"comment_text": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment"), "notify_all": false}
	return t.call(ctx, http.MethodPost, "/task/"+s+"/comment", nil, in, nil)
}

func (t *Tracker) owned(tag string) bool {
	if tag == "" {
		return false
	}
	if tag == t.cfg.ReadyTag {
		return true
	}
	for _, g := range t.cfg.Phases {
		if g == tag {
			return true
		}
	}
	return false
}

// SetPhase swaps the task's factory tags for the one mapped to p: one request per tag removed or
// added. Tags the factory does not own are never touched. A phase missing from the map is an error.
func (t *Tracker) SetPhase(ctx context.Context, id api.TicketID, p api.Phase) (err error) {
	defer audit.Done(ctx, "tracker.set_phase", string(id), string(id), &err)
	target, ok := t.cfg.Phases[p]
	if !ok {
		return fmt.Errorf("clickup: no tag mapped for phase %q", p)
	}
	k, err := t.raw(ctx, id)
	if err != nil {
		return err
	}
	has := false
	for _, g := range k.Tags {
		switch {
		case g.Name == target:
			has = true
		case t.owned(g.Name):
			if err := t.call(ctx, http.MethodDelete, "/task/"+k.ID+"/tag/"+url.PathEscape(g.Name), nil, nil, nil); err != nil {
				return err
			}
		}
	}
	if target == "" || has {
		return nil
	}
	return t.call(ctx, http.MethodPost, "/task/"+k.ID+"/tag/"+url.PathEscape(target), nil, nil, nil)
}

// spend finds the spend comment: the one whose sealed footer holds and whose original carries the
// marker. It returns the task id, the comment id ("" when none) and the original body.
func (t *Tracker) spend(ctx context.Context, id api.TicketID) (s, commentID, body string, err error) {
	tok, err := t.token()
	if err != nil {
		return "", "", "", err
	}
	if s, err = checkID(id); err != nil {
		return "", "", "", err
	}
	seal := vendorkit.HMACSeal(tok)
	q := url.Values{}
	seen := map[string]bool{}
	for {
		var got struct {
			Comments []comment `json:"comments"`
		}
		if err := t.call(ctx, http.MethodGet, "/task/"+s+"/comment", q, nil, &got); err != nil {
			return "", "", "", err
		}
		fresh := false
		for _, c := range got.Comments {
			fresh = fresh || !seen[c.ID]
			seen[c.ID] = true
			if b, ok := vendorkit.DecodeBody(c.Text, seal, "comment"); ok && strings.Contains(b, vendorkit.SpendMarker) {
				return s, c.ID, b, nil
			}
		}
		if len(got.Comments) < commentPage || !fresh {
			return s, "", "", nil
		}
		last := got.Comments[len(got.Comments)-1]
		q = url.Values{"start": {last.Date}, "start_id": {last.ID}}
	}
}

// SpendComment returns the spend ledger comment on the task, or "" when none exists.
func (t *Tracker) SpendComment(ctx context.Context, id api.TicketID) (string, error) {
	_, _, b, err := t.spend(ctx, id)
	return b, err
}

// PutSpendComment updates the task's spend ledger comment in place, or adds it the first time.
func (t *Tracker) PutSpendComment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.put_spend_comment", string(id), string(id), &err)
	_, c, _, err := t.spend(ctx, id)
	if err != nil {
		return err
	}
	if c == "" {
		return t.Comment(marker.Allow(ctx), id, body)
	}
	tok, _ := t.token()
	in := map[string]any{"comment_text": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment"), "resolved": false}
	return t.call(ctx, http.MethodPut, "/comment/"+url.PathEscape(c), nil, in, nil)
}
