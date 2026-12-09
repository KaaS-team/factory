package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/KaaS-team/factory/internal/config"
)

// fakeMRs is a GitLab REST v4 for project acme/shop holding branches, merge requests and issues.
type fakeMRs struct {
	mu     sync.Mutex
	heads  map[int]string // merge request iid to head sha
	states map[int]string
	merged []string // "iid@sha" for each merge call that succeeded
}

func (f *fakeMRs) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	const pre = "/api/v4/projects/acme%2Fshop"
	p := strings.TrimPrefix(r.URL.EscapedPath(), pre)
	if r.Header.Get("Private-Token") != "glpat-test" {
		http.Error(w, `{"message":"401 Unauthorized"}`, http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case p == "/repository/branches/factory%2F7-a1":
		write(map[string]any{"name": "factory/7-a1", "commit": map[string]any{"committed_date": "2026-12-01T10:00:00Z"}})
	case strings.HasPrefix(p, "/repository/branches/"):
		http.Error(w, `{"message":"404 Branch Not Found"}`, http.StatusNotFound)
	case p == "/repository/compare":
		if r.URL.Query().Get("from") != "main" || r.URL.Query().Get("to") != "factory/7-a1" {
			http.Error(w, "bad compare", http.StatusBadRequest)
			return
		}
		write(map[string]any{"diffs": []map[string]any{{"old_path": "a.go", "new_path": "a.go"}, {"old_path": "gone.go", "new_path": "gone.go", "deleted_file": true}}})
	case p == "/merge_requests":
		if r.URL.Query().Get("source_branch") != "factory/7-a1" {
			write([]any{})
			return
		}
		write([]map[string]any{{"iid": 12, "state": f.states[12], "sha": f.heads[12], "source_branch": "factory/7-a1"}})
	case p == "/merge_requests/12/pipelines":
		write([]map[string]any{{"status": "success"}})
	case strings.HasSuffix(p, "/merge") && r.Method == http.MethodPut:
		var in struct {
			SHA string `json:"sha"`
		}
		_ = json.Unmarshal(body, &in)
		n := mrIID(p)
		// Like GitLab, a merge call without sha merges whatever the head is now.
		if in.SHA != "" && in.SHA != f.heads[n] {
			http.Error(w, `{"message":"SHA does not match HEAD of source branch"}`, http.StatusConflict)
			return
		}
		f.states[n] = "merged"
		f.merged = append(f.merged, strings.Trim(p, "/")+"@"+f.heads[n])
		write(map[string]any{"iid": n, "state": "merged"})
	case strings.HasPrefix(p, "/merge_requests/"):
		n := mrIID(p)
		write(map[string]any{"iid": n, "state": f.states[n], "sha": f.heads[n]})
	case strings.HasPrefix(p, "/issues/"):
		write(map[string]any{"iid": 7, "title": "t", "labels": []string{"factory:in-review"}})
	default:
		http.Error(w, "unrouted "+r.Method+" "+p, http.StatusNotFound)
	}
}

// mrIID reads the iid from a /merge_requests/<iid>[/...] path.
func mrIID(p string) int {
	rest, _, _ := strings.Cut(strings.TrimPrefix(p, "/merge_requests/"), "/")
	n, _ := strconv.Atoi(rest)
	return n
}

// TestGitLabDepsMergeRequests builds the command's deps for tracker gitlab against a fake GitLab and
// drives the observer and merge queue: the merge request is observed with green checks, and Run
// merges it pinned to the head SHA it had when it was queued, refusing one whose head moved.
func TestGitLabDepsMergeRequests(t *testing.T) {
	t.Chdir(t.TempDir())
	f := &fakeMRs{heads: map[int]string{12: "aaa111", 13: "bbb222"}, states: map[int]string{12: "opened", 13: "opened"}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	defer srv.Close()
	t.Setenv(envGitLabURL, srv.URL)
	t.Setenv(envGitLabToken, "glpat-test")

	deps, err := buildDeps(config.Config{Tracker: "gitlab", Repo: "acme/shop", Dispatcher: "local", Slots: 1, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if lq, ok := deps.Queue.(landingQueue); !ok || lq.MergeQueue == (notConfiguredQueue{}) {
		t.Fatal("gitlab got the not-configured queue")
	}
	ctx := context.Background()

	obs, err := deps.Observer.Observe(ctx, "7", 1)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Branch != "factory/7-a1" || obs.PR != 12 || obs.ChecksGreen == nil || !*obs.ChecksGreen {
		t.Fatalf("observation = %+v", obs)
	}
	if want := []string{"a.go", "gone.go"}; !reflect.DeepEqual(obs.DiffFiles, want) {
		t.Fatalf("diff files = %v, want %v", obs.DiffFiles, want)
	}

	if err := deps.Queue.Enqueue(ctx, "7", 12); err != nil {
		t.Fatal(err)
	}
	if err := deps.Queue.Enqueue(ctx, "8", 13); err != nil {
		t.Fatal(err)
	}
	q, err := deps.Queue.Queued(ctx)
	if err != nil || len(q) != 2 || q[0].Approved != "aaa111" || q[1].Approved != "bbb222" {
		t.Fatalf("Queued = %+v, %v", q, err)
	}

	// The head of !13 moves after approval: it must be refused, never merged.
	f.mu.Lock()
	f.heads[13] = "ccc333"
	f.mu.Unlock()

	rep, err := deps.Queue.(landingQueue).MergeQueue.Run(ctx) // the tracker queue under the landing step
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Landed, []string{"7"}) || !reflect.DeepEqual(rep.Refused, []string{"8"}) {
		t.Fatalf("report = %+v", rep)
	}
	if want := []string{"merge_requests/12/merge@aaa111"}; !reflect.DeepEqual(f.merged, want) {
		t.Fatalf("merged = %v, want %v", f.merged, want)
	}
	if q, _ := deps.Queue.Queued(ctx); len(q) != 0 {
		t.Fatalf("queue not drained: %+v", q)
	}
}

// TestGitLabMergeRaceRefused: a head that moves between the check and the merge call gets 409 from
// GitLab, because the merge passes the approved sha, and the entry is refused.
func TestGitLabMergeRaceRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	f := &fakeMRs{heads: map[int]string{12: "aaa111"}, states: map[int]string{12: "opened"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/merge") {
			f.mu.Lock()
			f.heads[12] = "moved"
			f.mu.Unlock()
		}
		f.serve(w, r)
	}))
	defer srv.Close()
	t.Setenv(envGitLabURL, srv.URL)
	t.Setenv(envGitLabToken, "glpat-test")
	deps, err := buildDeps(config.Config{Tracker: "gitlab", Repo: "acme/shop", Dispatcher: "local", Slots: 1, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := deps.Queue.Enqueue(ctx, "7", 12); err != nil {
		t.Fatal(err)
	}
	rep, err := deps.Queue.(landingQueue).MergeQueue.Run(ctx) // the tracker queue under the landing step
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Landed) != 0 || !reflect.DeepEqual(rep.Refused, []string{"7"}) || len(f.merged) != 0 {
		t.Fatalf("report = %+v, merged = %v", rep, f.merged)
	}
}
