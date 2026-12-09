package plane_test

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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/marker"
	"github.com/KaaS-team/factory/internal/tracker/plane"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

var _ api.Tracker = (*plane.Tracker)(nil)

const (
	token  = "plane_api_test"
	prefix = "/api/v1/workspaces/acme/projects/a1b2c3d4-0000-4000-8000-0000000000aa"
)

func id(n int) string { return fmt.Sprintf("6f1b2c3d-0000-4a5b-8c9d-%012d", n) }

type logged struct{ Method, Path, Query, Token, Body string }

// fakePlane is a stateful Plane API v1 for one project. Routes answer from the work items and
// labels it holds, in the shapes of the recorded fixtures in testdata, one item per page so every
// list read walks the cursor.
type fakePlane struct {
	mu     sync.Mutex
	srv    *httptest.Server
	items  []*fItem
	labels []map[string]any
	log    []logged
	seq    int
}

type fItem struct {
	N        int
	Name     string
	Group    string // state group, default unstarted
	Labels   []string
	Comments []map[string]any
}

var route = regexp.MustCompile(`^` + prefix + `/(labels|work-items)/(?:([0-9a-f-]{36})/(?:comments/(?:([0-9a-f-]{36})/)?)?)?$`)

func newFake(t *testing.T, labels []string, items ...*fItem) *fakePlane {
	t.Helper()
	f := &fakePlane{items: items, seq: 900}
	for _, n := range labels {
		f.label(n)
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePlane) label(name string) map[string]any {
	f.seq++
	l := map[string]any{"id": fmt.Sprintf("11111111-0000-4000-8000-%012d", f.seq), "name": name, "color": "#000"}
	f.labels = append(f.labels, l)
	return l
}

func (f *fakePlane) labelID(name string) string {
	for _, l := range f.labels {
		if l["name"] == name {
			return l["id"].(string)
		}
	}
	return ""
}

func (f *fakePlane) labelName(id string) string {
	for _, l := range f.labels {
		if l["id"] == id {
			return l["name"].(string)
		}
	}
	return ""
}

func (f *fakePlane) view(i *fItem) map[string]any {
	g := i.Group
	if g == "" {
		g = "unstarted"
	}
	ids := []string{}
	for _, n := range i.Labels {
		ids = append(ids, f.labelID(n))
	}
	return map[string]any{"id": id(i.N), "name": i.Name, "description_html": "<p>" + i.Name + "</p>", "sequence_id": i.N,
		"state": map[string]any{"id": "c0a80001-0000-4000-8000-000000000001", "group": g}, "labels": ids,
		"created_at": fmt.Sprintf("2026-11-%02dT09:15:00.000000Z", i.N%28+1)}
}

// paged serves one result per page, with the cursor Plane uses.
func paged(rs []any, cursor string) map[string]any {
	n := 0
	if cursor != "" {
		_, _ = fmt.Sscanf(cursor, "1:%d:0", &n)
	}
	out := []any{}
	if n < len(rs) {
		out = rs[n : n+1]
	}
	return map[string]any{"results": out, "next_cursor": fmt.Sprintf("1:%d:0", n+1), "next_page_results": n+1 < len(rs)}
}

func (f *fakePlane) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	f.log = append(f.log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("X-API-Key"), string(raw)})
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("X-API-Key") != token {
		reply(401, map[string]any{"detail": "Given API token is not valid"})
		return
	}
	m := route.FindStringSubmatch(r.URL.Path)
	if m == nil {
		reply(404, map[string]any{"error": "Page not found."})
		return
	}
	cursor := r.URL.Query().Get("cursor")
	if m[1] == "labels" {
		switch r.Method {
		case "GET":
			rs := []any{}
			for _, l := range f.labels {
				rs = append(rs, l)
			}
			reply(200, paged(rs, cursor))
		case "POST":
			reply(201, f.label(in["name"].(string)))
		}
		return
	}
	if m[2] == "" {
		rs := []any{}
		for _, i := range f.items {
			rs = append(rs, f.view(i))
		}
		reply(200, paged(rs, cursor))
		return
	}
	var i *fItem
	for _, x := range f.items {
		if id(x.N) == m[2] {
			i = x
		}
	}
	if i == nil {
		reply(404, map[string]any{"error": "The requested resource does not exist."})
		return
	}
	comments := strings.Contains(r.URL.Path, "/comments/")
	switch {
	case !comments && r.Method == "GET":
		reply(200, f.view(i))
	case !comments && r.Method == "PATCH":
		i.Labels = nil
		for _, l := range in["labels"].([]any) {
			i.Labels = append(i.Labels, f.labelName(l.(string)))
		}
		reply(200, f.view(i))
	case comments && r.Method == "GET":
		rs := []any{}
		for _, c := range i.Comments {
			rs = append(rs, c)
		}
		reply(200, paged(rs, cursor))
	case comments && r.Method == "POST":
		f.seq++
		c := map[string]any{"id": fmt.Sprintf("22222222-0000-4000-8000-%012d", f.seq), "comment_html": in["comment_html"], "access": "INTERNAL"}
		i.Comments = append(i.Comments, c)
		reply(201, c)
	case comments && r.Method == "PATCH":
		for _, c := range i.Comments {
			if c["id"] == m[3] {
				c["comment_html"] = in["comment_html"]
				reply(200, c)
				return
			}
		}
		reply(404, map[string]any{"error": "The requested resource does not exist."})
	default:
		reply(405, map[string]any{"detail": "Method not allowed."})
	}
}

func (f *fakePlane) tracker(t *testing.T) *plane.Tracker {
	t.Helper()
	tr, err := plane.New(plane.Config{
		BaseURL: f.srv.URL, Workspace: "acme", Project: "a1b2c3d4-0000-4000-8000-0000000000aa", TokenEnv: "PLANE_TEST_KEY",
		Getenv: func(k string) string {
			if k == "PLANE_TEST_KEY" {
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
		f := newFake(t, []string{"bug", "factory:ready", "factory:building"},
			&fItem{N: 1, Name: "Ready one", Labels: []string{"factory:ready", "bug"}},
			&fItem{N: 2, Name: "Backlog", Labels: []string{"bug"}})
		return trackertest.Fixture{
			Tracker: f.tracker(t), Ready: api.TicketID(id(1)), Other: api.TicketID(id(2)), Missing: api.TicketID(id(99)),
			Comments: func(tid api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				for _, i := range f.items {
					if id(i.N) == string(tid) {
						for _, c := range i.Comments {
							out = append(out, c["comment_html"].(string))
						}
					}
				}
				return out
			},
		}
	})
}

// replay serves the recorded fixture named for each route and logs what was asked.
func replay(t *testing.T, status int, files map[string]string) (*httptest.Server, *[]logged) {
	t.Helper()
	bodies := map[string][]byte{}
	for suffix, file := range files {
		b, err := os.ReadFile("testdata/" + file)
		if err != nil {
			t.Fatal(err)
		}
		bodies[suffix] = b
	}
	var log []logged
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		log = append(log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("X-API-Key"), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		for suffix, b := range bodies {
			if strings.HasSuffix(r.URL.Path, suffix) {
				w.WriteHeader(status)
				_, _ = w.Write(b)
				return
			}
		}
		w.WriteHeader(500)
	}))
	t.Cleanup(srv.Close)
	return srv, &log
}

func trackerAt(t *testing.T, u string) *plane.Tracker {
	t.Helper()
	return (&fakePlane{srv: &httptest.Server{URL: u}}).tracker(t)
}

// The recorded answers map to tickets: label ids become names, HTML becomes text, a completed item
// is left out, and the requests name the workspace, project and key.
func TestReadyFromFixture(t *testing.T) {
	srv, log := replay(t, 200, map[string]string{"/labels/": "labels.json", "/work-items/": "work_items.json"})
	got, err := trackerAt(t, srv.URL).Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []api.Ticket{
		{ID: api.TicketID(id(42)), Title: "Checkout fails on an empty cart", Body: "Steps:\n1. Empty the cart & reload\n2. Press checkout",
			Labels: []string{"bug", "factory:ready"}, CreatedAt: time.Date(2026, 11, 2, 9, 15, 0, 123456000, time.UTC)},
		{ID: api.TicketID(id(43)), Title: "Add a dark theme", Labels: []string{"factory:ready"}, CreatedAt: time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Ready() =\n %+v\nwant\n %+v", got, want)
	}
	if len(*log) != 2 {
		t.Fatalf("%d requests, want labels then work items", len(*log))
	}
	for i, path := range []string{prefix + "/labels/", prefix + "/work-items/"} {
		if r := (*log)[i]; r.Method != "GET" || r.Path != path || r.Token != token {
			t.Fatalf("request %d = %+v", i, r)
		}
	}
	if q, _ := url.ParseQuery((*log)[1].Query); q.Get("expand") != "state" || q.Get("per_page") != "100" {
		t.Fatalf("query = %s", (*log)[1].Query)
	}
}

// A 404 is an error naming the path, never the key; a bad id is refused before any request.
func TestErrors(t *testing.T) {
	srv, log := replay(t, 404, map[string]string{"/": "not_found.json"})
	tr := trackerAt(t, srv.URL)
	if _, err := tr.Get(context.Background(), api.TicketID(id(7))); err == nil || !strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
	for _, bad := range []api.TicketID{"ENG-1", "42", "../labels", ""} {
		if _, err := tr.Get(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "not a work item id") {
			t.Fatalf("Get(%q) err = %v", bad, err)
		}
	}
	if len(*log) != 1 {
		t.Fatalf("%d requests, want 1", len(*log))
	}
	tr2, _ := plane.New(plane.Config{Workspace: "w", Project: "p", TokenEnv: "PLANE_UNSET", Getenv: func(string) string { return "" }})
	if _, err := tr2.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "PLANE_UNSET") {
		t.Fatalf("unset key err = %v", err)
	}
	for _, c := range []plane.Config{{Project: "p", TokenEnv: "X"}, {Workspace: "w", TokenEnv: "X"}, {Workspace: "w", Project: "p"}} {
		if _, err := plane.New(c); err == nil {
			t.Fatalf("New(%+v) accepted", c)
		}
	}
}

// SetPhase is one PATCH that keeps foreign labels, drops factory ones and adds the target, creating
// it in the project first when the project lacks it.
func TestSetPhaseOneUpdate(t *testing.T) {
	f := newFake(t, []string{"bug", "factory:ready", "factory:needs-human"},
		&fItem{N: 5, Name: "x", Labels: []string{"bug", "factory:ready", "factory:needs-human"}})
	if err := f.tracker(t).SetPhase(context.Background(), api.TicketID(id(5)), api.PhaseClaimed); err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, l := range f.log {
		if l.Method != "GET" {
			writes = append(writes, l.Method+" "+strings.TrimPrefix(l.Path, prefix))
		}
	}
	if want := []string{"POST /labels/", "PATCH /work-items/" + id(5) + "/"}; !reflect.DeepEqual(writes, want) {
		t.Fatalf("writes = %q, want %q", writes, want)
	}
	if !reflect.DeepEqual(f.items[0].Labels, []string{"bug", "factory:building"}) {
		t.Fatalf("labels = %v", f.items[0].Labels)
	}
	n := len(f.log)
	if err := f.tracker(t).SetPhase(context.Background(), api.TicketID(id(5)), api.PhaseRunning); err != nil {
		t.Fatal(err)
	}
	for _, l := range f.log[n:] {
		if l.Method != "GET" {
			t.Fatalf("a no-op move wrote: %+v", l)
		}
	}
	if err := f.tracker(t).SetPhase(context.Background(), api.TicketID(id(5)), api.PhaseMerged); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.items[0].Labels, []string{"bug"}) {
		t.Fatalf("merged: labels = %v", f.items[0].Labels)
	}
	if err := f.tracker(t).SetPhase(context.Background(), api.TicketID(id(5)), api.Phase("bogus")); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unknown phase err = %v", err)
	}
}

// A comment goes out as escaped HTML, and a marker comment's sealed footer survives the HTML round
// trip and decodes back.
func TestCommentHTML(t *testing.T) {
	f := newFake(t, nil, &fItem{N: 1, Name: "x"})
	tr := f.tracker(t)
	if err := tr.Comment(context.Background(), api.TicketID(id(1)), "a <b>bold</b> & claim"); err != nil {
		t.Fatal(err)
	}
	if got := f.items[0].Comments[0]["comment_html"]; got != "<p>a &lt;b&gt;bold&lt;/b&gt; &amp; claim</p>" {
		t.Fatalf("stored html = %q", got)
	}
	body := "<!-- factory:spend v1 -->\nruns: 1 & more"
	if err := tr.PutSpendComment(context.Background(), api.TicketID(id(1)), body); err != nil {
		t.Fatal(err)
	}
	if got, err := tr.SpendComment(context.Background(), api.TicketID(id(1))); err != nil || got != body {
		t.Fatalf("SpendComment = %q, %v", got, err)
	}
	if err := tr.Comment(marker.Allow(context.Background()), api.TicketID(id(1)), "plan\n<!-- factory:plan -->"); err != nil {
		t.Fatal(err)
	}
	if n := len(f.items[0].Comments); n != 3 {
		t.Fatalf("%d comments, want 3", n)
	}
}

// Active reads every page and keeps open items carrying an active label only.
func TestActive(t *testing.T) {
	f := newFake(t, []string{"factory:building", "factory:in-review"},
		&fItem{N: 1, Name: "a", Labels: []string{"factory:building"}},
		&fItem{N: 2, Name: "b", Labels: []string{"factory:in-review"}},
		&fItem{N: 3, Name: "c", Group: "completed", Labels: []string{"factory:building"}},
		&fItem{N: 4, Name: "d", Group: "cancelled", Labels: []string{"factory:building"}},
		&fItem{N: 5, Name: "e", Labels: []string{"factory:building"}})
	got, err := f.tracker(t).Active(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []api.TicketID
	for _, tk := range got {
		ids = append(ids, tk.ID)
	}
	if want := []api.TicketID{api.TicketID(id(1)), api.TicketID(id(5))}; !slices.Equal(ids, want) {
		t.Fatalf("Active() = %v, want %v", ids, want)
	}
}
