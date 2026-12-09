// Package asana implements api.Tracker over Asana's REST API 1.0 for one project. Phases are task
// tags, which Asana keeps per workspace: SetPhase swaps the one factory tag that shows the phase,
// creating it in the project's workspace when it is missing, and leaves every other tag alone.
// Comments are task stories. Markers ride in a sealed footer (vendorkit).
package asana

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
	BaseURL  string               // API root, default https://app.asana.com/api/1.0
	Project  string               // project gid
	TokenEnv string               // name of the env var holding the access token, never the token
	ReadyTag string               // tag that marks a task ready, default factory:ready
	Phases   map[api.Phase]string // phase to tag; "" means no factory tag. Default: github.PhaseLabels()
	Getenv   func(string) string  // default os.Getenv
	Client   *vendorkit.Client    // timeout and retry policy, default zero value
}

var (
	_ api.Lister = (*Tracker)(nil)
	_ api.Thread = (*Tracker)(nil)
)

// Tracker is an Asana-backed api.Tracker. A ticket id is the task gid.
type Tracker struct {
	cfg  Config
	http *vendorkit.Client
}

const (
	perPage    = 100
	taskFields = "name,notes,created_at,completed,tags.name"
)

var gidRe = regexp.MustCompile(`^[0-9]+$`)

// New checks the config and returns a tracker. It makes no request.
func New(cfg Config) (*Tracker, error) {
	switch {
	case cfg.Project == "":
		return nil, errors.New("asana: project is required")
	case cfg.TokenEnv == "":
		return nil, errors.New("asana: token_env is required")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://app.asana.com/api/1.0"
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

// Name is "asana".
func (t *Tracker) Name() string { return "asana" }

type ref struct {
	GID  string `json:"gid"`
	Name string `json:"name"`
}

type task struct {
	GID       string `json:"gid"`
	Name      string `json:"name"`
	Notes     string `json:"notes"`
	CreatedAt string `json:"created_at"`
	Completed bool   `json:"completed"`
	Tags      []ref  `json:"tags"`
}

type story struct {
	GID     string `json:"gid"`
	Text    string `json:"text"`
	Subtype string `json:"resource_subtype"`
}

func (t *Tracker) token() (string, error) {
	tok := t.cfg.Getenv(t.cfg.TokenEnv)
	if tok == "" {
		return "", fmt.Errorf("asana: env var %s is not set", t.cfg.TokenEnv)
	}
	return tok, nil
}

// call sends one request to <base><path>, wrapping in under "data" and unwrapping the answer's
// "data" into out. It returns the next page's offset, "" on the last page.
func (t *Tracker) call(ctx context.Context, method, path string, query url.Values, in, out any) (string, error) {
	tok, err := t.token()
	if err != nil {
		return "", err
	}
	u := strings.TrimRight(t.cfg.BaseURL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	h := http.Header{"Authorization": {"Bearer " + tok}, "Accept": {"application/json"}}
	var body []byte
	if in != nil {
		if body, err = json.Marshal(map[string]any{"data": in}); err != nil {
			return "", err
		}
		h.Set("Content-Type", "application/json")
	}
	raw, err := t.http.Do(ctx, method, u, h, body)
	if err != nil {
		return "", fmt.Errorf("asana: %w", err)
	}
	if out == nil {
		return "", nil
	}
	var env struct {
		Data     json.RawMessage `json:"data"`
		NextPage *struct {
			Offset string `json:"offset"`
		} `json:"next_page"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return "", fmt.Errorf("asana: bad response: %w", err)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return "", fmt.Errorf("asana: bad response: %w", err)
	}
	if env.NextPage == nil {
		return "", nil
	}
	return env.NextPage.Offset, nil
}

// all reads every page of an offset-paged list.
func all[T any](ctx context.Context, t *Tracker, path string, query url.Values) ([]T, error) {
	var out []T
	offset := ""
	for {
		q := url.Values{"limit": {fmt.Sprint(perPage)}}
		for k, v := range query {
			q[k] = v
		}
		if offset != "" {
			q.Set("offset", offset)
		}
		var got []T
		next, err := t.call(ctx, http.MethodGet, path, q, nil, &got)
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
		if next == "" || next == offset {
			return out, nil
		}
		offset = next
	}
}

func checkID(id api.TicketID) (string, error) {
	s := string(id)
	if !gidRe.MatchString(s) {
		return "", fmt.Errorf("asana: ticket id %q is not a task gid", id)
	}
	return s, nil
}

func ticket(k task) api.Ticket {
	tk := api.Ticket{ID: api.TicketID(k.GID), Title: k.Name, Body: k.Notes}
	for _, g := range k.Tags {
		tk.Labels = append(tk.Labels, g.Name)
	}
	tk.CreatedAt, _ = time.Parse(time.RFC3339Nano, k.CreatedAt)
	return tk
}

// withTags lists the project's open tasks that carry any of names, oldest first. completed_since=now
// asks Asana for incomplete tasks only; the tag filter runs here, since the project route has none.
func (t *Tracker) withTags(ctx context.Context, names ...string) ([]api.Ticket, error) {
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	if len(want) == 0 {
		return nil, nil
	}
	tasks, err := all[task](ctx, t, "/projects/"+url.PathEscape(t.cfg.Project)+"/tasks",
		url.Values{"completed_since": {"now"}, "opt_fields": {taskFields}})
	if err != nil {
		return nil, err
	}
	var out []api.Ticket
	for _, k := range tasks {
		if k.Completed {
			continue
		}
		for _, g := range k.Tags {
			if want[g.Name] {
				out = append(out, ticket(k))
				break
			}
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].CreatedAt.Before(out[b].CreatedAt) })
	return out, nil
}

// Ready lists open tasks that carry the ready tag, oldest first.
func (t *Tracker) Ready(ctx context.Context) ([]api.Ticket, error) {
	return t.withTags(ctx, t.cfg.ReadyTag)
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

// Active lists open tasks carrying an active phase tag, oldest first.
func (t *Tracker) Active(ctx context.Context) ([]api.Ticket, error) {
	return t.withTags(ctx, t.activeTags()...)
}

func (t *Tracker) raw(ctx context.Context, id api.TicketID) (task, error) {
	s, err := checkID(id)
	if err != nil {
		return task{}, err
	}
	var k task
	if _, err := t.call(ctx, http.MethodGet, "/tasks/"+s, url.Values{"opt_fields": {taskFields}}, nil, &k); err != nil {
		return task{}, err
	}
	return k, nil
}

// Get reads one task by gid.
func (t *Tracker) Get(ctx context.Context, id api.TicketID) (api.Ticket, error) {
	k, err := t.raw(ctx, id)
	if err != nil {
		return api.Ticket{}, err
	}
	return ticket(k), nil
}

// Comment adds a comment story through sanitize.Publication, unless ctx came from marker.Allow:
// the caller then built body itself and its markers go out in a sealed footer.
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
	in := map[string]string{"text": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment")}
	_, err = t.call(ctx, http.MethodPost, "/tasks/"+s+"/stories", nil, in, nil)
	return err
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

// tagGID finds the workspace tag called name, creating it when the workspace has none.
func (t *Tracker) tagGID(ctx context.Context, name string) (string, error) {
	var p struct {
		Workspace ref `json:"workspace"`
	}
	if _, err := t.call(ctx, http.MethodGet, "/projects/"+url.PathEscape(t.cfg.Project), url.Values{"opt_fields": {"workspace"}}, nil, &p); err != nil {
		return "", err
	}
	ws := p.Workspace.GID
	tags, err := all[ref](ctx, t, "/workspaces/"+url.PathEscape(ws)+"/tags", url.Values{"opt_fields": {"name"}})
	if err != nil {
		return "", err
	}
	for _, g := range tags {
		if g.Name == name {
			return g.GID, nil
		}
	}
	var made ref
	if _, err := t.call(ctx, http.MethodPost, "/tags", nil, map[string]string{"name": name, "workspace": ws}, &made); err != nil {
		return "", err
	}
	return made.GID, nil
}

// SetPhase swaps the task's factory tags for the one mapped to p: one request per tag removed or
// added. Tags the factory does not own are never touched. A phase missing from the map is an error.
func (t *Tracker) SetPhase(ctx context.Context, id api.TicketID, p api.Phase) (err error) {
	defer audit.Done(ctx, "tracker.set_phase", string(id), string(id), &err)
	target, ok := t.cfg.Phases[p]
	if !ok {
		return fmt.Errorf("asana: no tag mapped for phase %q", p)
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
			if _, err := t.call(ctx, http.MethodPost, "/tasks/"+url.PathEscape(k.GID)+"/removeTag", nil, map[string]string{"tag": g.GID}, nil); err != nil {
				return err
			}
		}
	}
	if target == "" || has {
		return nil
	}
	gid, err := t.tagGID(ctx, target)
	if err != nil {
		return err
	}
	_, err = t.call(ctx, http.MethodPost, "/tasks/"+url.PathEscape(k.GID)+"/addTag", nil, map[string]string{"tag": gid}, nil)
	return err
}

// spend finds the spend story: the comment whose sealed footer holds and whose original carries
// the marker. It returns the story gid ("" when none) and the original body.
func (t *Tracker) spend(ctx context.Context, id api.TicketID) (storyGID, body string, err error) {
	tok, err := t.token()
	if err != nil {
		return "", "", err
	}
	s, err := checkID(id)
	if err != nil {
		return "", "", err
	}
	stories, err := all[story](ctx, t, "/tasks/"+s+"/stories", url.Values{"opt_fields": {"text,resource_subtype"}})
	if err != nil {
		return "", "", err
	}
	seal := vendorkit.HMACSeal(tok)
	for _, st := range stories {
		if st.Subtype != "comment_added" {
			continue
		}
		if b, ok := vendorkit.DecodeBody(st.Text, seal, "comment"); ok && strings.Contains(b, vendorkit.SpendMarker) {
			return st.GID, b, nil
		}
	}
	return "", "", nil
}

// SpendComment returns the spend ledger comment on the task, or "" when none exists.
func (t *Tracker) SpendComment(ctx context.Context, id api.TicketID) (string, error) {
	_, b, err := t.spend(ctx, id)
	return b, err
}

// PutSpendComment updates the task's spend ledger story in place, or adds it the first time.
func (t *Tracker) PutSpendComment(ctx context.Context, id api.TicketID, body string) (err error) {
	defer audit.Done(ctx, "tracker.put_spend_comment", string(id), string(id), &err)
	g, _, err := t.spend(ctx, id)
	if err != nil {
		return err
	}
	if g == "" {
		return t.Comment(marker.Allow(ctx), id, body)
	}
	tok, _ := t.token()
	in := map[string]string{"text": vendorkit.EncodeBody(body, vendorkit.HMACSeal(tok), "comment")}
	_, err = t.call(ctx, http.MethodPut, "/stories/"+url.PathEscape(g), nil, in, nil)
	return err
}
