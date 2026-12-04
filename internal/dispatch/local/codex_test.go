package local

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
)

// newAgentLocal is newLocal with the default agent set, so a brief without an Agent runs on it.
func newAgentLocal(t *testing.T, agentName, body string, environ []string, untrusted func(context.Context, api.Brief) []string) (*Dispatcher, string, error) {
	t.Helper()
	wt := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d, err := New(ctx, Config{Worktrees: dirWorktrees{wt}, Binary: script(t, body), Environ: environ, Agent: agentName, MaxConcurrent: 1, Now: time.Now, Untrusted: untrusted})
	return d, wt, err
}

// A configured codex agent runs the stage through `codex exec` with the prompt as its last
// argument, and its environment is scrubbed of provider keys as claude's is.
func TestCodexAgentRunsStage(t *testing.T) {
	parent := []string{"PATH=" + os.Getenv("PATH"), "HOME=/h", "OPENAI_API_KEY=k1", "ANTHROPIC_API_KEY=k2", "CODEX_API_KEY=k3"}
	d, wt, err := newAgentLocal(t, "codex", "printf '%s\\n' \"$@\" > argv.txt\nenv > env.txt\n", parent, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.Dispatch(context.Background(), bf)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, d, s)
	argv := strings.Split(strings.TrimSpace(read(t, filepath.Join(wt, "argv.txt"))), "\n")
	want := []string{"exec", "--json", "--skip-git-repo-check", "--sandbox", "workspace-write", "--"}
	if len(argv) != len(want)+1 || strings.Join(argv[:len(want)], " ") != strings.Join(want, " ") {
		t.Fatalf("argv = %q, want %q then the prompt", argv, want)
	}
	if !strings.Contains(argv[len(want)], bf.Name) {
		t.Errorf("prompt %q does not name the brief %s", argv[len(want)], bf.Name)
	}
	env := read(t, filepath.Join(wt, "env.txt"))
	for _, bad := range []string{"OPENAI_", "ANTHROPIC_", "CODEX_API_KEY"} {
		if strings.Contains(env, bad) {
			t.Errorf("codex env has %s:\n%s", bad, env)
		}
	}
}

// The plan preset puts codex in its read-only sandbox.
func TestCodexPlanIsReadOnly(t *testing.T) {
	argv, err := CodexPlanPreset.Argv(Run{Brief: bf, Prompt: "p", Stage: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(argv, " "); got != "codex exec --json --skip-git-repo-check --sandbox read-only -- p" {
		t.Errorf("argv = %q", got)
	}
}

// Without the config key the default stays claude.
func TestDefaultAgentIsClaude(t *testing.T) {
	d, wt, err := newAgentLocal(t, "", "printf '%s\\n' \"$@\" > argv.txt\n", []string{"PATH=" + os.Getenv("PATH")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.Dispatch(context.Background(), bf)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, d, s)
	if argv := read(t, filepath.Join(wt, "argv.txt")); !strings.Contains(argv, "--permission-mode\ndontAsk") {
		t.Errorf("default run is not the claude argv:\n%s", argv)
	}
}

// An agent the local dispatcher has no preset for is refused at start-up, by name.
func TestUnknownAgentRefused(t *testing.T) {
	_, _, err := newAgentLocal(t, "gemini", "exit 0\n", nil, nil)
	if err == nil || !strings.Contains(err.Error(), `agent "gemini" has no local preset`) {
		t.Fatalf("err = %v", err)
	}
}

// Codex cannot enforce the untrusted allowlist or a spend cap, so those briefs are refused and
// the agent never starts.
func TestCodexRefusesUnenforceableGuards(t *testing.T) {
	deny := func(context.Context, api.Brief) []string { return []string{"WebFetch"} }
	d, wt, err := newAgentLocal(t, "codex", "touch ran\n", []string{"PATH=" + os.Getenv("PATH")}, deny)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Dispatch(context.Background(), bf); err == nil || !strings.Contains(err.Error(), "no per-command allowlist") {
		t.Errorf("untrusted brief: err = %v", err)
	}
	d2, wt2, err := newAgentLocal(t, "codex", "touch ran\n", []string{"PATH=" + os.Getenv("PATH")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := bf
	b.Budget.USD = 2
	if _, err := d2.Dispatch(context.Background(), b); err == nil || !strings.Contains(err.Error(), "no spend cap") {
		t.Errorf("budgeted brief: err = %v", err)
	}
	for _, dir := range []string{wt, wt2} {
		if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
			t.Error("codex started for a refused brief")
		}
	}
}
