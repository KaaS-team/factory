package local

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/runtime"
)

// TestRunAsksForSetupOnceAndAdoptsIt: while the repo has no box setup, the agent's prompt asks for
// a draft; the run's end validates the draft and writes runtime.SetupFile in the repo, and the next
// run is not asked again. A draft that fails validation is not written and fails the run.
func TestRunAsksForSetupOnceAndAdoptsIt(t *testing.T) {
	repo, wt := t.TempDir(), t.TempDir()
	// The fake agent records its argv, and writes a draft only when asked for one.
	draft := filepath.Join(t.TempDir(), "draft.json")
	body := `echo "$@" > args.txt
case "$*" in *setup.draft.json*) mkdir -p .factory; cat '` + draft + `' > .factory/setup.draft.json;; esac
`
	run := func(content string) error {
		t.Helper()
		if err := os.WriteFile(draft, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d, err := New(ctx, Config{Worktrees: dirWorktrees{wt}, Binary: script(t, body), SetupRepo: repo, Now: time.Now,
			Environ: []string{"PATH=" + os.Getenv("PATH")}})
		if err != nil {
			t.Fatal(err)
		}
		s, err := d.Dispatch(context.Background(), bf)
		if err != nil {
			t.Fatal(err)
		}
		wctx, wcancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer wcancel()
		return d.Wait(wctx, s)
	}

	if err := run(`{"image": "golang:1.26", "run": [""]}`); err == nil || !strings.Contains(err.Error(), "box setup") {
		t.Fatalf("invalid draft: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, runtime.SetupFile)); err == nil {
		t.Fatal("an invalid draft was written")
	}
	if err := run(`{"image": "golang:1.26", "run": ["go mod download"]}`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, filepath.Join(wt, "args.txt")), runtime.DraftFile) {
		t.Fatal("the prompt did not ask for a setup")
	}
	s, ok, err := runtime.LoadSetup(repo)
	if err != nil || !ok || s.Image != "golang:1.26" || len(s.Run) != 1 {
		t.Fatalf("setup %+v %v %v", s, ok, err)
	}
	if _, err := os.Stat(filepath.Join(wt, runtime.DraftFile)); err == nil {
		t.Fatal("the draft was left in the worktree")
	}
	if err := run(`{"image": "other"}`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(read(t, filepath.Join(wt, "args.txt")), runtime.DraftFile) {
		t.Fatal("the agent was asked again after the setup was adopted")
	}
	if s2, _, _ := runtime.LoadSetup(repo); s2.Image != "golang:1.26" {
		t.Fatalf("setup rewritten: %+v", s2)
	}
}
