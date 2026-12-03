package gitlab_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/marker"
	"github.com/KaaS-team/factory/internal/tracker/gitlab"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

var _ api.Tracker = (*gitlab.Tracker)(nil)

const token = "glpat-test"

type logged struct{ Method, Path, Query, Token, Body string }

// fakeGitLab is a stateful GitLab REST v4 for one project, acme/shop. Routes answer from the issues
// it holds, in the shapes of the recorded fixtures in testdata.
type fakeGitLab struct {
	mu     sync.Mutex
	srv    *httptest.Server
	issues []*fIssue
	log    []logged
	noteID int
}

type fIssue struct {
	IID         int
	Title, Desc string
	State       string
	Labels      []string
	Notes       []map[string]any
}

var route = regexp.MustCompile(`^/api/v4/projects/acme%2Fshop/issues(?:/(\d+))?(?:/notes(?:/(\d+))?)?$`)

func newFake(t *testing.T, issues ...*fIssue) *fakeGitLab {
	t.Helper()
	f := &fakeGitLab{issues: issues, noteID: 500}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitLab) view(i *fIssue) map[string]any {
	var desc any
	if i.Desc != "" {
		desc = i.Desc
	}
	return map[string]any{"id": 80000 + i.IID, "iid": i.IID, "project_id": 3, "title": i.Title, "description": desc,
		"state": i.State, "labels": slices.Clone(i.Labels), "created_at": fmt.Sprintf("2026-11-%02dT09:15:00.000Z", i.IID%28+1)}
}

func (f *fakeGitLab) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	var in map[string]string
	_ = json.Unmarshal(raw, &in)
	f.log = append(f.log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("PRIVATE-TOKEN"), string(raw)})
	reply := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("PRIVATE-TOKEN") != token {
		reply(401, map[string]any{"message": "401 Unauthorized"})
		return
	}
	m := route.FindStringSubmatch(r.URL.EscapedPath())
	if m == nil {
		reply(404, map[string]any{"message": "404 Project Not Found"})
		return
	}
	q := r.URL.Query()
	if m[1] == "" {
		out := []any{}
		page, _ := strconv.Atoi(q.Get("page"))
		if page > 1 {
			reply(200, out)
			return
		}
		for _, i := range f.issues {
			if (q.Get("state") == "" || q.Get("state") == i.State) && slices.Contains(i.Labels, q.Get("labels")) {
				out = append(out, f.view(i))
			}
		}
		reply(200, out)
		return
	}
	var i *fIssue
	for _, x := range f.issues {
		if strconv.Itoa(x.IID) == m[1] {
			i = x
		}
	}
	if i == nil {
		reply(404, map[string]any{"message": "404 Not found"})
		return
	}
	notes := strings.Contains(r.URL.Path, "/notes")
	switch {
	case !notes && r.Method == "GET":
		reply(200, f.view(i))
	case !notes && r.Method == "PUT":
		for _, l := range strings.Split(in["remove_labels"], ",") {
			i.Labels = slices.DeleteFunc(i.Labels, func(x string) bool { return x == l })
		}
		if a := in["add_labels"]; a != "" && !slices.Contains(i.Labels, a) {
			i.Labels = append(i.Labels, a)
		}
		reply(200, f.view(i))
	case notes && r.Method == "GET":
		if p, _ := strconv.Atoi(q.Get("page")); p > 1 {
			reply(200, []any{})
			return
		}
		reply(200, i.Notes)
	case notes && r.Method == "POST":
		f.noteID++
		n := map[string]any{"id": f.noteID, "body": in["body"], "author": map[string]any{"username": "factory-bot"}, "system": false}
		i.Notes = append(i.Notes, n)
		reply(201, n)
	case notes && r.Method == "PUT":
		for _, n := range i.Notes {
			if fmt.Sprint(n["id"]) == m[2] {
				n["body"] = in["body"]
				reply(200, n)
				return
			}
		}
		reply(404, map[string]any{"message": "404 Note Not Found"})
	default:
		reply(405, map[string]any{"message": "405 Method Not Allowed"})
	}
}

func (f *fakeGitLab) tracker(t *testing.T, mut func(*gitlab.Config)) *gitlab.Tracker {
	t.Helper()
	cfg := gitlab.Config{
		BaseURL: f.srv.URL, Project: "acme/shop", TokenEnv: "GITLAB_TEST_TOKEN",
		Getenv: func(k string) string {
			if k == "GITLAB_TEST_TOKEN" {
				return token
			}
			return ""
		},
		Client: &vendorkit.Client{Sleep: func(context.Context, time.Duration) error { return nil }, MaxRetries: 1},
	}
	if mut != nil {
		mut(&cfg)
	}
	tr, err := gitlab.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestConformance(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Fixture {
		f := newFake(t,
			&fIssue{IID: 1, Title: "Ready one", State: "opened", Labels: []string{"factory:ready", "bug"}},
			&fIssue{IID: 2, Title: "Backlog", State: "opened", Labels: []string{"bug"}})
		return trackertest.Fixture{
			Tracker: f.tracker(t, nil), Ready: "1", Other: "2", Missing: "99",
			Comments: func(id api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				for _, i := range f.issues {
					if strconv.Itoa(i.IID) == string(id) {
						for _, n := range i.Notes {
							out = append(out, n["body"].(string))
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
		log = append(log, logged{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("PRIVATE-TOKEN"), ""})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &log
}

func trackerAt(t *testing.T, url string) *gitlab.Tracker {
	t.Helper()
	f := &fakeGitLab{srv: &httptest.Server{URL: url}}
	return f.tracker(t, nil)
}

// The recorded list answer maps to tickets, and the request names the project, label and order.
func TestReadyFromFixture(t *testing.T) {
	srv, log := replay(t, "issues_ready.json", 200)
	got, err := trackerAt(t, srv.URL).Ready(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []api.Ticket{
		{ID: "42", Title: "Checkout fails on an empty cart", Body: "Steps:\n1. Empty the cart\n2. Press checkout",
			Labels: []string{"bug", "factory:ready"}, CreatedAt: time.Date(2026, 11, 2, 9, 15, 0, 0, time.UTC)},
		{ID: "43", Title: "Add a dark theme", Labels: []string{"factory:ready"}, CreatedAt: time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Ready() =\n %+v\nwant\n %+v", got, want)
	}
	r := (*log)[0]
	if r.Method != "GET" || r.Path != "/api/v4/projects/acme%2Fshop/issues" || r.Token != token {
		t.Fatalf("request = %+v", r)
	}
	if r.Query != "labels=factory%3Aready&order_by=created_at&page=1&per_page=100&sort=asc&state=opened" {
		t.Fatalf("query = %s", r.Query)
	}
}

func TestGetFromFixture(t *testing.T) {
	srv, log := replay(t, "issue_42.json", 200)
	got, err := trackerAt(t, srv.URL).Get(context.Background(), "42")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "42" || !reflect.DeepEqual(got.Labels, []string{"bug", "factory:ready", "priority::1"}) {
		t.Fatalf("Get = %+v", got)
	}
	if p := (*log)[0].Path; p != "/api/v4/projects/acme%2Fshop/issues/42" {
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
	for _, id := range []api.TicketID{"ENG-1", "0", ""} {
		if _, err := tr.Get(context.Background(), id); err == nil || !strings.Contains(err.Error(), "not an issue iid") {
			t.Fatalf("Get(%q) err = %v", id, err)
		}
	}
	if len(*log) != 1 {
		t.Fatalf("%d requests, want 1", len(*log))
	}
	tr2, _ := gitlab.New(gitlab.Config{Project: "a/b", TokenEnv: "GITLAB_UNSET", Getenv: func(string) string { return "" }})
	if _, err := tr2.Ready(context.Background()); err == nil || !strings.Contains(err.Error(), "GITLAB_UNSET") {
		t.Fatalf("unset token err = %v", err)
	}
	for _, c := range []gitlab.Config{{TokenEnv: "X"}, {Project: "a/b"}} {
		if _, err := gitlab.New(c); err == nil {
			t.Fatalf("New(%+v) accepted", c)
		}
	}
}

// SetPhase is one PUT that adds the target and drops only factory labels.
func TestSetPhaseOneUpdate(t *testing.T) {
	f := newFake(t, &fIssue{IID: 5, Title: "x", State: "opened", Labels: []string{"bug", "factory:ready", "factory:needs-human"}})
	if err := f.tracker(t, nil).SetPhase(context.Background(), "5", api.PhaseClaimed); err != nil {
		t.Fatal(err)
	}
	last := f.log[len(f.log)-1]
	var body map[string]string
	_ = json.Unmarshal([]byte(last.Body), &body)
	if last.Method != "PUT" || body["add_labels"] != "factory:building" || body["remove_labels"] != "factory:ready,factory:needs-human" {
		t.Fatalf("update = %s %s", last.Method, last.Body)
	}
	if !reflect.DeepEqual(f.issues[0].Labels, []string{"bug", "factory:building"}) {
		t.Fatalf("labels = %v", f.issues[0].Labels)
	}
	n := len(f.log)
	if err := f.tracker(t, nil).SetPhase(context.Background(), "5", api.PhaseMerged); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.issues[0].Labels, []string{"bug"}) || len(f.log) != n+2 {
		t.Fatalf("merged: labels = %v, %d requests", f.issues[0].Labels, len(f.log)-n)
	}
	if err := f.tracker(t, nil).SetPhase(context.Background(), "5", api.Phase("bogus")); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("unknown phase err = %v", err)
	}
}

// A marker comment goes out with its original sealed in the footer, which decodes back.
func TestMarkerCommentIsSealed(t *testing.T) {
	f := newFake(t, &fIssue{IID: 1, Title: "x", State: "opened"})
	body := "plan ready\n<!-- factory:plan -->"
	if err := f.tracker(t, nil).Comment(marker.Allow(context.Background()), "1", body); err != nil {
		t.Fatal(err)
	}
	stored := f.issues[0].Notes[0]["body"].(string)
	if got, ok := vendorkit.DecodeBody(stored, vendorkit.HMACSeal(token), "comment"); !ok || got != body {
		t.Fatalf("stored %q decodes to %q, %v", stored, got, ok)
	}
}

// Active asks once per active label; with the default map that is factory:building only.
func TestActive(t *testing.T) {
	f := newFake(t,
		&fIssue{IID: 1, Title: "a", State: "opened", Labels: []string{"factory:building"}},
		&fIssue{IID: 2, Title: "b", State: "opened", Labels: []string{"factory:in-review"}},
		&fIssue{IID: 3, Title: "c", State: "closed", Labels: []string{"factory:building"}})
	got, err := f.tracker(t, nil).Active(context.Background())
	if err != nil || len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("Active() = %+v, %v", got, err)
	}
}
