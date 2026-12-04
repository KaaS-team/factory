package clickup_test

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
	"github.com/KaaS-team/factory/internal/tracker/clickup"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

var _ api.Tracker = (*clickup.Tracker)(nil)

const token = "pk_test"

type logged struct{ Method, Path, Query, Token, Body string }

// fakeClickUp is a stateful ClickUp API v2 for one list, 901. Routes answer from the tasks it
// holds, in the shapes of the recorded fixtures in testdata.
type fakeClickUp struct {
	mu        sync.Mutex
	srv       *httptest.Server
	tasks     []*fTask
	log       []logged
	commentID int
}

type fTask struct {
	ID, Name, Desc string
	Closed         bool
	Tags           []string
	Comments       []map[string]any // oldest first; served newest first
}

var (
	listRoute    = regexp.MustCompile(`^/list/901/task$`)
	taskRoute    = regexp.MustCompile(`^/task/([0-9a-z]+)(?:/(comment|tag)(?:/(.+))?)?$`)
	commentRoute = regexp.MustCompile(`^/comment/(\d+)$`)
)

func newFake(t *testing.T, tasks ...*fTask) *fakeClickUp {
	t.Helper()
	f := &fakeClickUp{tasks: tasks, commentID: 90120000}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeClickUp) view(k *fTask) map[string]any {
	tags := []any{}
	for _, g := range k.Tags {
		tags = append(tags, map[string]any{"name": g, "tag_fg": "#fff", "tag_bg": "#000"})
	}
	n := 0
	_, _ = fmt.Sscanf(k.ID, "t%d", &n)
	status := map[string]any{"status": "to do", "type": "open"}
	if k.Closed {
		status = map[string]any{"status": "complete", "type": "closed"}
	}
	return map[string]any{"id": k.ID, "name": k.Name, "description": k.Desc, "text_content": k.Desc, "status": status,
		"date_created": fmt.Sprint(time.Date(2026, 11, 1+n, 9, 0, 0, 0, time.UTC).UnixMilli()), "tags": tags}
}

func (f *fakeClickUp) task(id string) *fTask {
	for _, k := range f.tasks {
		if k.ID == id {
			return k
		}
	}
	return nil
}

func (f *fakeClickUp) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	f.log = append(f.log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Authorization"), string(raw)})
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("Authorization") != token {
		reply(401, map[string]any{"err": "Token invalid", "ECODE": "OAUTH_025"})
		return
	}
	q := r.URL.Query()
	if listRoute.MatchString(r.URL.Path) && r.Method == "GET" {
		out := []any{}
		if q.Get("page") == "0" {
			for _, k := range f.tasks {
				if (!k.Closed || q.Get("include_closed") == "true") && slices.Contains(k.Tags, q.Get("tags[]")) {
					out = append(out, f.view(k))
				}
			}
		}
		reply(200, map[string]any{"tasks": out, "last_page": true})
		return
	}
	if m := commentRoute.FindStringSubmatch(r.URL.Path); m != nil && r.Method == "PUT" {
		for _, k := range f.tasks {
			for _, c := range k.Comments {
				if c["id"] == m[1] {
					c["comment_text"] = in["comment_text"]
					reply(200, map[string]any{})
					return
				}
			}
		}
		reply(404, map[string]any{"err": "Comment not found", "ECODE": "COMM_001"})
		return
	}
	m := taskRoute.FindStringSubmatch(r.URL.Path)
	if m == nil {
		reply(404, map[string]any{"err": "Route not found", "ECODE": "APP_001"})
		return
	}
	k := f.task(m[1])
	if k == nil {
		reply(404, map[string]any{"err": "Task not found, deleted", "ECODE": "ITEM_013"})
		return
	}
	switch {
	case m[2] == "" && r.Method == "GET":
		reply(200, f.view(k))
	case m[2] == "tag" && r.Method == "POST":
		if !slices.Contains(k.Tags, m[3]) {
			k.Tags = append(k.Tags, m[3])
		}
		reply(200, map[string]any{})
	case m[2] == "tag" && r.Method == "DELETE":
		k.Tags = slices.DeleteFunc(k.Tags, func(x string) bool { return x == m[3] })
		reply(200, map[string]any{})
	case m[2] == "comment" && r.Method == "GET":
		out := []any{}
		if q.Get("start") == "" {
			for i := len(k.Comments) - 1; i >= 0; i-- {
				out = append(out, k.Comments[i])
			}
		}
		reply(200, map[string]any{"comments": out})
	case m[2] == "comment" && r.Method == "POST":
		f.commentID++
		k.Comments = append(k.Comments, map[string]any{"id": fmt.Sprint(f.commentID), "comment_text": in["comment_text"],
			"date": fmt.Sprint(1793611200000 + f.commentID), "user": map[string]any{"username": "factory-bot"}})
		reply(200, map[string]any{"id": f.commentID, "hist_id": "h1", "date": 1793611200000 + f.commentID})
	default:
		reply(405, map[string]any{"err": "Method not allowed"})
	}
}

func (f *fakeClickUp) tracker(t *testing.T) *clickup.Tracker {
	t.Helper()
	tr, err := clickup.New(clickup.Config{
		BaseURL: f.srv.URL, List: "901", TokenEnv: "CLICKUP_TEST_TOKEN",
		Getenv: func(k string) string {
			if k == "CLICKUP_TEST_TOKEN" {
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
		f := newFake(t,
			&fTask{ID: "t1", Name: "Ready one", Tags: []string{"factory:ready", "bug"}},
			&fTask{ID: "t2", Name: "Backlog", Tags: []string{"bug"}})
		return trackertest.Fixture{
			Tracker: f.tracker(t), Ready: "t1", Other: "t2", Missing: "t99",
			Comments: func(id api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				if k := f.task(string(id)); k != nil {
					for _, c := range k.Comments {
						out = append(out, c["comment_text"].(string))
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

func trackerAt(t *testing.T, u string) *clickup.Tracker {
	t.Helper()
	return (&fakeClickUp{srv: &httptest.Server{URL: u}}).tracker(t)
}

// The recorded list answer maps to tickets, and the request names the list, tag and order.
func TestReadyFromFixture(t *testing.T) {
	srv, log := replay(t, "tasks_ready.json", 200)
	got, err := trackerAt(t, srv.URL).Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []api.Ticket{
		{ID: "86b0x42", Title: "Checkout fails on an empty cart", Body: "Steps:\n1. Empty the cart\n2. Press checkout",
			Labels: []string{"bug", "factory:ready"}, CreatedAt: time.Date(2026, 11, 2, 9, 20, 0, 0, time.UTC)},
		{ID: "86b0x43", Title: "Add a dark theme", Labels: []string{"factory:ready"}, CreatedAt: time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Ready() =\n %+v\nwant\n %+v", got, want)
	}
	if len(*log) != 1 {
		t.Fatalf("%d requests for one last_page answer, want 1", len(*log))
	}
	r := (*log)[0]
	if r.Method != "GET" || r.Path != "/list/901/task" || r.Token != token {
		t.Fatalf("request = %+v", r)
	}
	q, _ := url.ParseQuery(r.Query)
	if q.Get("tags[]") != "factory:ready" || q.Get("include_closed") != "false" || q.Get("archived") != "false" || q.Get("page") != "0" {
		t.Fatalf("query = %s", r.Query)
	}
}

func TestGetFromFixture(t *testing.T) {
	srv, log := replay(t, "task.json", 200)
	got, err := trackerAt(t, srv.URL).Get(context.Background(), "86b0x42")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "86b0x42" || !reflect.DeepEqual(got.Labels, []string{"bug", "factory:ready", "p1"}) || !strings.HasPrefix(got.Body, "Steps:") {
		t.Fatalf("Get = %+v", got)
	}
	if p := (*log)[0].Path; p != "/task/86b0x42" {
		t.Fatalf("path = %s", p)
	}
}

// A 404 is an error naming the path, never the token; a bad id is refused before any request.
func TestErrors(t *testing.T) {
	srv, log := replay(t, "not_found.json", 404)
	tr := trackerAt(t, srv.URL)
	if _, err := tr.Get(context.Background(), "abc"); err == nil || !strings.Contains(err.Error(), "404") || strings.Contains(err.Error(), token) {
		t.Fatalf("err = %v", err)
	}
	for _, id := range []api.TicketID{"ENG-1", "../list/9", ""} {
		if _, err := tr.Get(context.Background(), id); err == nil || !strings.Contains(err.Error(), "not a task id") {
			t.Fatalf("Get(%q) err = %v", id, err)
		}
	}
	if len(*log) != 1 {
		t.Fatalf("%d requests, want 1", len(*log))
	}
	tr2, _ := clickup.New(clickup.Config{List: "1", TokenEnv: "CLICKUP_UNSET", Getenv: func(string) string { return "" }})
	if _, err := tr2.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "CLICKUP_UNSET") {
		t.Fatalf("unset token err = %v", err)
	}
	for _, c := range []clickup.Config{{TokenEnv: "X"}, {List: "1"}} {
		if _, err := clickup.New(c); err == nil {
			t.Fatalf("New(%+v) accepted", c)
		}
	}
}

// SetPhase drops only factory tags and adds the target; a repeat move sends nothing but the read.
func TestSetPhaseTouchesOnlyFactoryTags(t *testing.T) {
	f := newFake(t, &fTask{ID: "t5", Name: "x", Tags: []string{"bug", "factory:ready", "factory:needs-human"}})
	if err := f.tracker(t).SetPhase(context.Background(), "t5", api.PhaseClaimed); err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, l := range f.log {
		if l.Method != "GET" {
			writes = append(writes, l.Method+" "+l.Path)
		}
	}
	want := []string{"DELETE /task/t5/tag/factory:ready", "DELETE /task/t5/tag/factory:needs-human", "POST /task/t5/tag/factory:building"}
	if !reflect.DeepEqual(writes, want) {
		t.Fatalf("writes = %q, want %q", writes, want)
	}
	if !reflect.DeepEqual(f.tasks[0].Tags, []string{"bug", "factory:building"}) {
		t.Fatalf("tags = %v", f.tasks[0].Tags)
	}
	if err := f.tracker(t).SetPhase(context.Background(), "t5", api.PhaseMerged); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.tasks[0].Tags, []string{"bug"}) {
		t.Fatalf("merged: tags = %v", f.tasks[0].Tags)
	}
	if err := f.tracker(t).SetPhase(context.Background(), "t5", api.Phase("bogus")); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unknown phase err = %v", err)
	}
}

// A marker comment goes out with its original sealed in the footer, which decodes back.
func TestMarkerCommentIsSealed(t *testing.T) {
	f := newFake(t, &fTask{ID: "t1", Name: "x"})
	body := "plan ready\n<!-- factory:plan -->"
	if err := f.tracker(t).Comment(marker.Allow(context.Background()), "t1", body); err != nil {
		t.Fatal(err)
	}
	stored := f.tasks[0].Comments[0]["comment_text"].(string)
	if got, ok := vendorkit.DecodeBody(stored, vendorkit.HMACSeal(token), "comment"); !ok || got != body {
		t.Fatalf("stored %q decodes to %q, %v", stored, got, ok)
	}
}

// Active asks once per active tag; with the default map that is factory:building only.
func TestActive(t *testing.T) {
	f := newFake(t,
		&fTask{ID: "t1", Name: "a", Tags: []string{"factory:building"}},
		&fTask{ID: "t2", Name: "b", Tags: []string{"factory:in-review"}},
		&fTask{ID: "t3", Name: "c", Closed: true, Tags: []string{"factory:building"}})
	got, err := f.tracker(t).Active(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "t1" {
		t.Fatalf("Active() = %+v, %v", got, err)
	}
}

// The spend read pages back through older comments with start and start_id, and stops on a page
// that brings nothing new rather than looping.
func TestSpendPagesComments(t *testing.T) {
	f := newFake(t, &fTask{ID: "t1", Name: "x"})
	for i := range 25 {
		f.tasks[0].Comments = append(f.tasks[0].Comments, map[string]any{"id": fmt.Sprint(i + 1), "comment_text": "chatter", "date": fmt.Sprint(1000 + i)})
	}
	b, err := f.tracker(t).SpendComment(context.Background(), "t1")
	if err != nil || b != "" {
		t.Fatalf("SpendComment = %q, %v", b, err)
	}
	var pages []string
	for _, l := range f.log {
		pages = append(pages, l.Query)
	}
	if len(pages) != 2 || pages[0] != "" || pages[1] != "start=1000&start_id=1" {
		t.Fatalf("comment pages = %q", pages)
	}
}
