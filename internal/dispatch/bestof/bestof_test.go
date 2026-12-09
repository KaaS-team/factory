package bestof

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/agent"
)

// fakeAgent writes files into its worktree and answers; it never runs a real coding agent.
type fakeAgent struct {
	name  string
	files map[string]string
	err   error
}

func (f fakeAgent) Name() string                     { return f.name }
func (f fakeAgent) Binary() string                   { return f.name }
func (f fakeAgent) Capabilities() agent.Capabilities { return agent.Capabilities{} }
func (f fakeAgent) Run(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	if req.Permission != agent.PermFull || req.Prompt != "do the ticket" || req.Resume != "" {
		return agent.Result{}, errors.New("unexpected request")
	}
	for name, body := range f.files {
		if err := os.WriteFile(filepath.Join(req.Dir, name), []byte(body), 0o644); err != nil {
			return agent.Result{}, err
		}
	}
	return agent.Result{SessionID: f.name, StopReason: "end_turn"}, f.err
}

func tgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tgit(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tgit(t, dir, "add", ".")
	tgit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

// noBroken fails a worktree that holds a file named broken, like a red test suite.
func noBroken(_ context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, "broken")); err == nil {
		return errors.New("tests failed")
	}
	return nil
}

// TestKeepsSmallestPassingDiff: the smallest diff loses when its gate fails, an agent error and an
// empty diff never count, and the winner is the smallest passing diff. Only its branch survives.
func TestKeepsSmallestPassingDiff(t *testing.T) {
	dir := repo(t)
	agents := []agent.Agent{
		fakeAgent{name: "big", files: map[string]string{"a.go": "package a\n\nvar A, B, C = 1, 2, 3\nvar D = 4\nvar E = 5\n"}},
		fakeAgent{name: "red", files: map[string]string{"broken": "x\n"}},
		fakeAgent{name: "lazy"},
		fakeAgent{name: "crash", files: map[string]string{"c.go": "package a\n"}, err: errors.New("killed")},
		fakeAgent{name: "small", files: map[string]string{"a.go": "package a\n\nvar A = 1\n"}},
		fakeAgent{name: "same", files: map[string]string{"a.go": "package a\n\nvar B = 1\n"}},
	}
	out, err := Run(context.Background(), Spec{Repo: dir, Base: "main", Branch: "factory/t1-best", Prompt: "do the ticket", Agents: agents, Gate: noBroken})
	if err != nil {
		t.Fatal(err)
	}
	if out.Winner != 4 || out.Attempts[4].Agent != "small" || out.Attempts[4].Lines != 2 {
		t.Fatalf("winner %d, attempts %+v", out.Winner, out.Attempts)
	}
	for i, want := range []string{"", "gate: tests failed", "changed nothing", "killed", "", ""} {
		a := out.Attempts[i]
		if (want == "") != (a.Err == nil) || (want != "" && !strings.Contains(a.Err.Error(), want)) {
			t.Errorf("attempt %d (%s): err = %v, want %q", i, a.Agent, a.Err, want)
		}
	}
	if got := strings.Fields(tgit(t, dir, "branch", "--format=%(refname:short)")); strings.Join(got, " ") != "factory/t1-best-5 main" {
		t.Fatalf("branches left: %v", got)
	}
	if got := tgit(t, dir, "show", "factory/t1-best-5:a.go"); got != "package a\n\nvar A = 1\n" {
		t.Fatalf("winner branch holds %q", got)
	}
	if n := strings.Count(tgit(t, dir, "worktree", "list", "--porcelain"), "worktree "); n != 1 {
		t.Fatalf("%d worktrees left", n)
	}
}

func TestNoWinnerDeletesEveryBranch(t *testing.T) {
	dir := repo(t)
	agents := []agent.Agent{fakeAgent{name: "red", files: map[string]string{"broken": "x\n"}}, fakeAgent{name: "lazy"}}
	out, err := Run(context.Background(), Spec{Repo: dir, Base: "main", Branch: "b", Prompt: "do the ticket", Agents: agents, Gate: noBroken})
	if !errors.Is(err, ErrNoWinner) || out.Winner != -1 {
		t.Fatalf("out = %+v, err = %v", out, err)
	}
	if got := strings.TrimSpace(tgit(t, dir, "branch", "--format=%(refname:short)")); got != "main" {
		t.Fatalf("branches left: %q", got)
	}
}

func TestCommandGate(t *testing.T) {
	dir := t.TempDir()
	if err := Command("true")(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if err := Command("sh", "-c", "echo boom; exit 3")(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestSpecRefused(t *testing.T) {
	for _, s := range []Spec{{}, {Agents: []agent.Agent{fakeAgent{}}, Gate: noBroken, Branch: "b", Base: "--upload-pack=x"}} {
		if _, err := Run(context.Background(), s); err == nil {
			t.Fatalf("spec %+v ran", s)
		}
	}
}

func TestNumstat(t *testing.T) {
	if n := numstat("3\t1\ta.go\n-\t-\tlogo.png\n10\t0\tb.go\n"); n != 15 {
		t.Fatalf("numstat = %d", n)
	}
}

func TestSpread(t *testing.T) {
	a, b := fakeAgent{name: "a"}, fakeAgent{name: "b"}
	var got []string
	for _, x := range Spread([]agent.Agent{a, b}, 3) {
		got = append(got, x.Name())
	}
	if strings.Join(got, " ") != "a b a" || Spread(nil, 2) != nil {
		t.Fatalf("spread = %v", got)
	}
}

func TestVerifiedTakesOnlyGreen(t *testing.T) {
	dir := t.TempDir()
	green := `echo "FACTORY_GATES: status=GREEN passed=1 failed=0 skipped=0 failed_gates="`
	if err := Verified(green, time.Minute)(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"true", `echo "FACTORY_GATES: status=RED passed=0 failed=1 skipped=0 failed_gates=x"`} {
		if err := Verified(c, time.Minute)(context.Background(), dir); err == nil {
			t.Fatalf("%q passed", c)
		}
	}
}
