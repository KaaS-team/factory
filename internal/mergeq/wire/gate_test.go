package wire_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/KaaS-team/factory/internal/gitx"
	"github.com/KaaS-team/factory/internal/mergeq/wire"
)

// The speculative probe runs gates at once on one clone. Each adds and removes its own worktree,
// and git reads every worktree's admin dir while doing so, so an unserialised add sees another's
// half-written .git/worktrees/<name> and fails (issue #767: "failed to read .../commondir").
func TestGatesRunConcurrentlyOnOneClone(t *testing.T) {
	root := t.TempDir()
	_, clone, heads := seedRepo(t, root)
	installGate(t, root)
	g := wire.Gate{G: gitx.New(clone)}
	const n = 32
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = g.Run(context.Background(), heads[11])
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("gate %d: %v", i, err)
		}
	}
	if out := git(t, clone, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
		t.Errorf("worktrees left behind:\n%s", out)
	}
}
