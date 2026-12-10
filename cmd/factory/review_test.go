package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/review"
)

type editAgent func(dir string) error

func (f editAgent) Run(_ context.Context, dir, _ string) (string, error) { return "done", f(dir) }

func reviewRepo(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		c.Dir = d
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	w := func(name, body string) {
		t.Helper()
		p := filepath.Join(d, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	w("a.go", "package a\n")
	w(".factory/checks/todo.md", "---\nname: no-todo\nglobs: \"**/*.go\"\n---\nRemove TODO comments.\n")
	w(".factory/checks/docs.md", "---\nname: docs-only\nglobs: \"**/*.md\"\n---\nNever runs on a go change.\n")
	run("add", ".")
	run("commit", "-qm", "init")
	w("a.go", "package a\n// TODO x\n")
	t.Chdir(d)
}

func runReview(t *testing.T, agent review.Agent, args ...string) (string, error) {
	t.Helper()
	old := reviewAgent
	reviewAgent = agent
	t.Cleanup(func() { reviewAgent = old })
	var out bytes.Buffer
	root := newRoot()
	root.SetOut(&out)
	root.SetArgs(append([]string{"review"}, args...))
	err := root.Execute()
	return out.String(), err
}

// TestReviewCommandRunsSelectedPacks: `factory review` runs the pack that covers the change, not
// the one that does not, and an agent that edits nothing passes.
func TestReviewCommandRunsSelectedPacks(t *testing.T) {
	reviewRepo(t)
	out, err := runReview(t, editAgent(func(string) error { return nil }))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "pass\tno-todo") || strings.Contains(out, "docs-only") {
		t.Fatalf("out %q", out)
	}
}

// TestReviewCommandFailsOnPatch: an edit in the worktree is the finding, printed, and exits non-zero.
func TestReviewCommandFailsOnPatch(t *testing.T) {
	reviewRepo(t)
	out, err := runReview(t, editAgent(func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	}))
	if err == nil || !strings.Contains(err.Error(), "1 of 1 checks did not pass") {
		t.Fatalf("err %v out %q", err, out)
	}
	if !strings.Contains(out, "fail\tno-todo") || !strings.Contains(out, "-// TODO x") {
		t.Fatalf("out %q", out)
	}
}

// TestReviewCommandMatchesFileWithSpace: a changed file with a space in its name still selects its pack.
func TestReviewCommandMatchesFileWithSpace(t *testing.T) {
	reviewRepo(t)
	if err := os.WriteFile("my notes.md", []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pack := "---\nname: spaced\nglobs: \"my notes.md\"\n---\nCheck it.\n"
	if err := os.WriteFile(".factory/checks/spaced.md", []byte(pack), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runReview(t, editAgent(func(string) error { return nil }))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "pass\tspaced") {
		t.Fatalf("spaced pack did not run: %q", out)
	}
}

// finder reports one cited finding on the change, as a reviewer from another family would.
type finder struct{}

func (finder) Run(context.Context, string, string) (string, error) {
	return `[{"kind":"todo","file":"a.go","line":2,"quote":"// TODO x","message":"leftover TODO","confidence":0.9}]`, nil
}

// TestReviewSecondReviewer: `factory review --second` runs the picked second reviewer on each check
// and prints its cited finding, marked with its source.
func TestReviewSecondReviewer(t *testing.T) {
	reviewRepo(t)
	var asked string
	old := secondReviewer
	secondReviewer = func(builder string) (review.Agent, error) { asked = builder; return finder{}, nil }
	t.Cleanup(func() { secondReviewer = old })
	out, err := runReview(t, editAgent(func(string) error { return nil }), "--second")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if asked != "claude" || !strings.Contains(out, "finding\ta.go:2\tsecond\tleftover TODO") {
		t.Fatalf("builder %q out %q", asked, out)
	}
	out, err = runReview(t, editAgent(func(string) error { return nil }))
	if err != nil || strings.Contains(out, "finding") {
		t.Fatalf("without --second: err %v out %q", err, out)
	}
}

// TestReviewSecondNeedsOtherFamily: with only the builder's family installed, `factory review
// --second` refuses rather than reviewing with the same family.
func TestReviewSecondNeedsOtherFamily(t *testing.T) {
	reviewRepo(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	out, err := runReview(t, editAgent(func(string) error { return nil }), "--second")
	if err == nil || !strings.Contains(err.Error(), "no installed agent outside the anthropic family") {
		t.Fatalf("err %v out %q", err, out)
	}
}

// TestReviewSecondFollowsBuilder: `factory review --second` reads the builder from the agents
// config, so a codex-built change gets a claude second reviewer and a claude-built one does not.
// Each fake agent binary records its own name when it runs.
func TestReviewSecondFollowsBuilder(t *testing.T) {
	for _, tc := range []struct{ builder, want string }{{"codex", "claude"}, {"claude", "codex"}} {
		t.Run(tc.builder, func(t *testing.T) {
			reviewRepo(t)
			bin, log := t.TempDir(), filepath.Join(t.TempDir(), "ran")
			for _, name := range []string{"claude", "codex"} {
				script := "#!/bin/sh\necho " + name + " >> '" + log + "'\n"
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			git, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)
			if err := os.WriteFile(".factory/factory.yaml", []byte("agents: ["+tc.builder+"]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := runReview(t, editAgent(func(string) error { return nil }), "--second")
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			ran, _ := os.ReadFile(log)
			if got := strings.Fields(string(ran)); len(got) != 1 || got[0] != tc.want {
				t.Fatalf("builder %s: second reviewer ran %q, want %s", tc.builder, got, tc.want)
			}
		})
	}
}
