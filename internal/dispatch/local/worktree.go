package local

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/dispatch/brief"
)

// Worktrees prepares the directory a run executes in.
type Worktrees interface {
	Add(ctx context.Context, b api.Brief) (dir string, err error)
}

// GitWorktrees creates one git worktree per session under Root, on the
// brief's branch, starting from origin/<base> of the repo at Repo.
type GitWorktrees struct {
	Repo string
	Root string
}

// Dir is the worktree of one attempt: <Root>/factory-<ticket>-a<attempt>. `factory open` reads it back.
func (g GitWorktrees) Dir(ticket api.TicketID, attempt int) string {
	return filepath.Join(g.Root, fmt.Sprintf("factory-%s-a%d", ticket, attempt))
}

// Add returns Dir for the brief, creating it when absent so a retried dispatch finds the same worktree.
func (g GitWorktrees) Add(ctx context.Context, b api.Brief) (string, error) {
	if _, err := brief.Render(b); err != nil { // refs and ticket are checked there
		return "", err
	}
	dir := g.Dir(b.Ticket, b.Attempt)
	if _, err := os.Stat(dir); err == nil {
		if !g.registered(ctx, dir) {
			return "", fmt.Errorf("local: %s exists but is not a worktree of %s; remove it", dir, g.Repo)
		}
		return dir, nil
	}
	if err := os.MkdirAll(g.Root, 0o755); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "-C", g.Repo, "worktree", "add", "-B", b.Branch, dir, "origin/"+b.Base)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("local: git worktree add: %w: %s", err, firstLine(out))
	}
	return dir, nil
}

// registered reports whether dir is a worktree git lists for Repo, so a stray or half-made dir is
// never reused.
func (g GitWorktrees) registered(ctx context.Context, dir string) bool {
	out, err := exec.CommandContext(ctx, "git", "-C", g.Repo, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return false
	}
	want := realPath(dir)
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok && realPath(p) == want {
			return true
		}
	}
	return false
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func firstLine(b []byte) string {
	for i, c := range b {
		if c == '\n' {
			return string(b[:i])
		}
	}
	return string(b)
}

// Diff is an attempt's unified diff against origin/<base>. While the attempt's worktree is on
// disk it is the worktree's tracked files, work not yet committed included; once the worktree is
// gone it is the branch's commits since it left the base.
func (g GitWorktrees) Diff(ctx context.Context, ticket api.TicketID, attempt int, branch, base string) (string, error) {
	if _, err := brief.Render(api.Brief{Ticket: ticket, Attempt: attempt, Repo: g.Repo, Text: "diff", Branch: branch, Base: base}); err != nil {
		return "", err // refs and ticket are checked there
	}
	args := []string{"-C", g.Repo, "diff", "--no-color", "--no-ext-diff", "origin/" + base + "..." + branch, "--"}
	if dir := g.Dir(ticket, attempt); g.registered(ctx, dir) {
		args = []string{"-C", dir, "diff", "--no-color", "--no-ext-diff", "origin/" + base, "--"}
	}
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return "", fmt.Errorf("local: git diff: %w", err)
	}
	return string(out), nil
}
