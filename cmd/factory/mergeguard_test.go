package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/core"
	"github.com/KaaS-team/factory/internal/manager"
	"github.com/KaaS-team/factory/internal/plan"
	"github.com/KaaS-team/factory/internal/store"
	gh "github.com/KaaS-team/factory/internal/tracker/github"
)

// guardHub is a GitHub with issue 1 queued as PR #11, whose head has the given check run conclusion
// and which changes the given files.
type guardHub struct {
	mu         sync.Mutex
	label      string
	comments   []string
	conclusion string
	running    bool // the check run has not completed
	files      []string
	body       string  // issue 1's body; its acceptance lines are the build goal
	report     *string // report.md on report/1; nil: not pushed
	landable   bool    // the PR may pass the guard: observing it is no error
	observed   bool    // the merge step observed the ticket, so the guard let it through
}

func (f *guardHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	write := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	p := strings.TrimPrefix(r.URL.Path, "/repos/o/r")
	switch {
	case r.URL.Path == "/user":
		write(map[string]any{"login": "factory-bot"})
	case r.Method == "GET" && p == "/issues":
		var out []map[string]any
		if f.label == r.URL.Query().Get("labels") {
			out = append(out, map[string]any{"number": 1, "labels": []map[string]any{{"name": f.label}}})
		}
		write(out)
	case r.Method == "GET" && p == "/issues/1/comments":
		var out []map[string]any
		for i, b := range f.comments {
			out = append(out, map[string]any{"body": b, "user": map[string]any{"login": "factory-bot"},
				"created_at": fmt.Sprintf("2026-12-0%dT00:00:00Z", i+1)})
		}
		write(out)
	case r.Method == "POST" && p == "/issues/1/comments":
		var b struct{ Body string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.comments = append(f.comments, b.Body)
		w.WriteHeader(http.StatusCreated)
		write(map[string]any{})
	case r.Method == "GET" && p == "/issues/1":
		write(map[string]any{"number": 1, "body": f.body, "labels": []map[string]any{{"name": f.label}}})
	case r.Method == "GET" && p == "/contents/report.md" && r.URL.Query().Get("ref") == "report/1":
		if f.report == nil {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		write(map[string]any{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(*f.report))})
	case r.Method == "GET" && p == "/pulls" && r.URL.Query().Get("head") == "o:factory/1-a1":
		write([]map[string]any{{"number": 11, "state": "open"}})
	case r.Method == "DELETE" && strings.HasPrefix(p, "/issues/1/labels"):
		f.label = ""
		write([]any{})
	case r.Method == "POST" && p == "/issues/1/labels":
		var l []string
		_ = json.NewDecoder(r.Body).Decode(&l)
		f.label = l[0]
		write([]any{})
	case p == "/pulls/11":
		write(map[string]any{"number": 11, "state": "open", "html_url": "https://github.com/o/r/pull/11", "head": map[string]any{"sha": "abc1234", "ref": "factory/1-a1"}})
	case p == "/pulls/11/files":
		var out []map[string]any
		for _, x := range f.files {
			out = append(out, map[string]any{"filename": x, "additions": 3})
		}
		write(out)
	case p == "/commits/abc1234/status":
		write(map[string]any{"state": "pending", "statuses": []any{}})
	case p == "/commits/abc1234/check-runs":
		status := "completed"
		if f.running {
			status = "in_progress"
		}
		write(map[string]any{"total_count": 1, "check_runs": []map[string]any{{"status": status, "conclusion": f.conclusion}}})
	default:
		http.Error(w, `{"message":"unrouted `+r.Method+" "+r.URL.Path+`"}`, http.StatusTeapot)
	}
}

// queueHub queues issue 1 as PR #11 on hub, in a real clone with an origin, and returns the merge
// step factory run builds over it: gitHubParts' queue inside the landing queue.
func queueHub(t *testing.T, c config.Config, hub *guardHub) core.MergeQueue {
	t.Helper()
	root := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "--bare", "remote.git"},
		{"clone", "-q", "remote.git", "clone"},
		{"-C", "clone", "commit", "-q", "--allow-empty", "-m", "base"},
		{"-C", "clone", "push", "-q", "origin", "HEAD:refs/heads/main"},
	} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	t.Chdir(filepath.Join(root, "clone"))
	hub.label = gh.LabelInReview
	hub.comments = []string{"Queued for merge as PR #11.\n\n<!-- factory:queued {\"pr\":11,\"head\":\"abc1234\"} -->"}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	t.Setenv(envGitHubToken, "test-token")
	t.Setenv(envGitHubURL, srv.URL)
	tr, err := gh.New(gh.Config{Owner: "o", Repo: "r", BaseURL: srv.URL + "/", HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	c.Repo = "o/r"
	_, q, err := gitHubParts(c, tr)
	if err != nil {
		t.Fatal(err)
	}
	// A held ticket is never observed; one that is observed fails the run unless the hub expects it to
	// pass the guard. That one waits for a recorded session, so it does not land either.
	latest := func(context.Context, api.TicketID) (api.Observation, error) {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		hub.observed = true
		if hub.landable {
			return api.Observation{}, store.ErrSessionNotRecorded
		}
		return api.Observation{}, errors.New("observed a ticket the guard should have held")
	}
	var watches sync.WaitGroup
	lq, err := newLandingQueue(q, latest, c.Landing, io.Discard, &watches)
	if err != nil {
		t.Fatal(err)
	}
	return lq
}

// confident is a landing config that merges; its hooks fail, so nothing lands by accident.
var confident = config.Landing{Mode: "confident", TestCmd: "false", LandCmd: "false"}

// guardedRun runs one merge step in confident mode and returns the open items in the inbox's
// attention store, after checking that the PR was held.
func guardedRun(t *testing.T, c config.Config, hub *guardHub) []attention.Item {
	t.Helper()
	c.Landing = confident
	rep, err := queueHub(t, c, hub).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Landed) != 0 {
		t.Fatalf("landed %v, want the PR held", rep.Landed)
	}
	if hub.label != gh.LabelNeedsHuman {
		t.Fatalf("issue label = %q, want %s", hub.label, gh.LabelNeedsHuman)
	}
	items, err := withObserve(nil, nil).(attention.Lister).Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// Mode off lands nothing, so it asks nobody to approve and leaves the ticket queued.
func TestRunQueueOffModeAsksNobody(t *testing.T) {
	hub := &guardHub{conclusion: "success", files: []string{"infra/main.tf"}}
	q := queueHub(t, config.Config{ProtectedPaths: []string{"infra/"}, AutoMergeMaxRisk: "low"}, hub)
	if _, err := q.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	items, err := withObserve(nil, nil).(attention.Lister).Open(context.Background())
	if err != nil || len(items) != 0 || hub.label != gh.LabelInReview {
		t.Fatalf("inbox %+v, label %q, err %v: want nothing raised and the ticket still queued", items, hub.label, err)
	}
}

// A green PR that touches a protected path, with auto_merge off (the default), leaves the queue and
// shows in the inbox as a merge_approval linked to the PR.
func TestRunQueueRaisesMergeApproval(t *testing.T) {
	c := config.Config{ProtectedPaths: []string{"infra/"}, AutoMergeMaxRisk: "low"}
	items := guardedRun(t, c, &guardHub{conclusion: "success", files: []string{"infra/main.tf"}})
	if len(items) != 1 || items[0].Kind != attention.MergeApproval || items[0].Ticket != "1" {
		t.Fatalf("inbox = %+v, want one merge_approval for ticket 1", items)
	}
	if !strings.Contains(items[0].Why, "touches protected path infra/main.tf") {
		t.Errorf("why = %q", items[0].Why)
	}
	if len(items[0].Links) != 1 || items[0].Links[0] != "https://github.com/o/r/pull/11" {
		t.Errorf("links = %v, want the PR so chat approvals can pin its head", items[0].Links)
	}
}

// A red check run, or one still running, is missing proof, whatever the policy says.
func TestRunQueueRaisesMissingProof(t *testing.T) {
	for name, tc := range map[string]struct {
		hub *guardHub
		why string
	}{
		"red":     {&guardHub{conclusion: "failure", files: []string{"docs/a.md"}}, "the gate is not green"},
		"running": {&guardHub{running: true, files: []string{"docs/a.md"}}, "no gate result"},
	} {
		t.Run(name, func(t *testing.T) {
			items := guardedRun(t, config.Config{AutoMerge: true, AutoMergeMaxRisk: "high"}, tc.hub)
			if len(items) != 1 || items[0].Kind != attention.MissingProof || !strings.Contains(items[0].Why, tc.why) {
				t.Fatalf("inbox = %+v, want one missing_proof saying %q", items, tc.why)
			}
		})
	}
}

// goalBody is an issue with one acceptance line, and fullReport the build report that completes it.
const goalBody = "## Acceptance\n- AC-1: the widget works\n"

func fullReport() string {
	r := "- [x] AC-1: the widget works | test: TestWidget\n"
	for _, c := range plan.Checkpoints {
		r += "- [x] " + c.ID + ": none\n"
	}
	return r
}

// Verify fails a real run whose build report leaves a goal row unchecked or a checkpoint
// unanswered: factory run's merge step holds the PR with a missing_proof item, though the gate is
// green and policy would auto-merge it. A complete report passes the guard.
func TestRunQueueVerifiesBuildReport(t *testing.T) {
	c := config.Config{AutoMerge: true, AutoMergeMaxRisk: "high"}
	hubFor := func(report *string) *guardHub {
		return &guardHub{conclusion: "success", files: []string{"docs/a.md"}, body: goalBody, report: report}
	}
	full := fullReport()
	unchecked := strings.Replace(full, "[x] AC-1", "[ ] AC-1", 1)
	unanswered := strings.Replace(full, "- [x] cap-or-pin-raised: none\n", "", 1)
	for name, tc := range map[string]struct {
		report *string
		why    string
	}{
		"unchecked goal row":     {&unchecked, "goal row AC-1 is unchecked"},
		"unanswered checkpoint":  {&unanswered, "checkpoint cap-or-pin-raised is unanswered"},
		"no build report pushed": {nil, "goal row AC-1 is unchecked"},
	} {
		t.Run(name, func(t *testing.T) {
			items := guardedRun(t, c, hubFor(tc.report))
			if len(items) != 1 || items[0].Kind != attention.MissingProof || !strings.Contains(items[0].Why, tc.why) {
				t.Fatalf("inbox = %+v, want one missing_proof saying %q", items, tc.why)
			}
		})
	}
	t.Run("complete report", func(t *testing.T) {
		hub := hubFor(&full)
		hub.landable = true
		cc := c
		cc.Landing = confident
		if _, err := queueHub(t, cc, hub).Run(context.Background()); err != nil {
			t.Fatal(err)
		}
		items, err := withObserve(nil, nil).(attention.Lister).Open(context.Background())
		if err != nil || len(items) != 0 || !hub.observed || hub.label != gh.LabelInReview {
			t.Fatalf("inbox %+v, observed %v, label %q, err %v: want the PR past the guard", items, hub.observed, hub.label, err)
		}
	})
}

// factory manage reads the same report through the same reader and steers the agent with the gap.
func TestManagePortSteersOnBuildReport(t *testing.T) {
	unchecked := strings.Replace(fullReport(), "[x] AC-1", "[ ] AC-1", 1)
	hub := &guardHub{body: goalBody, report: &unchecked}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	t.Setenv(envGitHubToken, "test-token")
	t.Setenv(envGitHubURL, srv.URL)
	ctl := porttest.NewControl(api.Board{Slots: []api.Slot{{
		Ticket: api.Ticket{ID: "1"}, Phase: api.PhaseRunning,
		Session: &api.Session{Attempt: 1, StartedAt: time.Now()}, LastPush: time.Now(),
	}}})
	p, err := managePort(config.Config{Tracker: "github", Repo: "o/r"}, ctl, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.New(manager.Config{}, p, p, auditPort{}).Pass(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := ctl.Calls()
	if len(calls) != 1 || !strings.Contains(calls[0], "steer 1: Verify will fail this PR") || !strings.Contains(calls[0], "goal row AC-1 is unchecked") {
		t.Fatalf("calls = %q, want one steer naming the unchecked row", calls)
	}
}

func TestMergePolicy(t *testing.T) {
	ask := func(p mergePolicy, class contract.RiskClass) bool {
		return p.Evaluate(context.Background(), contract.PolicyRequest{Check: contract.CheckAutoMerge, Value: string(class)}).Allow
	}
	for _, tc := range []struct {
		p     mergePolicy
		class contract.RiskClass
		want  bool
	}{
		{mergePolicy{auto: false, maxRisk: contract.RiskHigh}, contract.RiskLow, false},
		{mergePolicy{auto: true, maxRisk: contract.RiskLow}, contract.RiskLow, true},
		{mergePolicy{auto: true, maxRisk: contract.RiskLow}, contract.RiskMedium, false},
		{mergePolicy{auto: true, maxRisk: contract.RiskMedium}, contract.RiskMedium, true},
		{mergePolicy{auto: true, maxRisk: contract.RiskHigh}, "unknown", false},
	} {
		if got := ask(tc.p, tc.class); got != tc.want {
			t.Errorf("%+v %s: allow %v, want %v", tc.p, tc.class, got, tc.want)
		}
	}
	if (mergePolicy{auto: true, maxRisk: contract.RiskHigh}).Evaluate(context.Background(), contract.PolicyRequest{Check: contract.CheckModel, Value: "x"}).Allow {
		t.Error("a check other than auto_merge was allowed")
	}
}
