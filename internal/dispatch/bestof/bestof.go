// Package bestof runs one ticket on N agents at once, each in its own worktree and branch, runs the
// gates in every worktree, and keeps the branch whose gates pass with the smallest diff. The other
// branches are deleted. The agents may be N different adapters or the same one N times.
package bestof

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/gate"
	"github.com/KaaS-team/factory/internal/gitx"
)

// Gate checks a finished worktree; nil means its gates pass.
type Gate func(ctx context.Context, dir string) error

// Command is a Gate that runs argv in the worktree and passes on exit status 0.
func Command(argv ...string) Gate {
	return func(ctx context.Context, dir string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, tail(out))
		}
		return nil
	}
}

// Verified is a Gate that runs the repo's gate command in the worktree and passes only on the
// GREEN FACTORY_GATES line, the same verdict the merge queue's verify takes (internal/gate).
func Verified(command string, timeout time.Duration) Gate {
	return func(ctx context.Context, dir string) error {
		res := gate.Run(ctx, gate.Spec{Command: command, Dir: dir, Timeout: timeout})
		if !res.Green() {
			return fmt.Errorf("gates not green: %s", res.Tail)
		}
		return nil
	}
}

// Spread returns n agents drawn from as in turn, so one agent asked for n attempts runs n times.
func Spread(as []agent.Agent, n int) []agent.Agent {
	if len(as) == 0 {
		return nil
	}
	out := make([]agent.Agent, n)
	for i := range out {
		out[i] = as[i%len(as)]
	}
	return out
}

// tail is the last 2 KiB of a gate's output, enough to say why it failed.
func tail(b []byte) string {
	const n = 2048
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.TrimSpace(string(b))
}

// Spec is one best-of run.
type Spec struct {
	Repo   string        // the repository the worktrees are added to
	Base   string        // the ref every attempt starts from
	Branch string        // the branch name prefix; attempt i gets <Branch>-<i>
	Prompt string        // the ticket's brief
	Agents []agent.Agent // one attempt per entry
	Gate   Gate
}

// Attempt is how one agent did.
type Attempt struct {
	Agent  string
	Branch string
	Lines  int   // lines added plus removed against Base
	Err    error // why the attempt does not count: the agent, an empty diff or the gate; nil when it passed
}

// Outcome is every attempt and the one kept.
type Outcome struct {
	Attempts []Attempt
	Winner   int // index into Attempts, -1 when none passed
}

// ErrNoWinner is returned when no attempt passed its gates.
var ErrNoWinner = errors.New("bestof: no attempt passed its gates")

// Pick returns the passing attempt with the smallest diff, the earlier one on a tie, or -1.
func Pick(as []Attempt) int {
	best := -1
	for i, a := range as {
		if a.Err == nil && (best < 0 || a.Lines < as[best].Lines) {
			best = i
		}
	}
	return best
}

// Run runs every attempt in parallel and keeps the winner's branch. Every worktree is removed, and
// every branch but the winner's is deleted, whatever the outcome.
func Run(ctx context.Context, s Spec) (Outcome, error) {
	if len(s.Agents) == 0 || s.Gate == nil || s.Branch == "" || strings.HasPrefix(s.Base, "-") {
		return Outcome{Winner: -1}, errors.New("bestof: a spec needs agents, a gate, a branch and a base")
	}
	out := Outcome{Attempts: make([]Attempt, len(s.Agents)), Winner: -1}
	dirs := make([]string, len(s.Agents))
	defer func() {
		bg := context.WithoutCancel(ctx)
		for i, d := range dirs {
			if d != "" {
				_, _ = git(bg, s.Repo, "worktree", "remove", "--force", d)
				_ = os.RemoveAll(d)
			}
			if i != out.Winner && out.Attempts[i].Branch != "" {
				_, _ = git(bg, s.Repo, "branch", "-D", out.Attempts[i].Branch)
			}
		}
		_, _ = git(bg, s.Repo, "worktree", "prune")
	}()
	// Worktrees are added one at a time: they share the repository's ref and config locks.
	for i, a := range s.Agents {
		br := s.Branch + "-" + strconv.Itoa(i+1)
		d, err := os.MkdirTemp("", "factory-bestof-")
		if err != nil {
			return out, err
		}
		dirs[i] = d
		if _, err := git(ctx, s.Repo, "worktree", "add", "-q", "-b", br, d, s.Base); err != nil {
			return out, err
		}
		out.Attempts[i] = Attempt{Agent: a.Name(), Branch: br}
	}
	var wg sync.WaitGroup
	for i, a := range s.Agents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out.Attempts[i].Lines, out.Attempts[i].Err = attempt(ctx, s, a, dirs[i])
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if out.Winner = Pick(out.Attempts); out.Winner < 0 {
		return out, ErrNoWinner
	}
	return out, nil
}

// attempt runs one agent in its worktree, commits what it left, measures the diff and runs the gate.
func attempt(ctx context.Context, s Spec, a agent.Agent, dir string) (int, error) {
	if _, err := a.Run(ctx, agent.Request{Dir: dir, Prompt: s.Prompt, Permission: agent.PermFull}, func(agent.Event) {}); err != nil {
		return 0, fmt.Errorf("agent %s: %w", a.Name(), err)
	}
	run := func(ctx context.Context, args ...string) (string, error) { return git(ctx, dir, args...) }
	if err := gitx.StageAll(ctx, run); err != nil {
		return 0, err
	}
	if _, err := git(ctx, dir, "commit", "-q", "--allow-empty", "--no-verify", "-m", "factory best-of: "+a.Name()); err != nil {
		return 0, err
	}
	stat, err := git(ctx, dir, "diff", "--numstat", s.Base, "HEAD")
	if err != nil {
		return 0, err
	}
	lines := numstat(stat)
	if lines == 0 {
		return 0, errors.New("the agent changed nothing")
	}
	if err := s.Gate(ctx, dir); err != nil {
		return lines, fmt.Errorf("gate: %w", err)
	}
	return lines, nil
}

// numstat sums added and removed lines from `git diff --numstat`. A binary file counts as one line.
func numstat(s string) int {
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		add, err1 := strconv.Atoi(f[0])
		del, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			n++
			continue
		}
		n += add + del
	}
	return n
}

// git runs git in dir with hooks off and a fixed identity, and returns stdout.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	base := []string{"-C", dir, "-c", "user.name=factory", "-c", "user.email=factory@localhost", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); err != nil {
		return o.String(), fmt.Errorf("bestof: git %s: %w: %s", args[0], err, strings.TrimSpace(e.String()))
	}
	return o.String(), nil
}
