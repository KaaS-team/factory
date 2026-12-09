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

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/config"
)

// fakeAzurePRs is an Azure DevOps REST API for project Shop, repository shop-web: refs, commits,
// pull requests and their statuses, plus the work item routes SetPhase uses.
type fakeAzurePRs struct {
	mu     sync.Mutex
	heads  map[int]string // pull request id to head sha
	status map[int]string
	merged []string // "id@sha" for each completion that succeeded
}

func (f *fakeAzurePRs) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Basic OnBhdC10ZXN0" { // base64(":pat-test")
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, _ := io.ReadAll(r.Body)
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	p, q := r.URL.Path, r.URL.Query()
	const git = "/acme/Shop/_apis/git/repositories/shop-web"
	switch {
	case p == git+"/refs":
		var v []map[string]string
		if f := q.Get("filter"); strings.HasPrefix("heads/factory/7-a1", f) {
			v = append(v, map[string]string{"name": "refs/heads/factory/7-a1", "objectId": "c0ffee"})
		}
		write(map[string]any{"value": v})
	case p == git+"/commits/c0ffee":
		write(map[string]any{"committer": map[string]any{"date": "2026-12-01T10:00:00Z"}})
	case p == git+"/diffs/commits":
		if q.Get("baseVersion") != "main" || q.Get("targetVersion") != "factory/7-a1" {
			http.Error(w, "bad diff", http.StatusBadRequest)
			return
		}
		write(map[string]any{"changes": []map[string]any{
			{"item": map[string]any{"path": "/src", "isFolder": true}},
			{"item": map[string]any{"path": "/src/a.go"}},
		}})
	case p == git+"/pullrequests":
		var v []map[string]any
		if q.Get("searchCriteria.sourceRefName") == "refs/heads/factory/7-a1" {
			v = append(v, f.pr(12))
		}
		write(map[string]any{"value": v})
	case p == git+"/pullRequests/12/statuses":
		write(map[string]any{"value": []map[string]any{
			{"id": 1, "state": "failed", "context": map[string]string{"genre": "ci", "name": "build"}},
			{"id": 2, "state": "succeeded", "context": map[string]string{"genre": "ci", "name": "build"}},
		}})
	case strings.HasPrefix(p, git+"/pullrequests/"):
		n, _ := strconv.Atoi(strings.TrimPrefix(p, git+"/pullrequests/"))
		if r.Method == http.MethodPatch {
			var in struct {
				Status string `json:"status"`
				Last   struct {
					CommitID string `json:"commitId"`
				} `json:"lastMergeSourceCommit"`
			}
			_ = json.Unmarshal(body, &in)
			if in.Status != "completed" || in.Last.CommitID != f.heads[n] {
				http.Error(w, `{"message":"TF401192: The pull request was updated"}`, http.StatusConflict)
				return
			}
			f.status[n] = "completed"
			f.merged = append(f.merged, strconv.Itoa(n)+"@"+in.Last.CommitID)
		}
		write(f.pr(n))
	case strings.HasPrefix(p, "/acme/Shop/_apis/wit/workitems/"):
		write(map[string]any{"id": 7, "rev": 3, "fields": map[string]any{"System.Title": "t", "System.Tags": "factory:in-review"}})
	default:
		http.Error(w, "unrouted "+r.Method+" "+p, http.StatusNotFound)
	}
}

func (f *fakeAzurePRs) pr(n int) map[string]any {
	return map[string]any{"pullRequestId": n, "status": f.status[n], "lastMergeSourceCommit": map[string]string{"commitId": f.heads[n]}}
}

// TestAzureDepsPullRequests builds the command's deps for tracker azure against a fake Azure DevOps
// and drives the observer and merge queue: the pull request is observed with its newest status
// green, and Run completes it pinned to the head SHA it had when queued, refusing one whose head
// moved, including a move between the check and the completion call.
func TestAzureDepsPullRequests(t *testing.T) {
	t.Chdir(t.TempDir())
	f := &fakeAzurePRs{heads: map[int]string{12: "aaa111", 13: "bbb222", 14: "ddd444"},
		status: map[int]string{12: "active", 13: "active", 14: "active"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/14") {
			f.mu.Lock()
			f.heads[14] = "moved"
			f.mu.Unlock()
		}
		f.serve(w, r)
	}))
	defer srv.Close()
	t.Setenv(envAzureOrgURL, srv.URL+"/acme")
	t.Setenv(envAzureToken, "pat-test")
	t.Setenv(envAzureRepo, "shop-web")

	deps, err := buildDeps(config.Config{Tracker: "azure", Repo: "Shop", Dispatcher: "local", Slots: 1, Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	obs, err := deps.Observer.Observe(ctx, "7", 1)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Branch != "factory/7-a1" || obs.PR != 12 || obs.ChecksGreen == nil || !*obs.ChecksGreen {
		t.Fatalf("observation = %+v", obs)
	}
	if want := []string{"src/a.go"}; !reflect.DeepEqual(obs.DiffFiles, want) {
		t.Fatalf("diff files = %v, want %v", obs.DiffFiles, want)
	}

	for i, n := range []int{12, 13, 14} {
		if err := deps.Queue.Enqueue(ctx, api.TicketID([]string{"7", "8", "9"}[i]), n); err != nil {
			t.Fatal(err)
		}
	}
	q, err := deps.Queue.Queued(ctx)
	if err != nil || len(q) != 3 || q[0].Approved != "aaa111" || q[0].Head != "#12" {
		t.Fatalf("Queued = %+v, %v", q, err)
	}
	f.mu.Lock()
	f.heads[13] = "ccc333"
	f.mu.Unlock()

	rep, err := deps.Queue.(landingQueue).MergeQueue.Run(ctx) // the tracker queue under the landing step
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.Landed, []string{"7"}) || !reflect.DeepEqual(rep.Refused, []string{"8", "9"}) {
		t.Fatalf("report = %+v", rep)
	}
	if want := []string{"12@aaa111"}; !reflect.DeepEqual(f.merged, want) {
		t.Fatalf("merged = %v, want %v", f.merged, want)
	}
}
