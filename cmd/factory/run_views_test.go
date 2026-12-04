package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/core"
	"github.com/KaaS-team/factory/internal/events"
	"github.com/KaaS-team/factory/internal/steer"
	"github.com/KaaS-team/factory/internal/web"
)

// fakeToken is shaped like a GitHub token so the redactor must catch it on the page. It is built
// at run time so no token-shaped literal sits in the source.
var fakeToken = "ghp" + "_" + strings.Repeat("x1", 18)

// runViewsRig builds the real Control the way `factory serve` and `factory dashboard` do
// (newControl over buildDeps, dispatcher "local") in a git repo with an origin, with a fake
// `claude` on PATH that prints to both streams and edits a tracked file. It dispatches ticket 7
// and waits for the agent to finish.
func runViewsRig(t *testing.T) api.Control {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(root, "init", "-q", "--bare", "origin.git")
	git(root, "init", "-q", repo)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("first line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(repo, "add", "README.md")
	git(repo, "commit", "-q", "-m", "first")
	git(repo, "branch", "-M", "main")
	git(repo, "remote", "add", "origin", filepath.Join(root, "origin.git"))
	git(repo, "push", "-q", "origin", "main")
	git(repo, "fetch", "-q", "origin")

	bin := filepath.Join(root, "bin")
	done := filepath.Join(root, "agent-done")
	agent := "#!/bin/sh\necho 'hello from the agent'\necho 'token " + fakeToken + "'\necho 'a warning' >&2\n" +
		"echo 'agent changed line' >> README.md\ntouch " + done + "\n"
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(repo)

	trk := porttest.NewTracker(api.Ticket{ID: "7", Title: "seven", Body: "## Acceptance\n\n- the agent prints\n", Repo: "acme/shop"})
	trackers["fake-views"] = func(config.Config) (api.Tracker, error) { return trk, nil }
	t.Cleanup(func() { delete(trackers, "fake-views") })

	ctl, err := newControl(config.Config{Tracker: "fake-views", Dispatcher: "local", Repo: "acme/shop", Base: "main", Slots: 1, PollInterval: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := ctl.Dispatch(ctx, "7"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(done); err == nil {
			return ctl
		}
		if time.Now().After(end) {
			t.Fatal("the fake agent never finished")
		}
	}
}

// outputText is the text of every output event in the ticket's history, waiting up to 5 seconds
// for want to show up.
func outputText(t *testing.T, ctl api.Control, want string) string {
	t.Helper()
	var text strings.Builder
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		evs, _ := ctl.(api.Historian).History(context.Background(), "7")
		text.Reset()
		for _, e := range evs {
			if c, err := events.Parse(e); err == nil {
				text.WriteString(c.Text)
			}
		}
		if strings.Contains(text.String(), want) {
			break
		}
	}
	return text.String()
}

func get(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	body, _ := io.ReadAll(rec.Body)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, rec.Code, body)
	}
	return string(body)
}

// The local dispatcher's raw output reaches the run page's terminal through the real Control:
// for an operator, redacted; never for a customer view.
func TestRunPageTerminalShowsRealLocalRun(t *testing.T) {
	ctl := runViewsRig(t)
	if out := outputText(t, ctl, "a warning"); !strings.Contains(out, "hello from the agent") || !strings.Contains(out, "a warning") {
		t.Fatalf("the core published no agent output; history has %q", out)
	}
	op := get(t, web.Handler(ctl, web.Options{Operator: true}), "/runs/7")
	for _, want := range []string{"hello from the agent", "a warning", `data-stream="stderr"`} {
		if !strings.Contains(op, want) {
			t.Errorf("operator run page lacks %q", want)
		}
	}
	if strings.Contains(op, fakeToken) {
		t.Error("operator run page shows the token unredacted")
	}
	if cust := get(t, web.Handler(ctl, web.Options{}), "/runs/7"); strings.Contains(cust, "hello from the agent") {
		t.Error("a customer run page shows agent output")
	}
}

// The real Control serves the attempt's diff from its worktree, so /runs/{id}/diff shows what the
// agent changed, and records an approval.
func TestDiffPageAndApprovalThroughRealControl(t *testing.T) {
	ctl := runViewsRig(t)
	if _, ok := ctl.(steer.Differ); !ok {
		t.Fatal("the real Control is not a steer.Differ")
	}
	page := get(t, web.Handler(ctl, web.Options{}), "/runs/7/diff")
	if !strings.Contains(page, "agent changed line") || !strings.Contains(page, "README.md") {
		t.Fatalf("diff page lacks the agent's change:\n%s", page)
	}
	if strings.Contains(page, "could not be loaded") {
		t.Fatal("diff page reports a load error")
	}
	ctx := context.Background()
	recorded, err := steer.Send(ctx, ctl, "7", steer.Review{Verdict: steer.Approve})
	if err != nil || !recorded {
		t.Fatalf("approve: recorded %v, err %v", recorded, err)
	}
	evs, _ := ctl.(api.Historian).History(ctx, "7")
	for _, e := range evs {
		if e.Kind == core.KindApproved {
			return
		}
	}
	t.Fatal("no approved event in the run's history")
}
