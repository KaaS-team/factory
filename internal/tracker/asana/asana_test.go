package asana_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/marker"
	"github.com/KaaS-team/factory/internal/tracker/asana"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

var _ api.Tracker = (*asana.Tracker)(nil)

const token = "2/1200/asana-test"

type logged struct{ Method, Path, Query, Token, Body string }

// fakeAsana is a stateful Asana API 1.0 for one project, 1207 in workspace 1100. Routes answer
// from the tasks and tags it holds, in the shapes of the recorded fixtures in testdata; lists page
// one entry at a time so every read walks next_page.
type fakeAsana struct {
	mu    sync.Mutex
	srv   *httptest.Server
	tasks []*fTask
	tags  []map[string]any
	log   []logged
	seq   int
}

type fTask struct {
	GID       string
	Name      string
	Completed bool
	Tags      []string
	Stories   []map[string]any
}

var (
	listRoute  = regexp.MustCompile(`^/(projects/1207/tasks|workspaces/1100/tags)$`)
	taskRoute  = regexp.MustCompile(`^/tasks/(\d+)(?:/(stories|addTag|removeTag))?$`)
	storyRoute = regexp.MustCompile(`^/stories/(\d+)$`)
)

func newFake(t *testing.T, tags []string, tasks ...*fTask) *fakeAsana {
	t.Helper()
	f := &fakeAsana{tasks: tasks, seq: 900}
	for _, n := range tags {
		f.tag(n)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAsana) tag(name string) map[string]any {
	f.seq++
	g := map[string]any{"gid": fmt.Sprint(f.seq), "resource_type": "tag", "name": name}
	f.tags = append(f.tags, g)
	return g
}

func (f *fakeAsana) tagBy(key, v string) map[string]any {
	for _, g := range f.tags {
		if g[key] == v {
			return g
		}
	}
	return nil
}

func (f *fakeAsana) view(k *fTask) map[string]any {
	tags := []any{}
	for _, n := range k.Tags {
		tags = append(tags, f.tagBy("name", n))
	}
	n := 0
	_, _ = fmt.Sscanf(k.GID, "%d", &n)
	return map[string]any{"gid": k.GID, "resource_type": "task", "name": k.Name, "notes": "", "completed": k.Completed,
		"created_at": fmt.Sprintf("2026-11-%02dT09:15:00.000Z", n%28+1), "tags": tags}
}

// paged serves one entry per page, with Asana's next_page envelope.
func paged(rs []any, offset string) map[string]any {
	n := 0
	if offset != "" {
		_, _ = fmt.Sscanf(offset, "off%d", &n)
	}
	out := map[string]any{"data": []any{}, "next_page": nil}
	if n < len(rs) {
		out["data"] = rs[n : n+1]
	}
	if n+1 < len(rs) {
		out["next_page"] = map[string]any{"offset": fmt.Sprintf("off%d", n+1), "path": "/x", "uri": "https://x"}
	}
	return out
}

func (f *fakeAsana) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var in struct{ Data map[string]string }
	_ = json.Unmarshal(raw, &in)
	f.log = append(f.log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), string(raw)})
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	notFound := map[string]any{"errors": []any{map[string]any{"message": "Not a recognized ID"}}}
	if r.Header.Get("Authorization") != "Bearer "+token {
		reply(401, map[string]any{"errors": []any{map[string]any{"message": "Not Authorized"}}})
		return
	}
	q := r.URL.Query()
	switch p := r.URL.Path; {
	case p == "/projects/1207" && r.Method == "GET":
		reply(200, map[string]any{"data": map[string]any{"gid": "1207", "workspace": map[string]any{"gid": "1100", "name": "Acme"}}})
		return
	case p == "/tags" && r.Method == "POST":
		if in.Data["workspace"] != "1100" {
			reply(400, map[string]any{"errors": []any{map[string]any{"message": "workspace: Missing input"}}})
			return
		}
		reply(201, map[string]any{"data": f.tag(in.Data["name"])})
		return
	case listRoute.MatchString(p):
		rs := []any{}
		if strings.HasPrefix(p, "/projects") {
			for _, k := range f.tasks {
				if !k.Completed || q.Get("completed_since") != "now" {
					rs = append(rs, f.view(k))
				}
			}
		} else {
			for _, g := range f.tags {
				rs = append(rs, g)
			}
		}
		reply(200, paged(rs, q.Get("offset")))
		return
	case storyRoute.MatchString(p) && r.Method == "PUT":
		sid := storyRoute.FindStringSubmatch(p)[1]
		for _, k := range f.tasks {
			for _, s := range k.Stories {
				if s["gid"] == sid {
					s["text"] = in.Data["text"]
					reply(200, map[string]any{"data": s})
					return
				}
			}
		}
		reply(404, notFound)
		return
	}
	m := taskRoute.FindStringSubmatch(r.URL.Path)
	if m == nil {
		reply(404, map[string]any{"errors": []any{map[string]any{"message": "No matching route for request"}}})
		return
	}
	var k *fTask
	for _, x := range f.tasks {
		if x.GID == m[1] {
			k = x
		}
	}
	if k == nil {
		reply(404, notFound)
		return
	}
	switch {
	case m[2] == "" && r.Method == "GET":
		reply(200, map[string]any{"data": f.view(k)})
	case m[2] == "addTag" && r.Method == "POST":
		g := f.tagBy("gid", in.Data["tag"])
		if g == nil {
			reply(404, notFound)
			return
		}
		k.Tags = append(k.Tags, g["name"].(string))
		reply(200, map[string]any{"data": map[string]any{}})
	case m[2] == "removeTag" && r.Method == "POST":
		g := f.tagBy("gid", in.Data["tag"])
		var keep []string
		for _, n := range k.Tags {
			if g == nil || n != g["name"] {
				keep = append(keep, n)
			}
		}
		k.Tags = keep
		reply(200, map[string]any{"data": map[string]any{}})
	case m[2] == "stories" && r.Method == "GET":
		rs := []any{}
		for _, s := range k.Stories {
			rs = append(rs, s)
		}
		reply(200, paged(rs, q.Get("offset")))
	case m[2] == "stories" && r.Method == "POST":
		f.seq++
		s := map[string]any{"gid": fmt.Sprint(f.seq), "resource_type": "story", "resource_subtype": "comment_added", "text": in.Data["text"]}
		k.Stories = append(k.Stories, s)
		reply(201, map[string]any{"data": s})
	default:
		reply(405, map[string]any{"errors": []any{map[string]any{"message": "Method not allowed"}}})
	}
}

func (f *fakeAsana) tracker(t *testing.T) *asana.Tracker {
	t.Helper()
	tr, err := asana.New(asana.Config{
		BaseURL: f.srv.URL, Project: "1207", TokenEnv: "ASANA_TEST_TOKEN",
		Getenv: func(k string) string {
			if k == "ASANA_TEST_TOKEN" {
				return token
			}
			return ""
		},
		Client: &vendorkit.Client{Sleep: func(context.Context, time.Duration) error { return nil }, MaxRetries: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestConformance(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Fixture {
		f := newFake(t, []string{"bug", "factory:ready"},
			&fTask{GID: "1", Name: "Ready one", Tags: []string{"factory:ready", "bug"}},
			&fTask{GID: "2", Name: "Backlog", Tags: []string{"bug"}})
		return trackertest.Fixture{
			Tracker: f.tracker(t), Ready: "1", Other: "2", Missing: "99",
			Comments: func(id api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				for _, k := range f.tasks {
					if k.GID == string(id) {
						for _, s := range k.Stories {
							out = append(out, s["text"].(string))
						}
					}
				}
				return out
			},
		}
	})
}

// replay serves one recorded fixture for every request and logs what was asked.
func replay(t *testing.T, file string, status int) (*httptest.Server, *[]logged) {
	t.Helper()
	body, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var log []logged
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		log = append(log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &log
}

func trackerAt(t *testing.T, u string) *asana.Tracker {
	t.Helper()
	return (&fakeAsana{srv: &httptest.Server{URL: u}}).tracker(t)
}

// The recorded list answer maps to tickets, untagged tasks are left out, and the request names the
// project, asks for incomplete tasks only and sends the bearer token.
func TestReadyFromFixture(t *testing.T) {
	srv, log := replay(t, "project_tasks.json", 200)
	got, err := trackerAt(t, srv.URL).Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []api.Ticket{
		{ID: "1208000000000042", Title: "Checkout fails on an empty cart", Body: "Steps:\n1. Empty the cart\n2. Press checkout",
			Labels: []string{"bug", "factory:ready"}, CreatedAt: time.Date(2026, 11, 2, 9, 15, 0, 0, time.UTC)},
		{ID: "1208000000000043", Title: "Add a dark theme", Labels: []string{"factory:ready"}, CreatedAt: time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Ready() =\n %+v\nwant\n %+v", got, want)
	}
	if len(*log) != 1 {
		t.Fatalf("%d requests for a null next_page, want 1", len(*log))
	}
	r := (*log)[0]
	if r.Method != "GET" || r.Path != "/projects/1207/tasks" || r.Token != "Bearer "+token {
		t.Fatalf("request = %+v", r)
	}
	if q, _ := url.ParseQuery(r.Query); q.Get("completed_since") != "now" || q.Get("limit") != "100" || !strings.Contains(q.Get("opt_fields"), "tags.name") {
		t.Fatalf("query = %s", r.Query)
	}
}

func TestGetFromFixture(t *testing.T) {
	srv, log := replay(t, "task.json", 200)
	got, err := trackerAt(t, srv.URL).Get(context.Background(), "1208000000000042")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "1208000000000042" || !reflect.DeepEqual(got.Labels, []string{"bug", "factory:ready", "p1"}) {
		t.Fatalf("Get = %+v", got)
	}
	if p := (*log)[0].Path; p != "/tasks/1208000000000042" {
		t.Fatalf("path = %s", p)
	}
}

// A 404 is an error naming the path, never the token; a bad id is refused before any request.
func TestErrors(t *testing.T) {
	srv, log := replay(t, "not_found.json", 404)
	tr := trackerAt(t, srv.URL)
	if _, err := tr.Get(context.Background(), "7"); err == nil || !strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
	for _, id := range []api.TicketID{"ENG-1", "../tags", ""} {
		if _, err := tr.Get(context.Background(), id); err == nil || !strings.Contains(err.Error(), "not a task gid") {
			t.Fatalf("Get(%q) err = %v", id, err)
		}
	}
	if len(*log) != 1 {
		t.Fatalf("%d requests, want 1", len(*log))
	}
	tr2, _ := asana.New(asana.Config{Project: "1", TokenEnv: "ASANA_UNSET", Getenv: func(string) string { return "" }})
	if _, err := tr2.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "ASANA_UNSET") {
		t.Fatalf("unset token err = %v", err)
	}
	for _, c := range []asana.Config{{TokenEnv: "X"}, {Project: "1"}} {
		if _, err := asana.New(c); err == nil {
			t.Fatalf("New(%+v) accepted", c)
		}
	}
}

// SetPhase removes only factory tags, creates the target tag in the project's workspace when it
// is missing, and adds it; a repeat move writes nothing.
func TestSetPhaseTouchesOnlyFactoryTags(t *testing.T) {
	f := newFake(t, []string{"bug", "factory:ready", "factory:needs-human"},
		&fTask{GID: "5", Name: "x", Tags: []string{"bug", "factory:ready", "factory:needs-human"}})
	if err := f.tracker(t).SetPhase(context.Background(), "5", api.PhaseClaimed); err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, l := range f.log {
		if l.Method != "GET" {
			writes = append(writes, l.Method+" "+l.Path+" "+l.Body)
		}
	}
	want := []string{
		`POST /tasks/5/removeTag {"data":{"tag":"902"}}`,
		`POST /tasks/5/removeTag {"data":{"tag":"903"}}`,
		`POST /tags {"data":{"name":"factory:building","workspace":"1100"}}`,
		`POST /tasks/5/addTag {"data":{"tag":"904"}}`,
	}
	if !reflect.DeepEqual(writes, want) {
		t.Fatalf("writes =\n %q\nwant\n %q", writes, want)
	}
	if !reflect.DeepEqual(f.tasks[0].Tags, []string{"bug", "factory:building"}) {
		t.Fatalf("tags = %v", f.tasks[0].Tags)
	}
	n := len(f.log)
	if err := f.tracker(t).SetPhase(context.Background(), "5", api.PhaseRunning); err != nil {
		t.Fatal(err)
	}
	if len(f.log) != n+1 {
		t.Fatalf("a no-op move sent %d requests, want the one read", len(f.log)-n)
	}
	if err := f.tracker(t).SetPhase(context.Background(), "5", api.PhaseMerged); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.tasks[0].Tags, []string{"bug"}) {
		t.Fatalf("merged: tags = %v", f.tasks[0].Tags)
	}
	if err := f.tracker(t).SetPhase(context.Background(), "5", api.Phase("bogus")); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unknown phase err = %v", err)
	}
}

// A marker comment goes out with its original sealed in the footer, which decodes back; the spend
// read skips system stories and pages through the rest.
func TestStories(t *testing.T) {
	f := newFake(t, nil, &fTask{GID: "1", Name: "x", Stories: []map[string]any{
		{"gid": "50", "resource_subtype": "assigned", "text": "dev assigned to you"},
	}})
	tr := f.tracker(t)
	body := "plan ready\n<!-- factory:plan -->"
	if err := tr.Comment(marker.Allow(context.Background()), "1", body); err != nil {
		t.Fatal(err)
	}
	stored := f.tasks[0].Stories[1]["text"].(string)
	if got, ok := vendorkit.DecodeBody(stored, vendorkit.HMACSeal(token), "comment"); !ok || got != body {
		t.Fatalf("stored %q decodes to %q, %v", stored, got, ok)
	}
	ledger := "<!-- factory:spend v1 -->\n1 run"
	if err := tr.PutSpendComment(context.Background(), "1", ledger); err != nil {
		t.Fatal(err)
	}
	if got, err := tr.SpendComment(context.Background(), "1"); err != nil || got != ledger {
		t.Fatalf("SpendComment = %q, %v", got, err)
	}
}

// Active keeps open tasks carrying an active tag only, across pages.
func TestActive(t *testing.T) {
	f := newFake(t, []string{"factory:building", "factory:in-review"},
		&fTask{GID: "1", Name: "a", Tags: []string{"factory:building"}},
		&fTask{GID: "2", Name: "b", Tags: []string{"factory:in-review"}},
		&fTask{GID: "3", Name: "c", Completed: true, Tags: []string{"factory:building"}},
		&fTask{GID: "4", Name: "d", Tags: []string{"factory:building"}})
	got, err := f.tracker(t).Active(context.Background())
	if err != nil || len(got) != 2 || got[0].ID != "1" || got[1].ID != "4" {
		t.Fatalf("Active() = %+v, %v", got, err)
	}
}
