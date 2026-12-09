package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/config"
)

// writerAgent stands in for a coding agent: it writes its files into the worktree it is given.
type writerAgent struct {
	name  string
	files map[string]string
}

func (w writerAgent) Name() string                     { return w.name }
func (w writerAgent) Binary() string                   { return w.name }
func (w writerAgent) Capabilities() agent.Capabilities { return agent.Capabilities{} }
func (w writerAgent) Run(_ context.Context, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
	for name, body := range w.files {
		if err := os.WriteFile(filepath.Join(req.Dir, name), []byte(body), 0o644); err != nil {
			return agent.Result{}, err
		}
	}
	return agent.Result{StopReason: "end_turn"}, nil
}

// redWhenBroken is a gate script: RED when the worktree holds a file named broken, else GREEN.
const redWhenBroken = `if [ -e broken ]; then echo "FACTORY_GATES: status=RED passed=0 failed=1 skipped=0 failed_gates=test"; ` +
	`else echo "FACTORY_GATES: status=GREEN passed=1 failed=0 skipped=0 failed_gates="; fi`

func bgit(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// TestBestOfKeepsExactlyOneResult: one ready ticket runs on three agents. The smallest diff is red
// under the gate, so the kept result is the smaller of the two green ones, and it is the only one.
func TestBestOfKeepsExactlyOneResult(t *testing.T) {
	t.Chdir(t.TempDir())
	bgit(t, "init", "-q", "-b", "main")
	if err := os.WriteFile("a.go", []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bgit(t, "add", ".")
	bgit(t, "commit", "-q", "-m", "init")

	fakes := map[string]agent.Agent{
		"big":   writerAgent{"big", map[string]string{"a.go": "package a\n\nvar A = 1\nvar B = 2\nvar C = 3\n"}},
		"red":   writerAgent{"red", map[string]string{"broken": "x\n"}},
		"small": writerAgent{"small", map[string]string{"a.go": "package a\n\nvar A = 1\n"}},
	}
	oldAgent, oldControl := bestOfAgent, newControl
	bestOfAgent = func(name string) (agent.Agent, bool) { a, ok := fakes[name]; return a, ok }
	newControl = func(config.Config) (api.Control, error) {
		return porttest.NewControl(api.Board{Ready: []api.Ticket{{ID: "42", Title: "add A", Body: "declare A"}}}), nil
	}
	t.Cleanup(func() { bestOfAgent, newControl = oldAgent, oldControl })

	out, _, err := runCLI(t, "best-of", "42", "--n", "3", "--agent", "big,red,small", "--base", "main", "--gate", redWhenBroken)
	if err != nil {
		t.Fatalf("best-of: %v\n%s", err, out)
	}
	if n := strings.Count(out, "attempt\t"); n != 3 {
		t.Fatalf("want 3 attempts, got %d:\n%s", n, out)
	}
	if n := strings.Count(out, "kept\t"); n != 1 || !strings.Contains(out, "kept\tfactory/42-best-3\n") {
		t.Fatalf("want exactly one kept result, factory/42-best-3:\n%s", out)
	}
	if got := strings.Fields(bgit(t, "branch", "--format=%(refname:short)")); strings.Join(got, " ") != "factory/42-best-3 main" {
		t.Fatalf("branches left: %v", got)
	}
	if got := bgit(t, "show", "factory/42-best-3:a.go"); got != "package a\n\nvar A = 1\n" {
		t.Fatalf("kept branch holds %q", got)
	}
}

func TestBestOfRefusesTicketNotReady(t *testing.T) {
	t.Chdir(t.TempDir())
	old := newControl
	newControl = func(config.Config) (api.Control, error) { return porttest.NewControl(api.Board{}), nil }
	t.Cleanup(func() { newControl = old })
	if _, _, err := runCLI(t, "best-of", "7", "--agent", "claude"); err == nil || !strings.Contains(err.Error(), "not on the ready list") {
		t.Fatalf("err = %v", err)
	}
}
