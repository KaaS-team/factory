package github_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	gh "github.com/KaaS-team/factory/internal/tracker/github"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
)

// stateIssue is one issue the stateful fake holds; the golden fake above only replays.
type stateIssue struct {
	Number   int
	Labels   []string
	Comments []map[string]any
}

var issueRoute = regexp.MustCompile(`^/repos/o/r/issues(?:/(\d+))?(?:/(comments|labels)(?:/(.+))?)?$`)

// statefulGitHub answers the issue, comment, label and user calls the tracker makes, keeping state.
func statefulGitHub(t *testing.T, issues ...*stateIssue) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	nextComment := 100
	view := func(i *stateIssue) map[string]any {
		ls := []any{}
		for _, l := range i.Labels {
			ls = append(ls, map[string]any{"name": l})
		}
		return map[string]any{"number": i.Number, "title": "Title", "body": "Body", "state": "open", "labels": ls, "created_at": "2026-01-02T03:04:05Z"}
	}
	find := func(n string) *stateIssue {
		for _, i := range issues {
			if strconv.Itoa(i.Number) == n {
				return i
			}
		}
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var in any
		_ = json.NewDecoder(r.Body).Decode(&in)
		reply := func(code int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(v)
		}
		if r.URL.Path == "/user" {
			reply(200, map[string]any{"login": "factory-bot"})
			return
		}
		if m := regexp.MustCompile(`^/repos/o/r/issues/comments/(\d+)$`).FindStringSubmatch(r.URL.Path); m != nil && r.Method == "PATCH" {
			for _, i := range issues {
				for _, c := range i.Comments {
					if fmt.Sprint(c["id"]) == m[1] {
						c["body"] = in.(map[string]any)["body"]
						reply(200, c)
						return
					}
				}
			}
			reply(404, map[string]any{"message": "Not Found"})
			return
		}
		m := issueRoute.FindStringSubmatch(r.URL.Path)
		if m == nil {
			reply(418, map[string]any{"message": "unrouted " + r.Method + " " + r.URL.Path})
			return
		}
		if m[1] == "" {
			out := []any{}
			for _, i := range issues {
				want := r.URL.Query().Get("labels")
				if want == "" || slices.Contains(i.Labels, want) {
					out = append(out, view(i))
				}
			}
			reply(200, out)
			return
		}
		i := find(m[1])
		if i == nil {
			reply(404, map[string]any{"message": "Not Found"})
			return
		}
		switch {
		case m[2] == "" && r.Method == "GET":
			reply(200, view(i))
		case m[2] == "comments" && r.Method == "GET":
			reply(200, i.Comments)
		case m[2] == "comments" && r.Method == "POST":
			nextComment++
			c := map[string]any{"id": nextComment, "body": in.(map[string]any)["body"], "user": map[string]any{"login": "factory-bot"}}
			i.Comments = append(i.Comments, c)
			reply(201, c)
		case m[2] == "labels" && r.Method == "POST":
			for _, l := range in.([]any) {
				if !slices.Contains(i.Labels, l.(string)) {
					i.Labels = append(i.Labels, l.(string))
				}
			}
			reply(200, view(i)["labels"])
		case m[2] == "labels" && r.Method == "DELETE":
			i.Labels = slices.DeleteFunc(i.Labels, func(l string) bool { return l == m[3] })
			reply(200, view(i)["labels"])
		default:
			reply(418, map[string]any{"message": "unrouted " + r.Method + " " + r.URL.Path})
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestConformance(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Fixture {
		ready := &stateIssue{Number: 1, Labels: []string{gh.LabelReady, "bug"}}
		srv := statefulGitHub(t, ready, &stateIssue{Number: 2, Labels: []string{"bug"}})
		tr, err := gh.New(gh.Config{Owner: "o", Repo: "r", BaseURL: srv.URL + "/", HTTPClient: srv.Client()})
		if err != nil {
			t.Fatal(err)
		}
		return trackertest.Fixture{
			Tracker: tr, Ready: "1", Other: "2", Missing: "99",
			Comments: func(id api.TicketID) []string {
				if id != "1" {
					t.Fatalf("comments asked for %s; the fixture only comments on 1", id)
				}
				var out []string
				for _, c := range ready.Comments {
					out = append(out, c["body"].(string))
				}
				return out
			},
		}
	})
}
