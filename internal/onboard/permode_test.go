package onboard_test

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/dispatch/shadow"
)

// branchingInner cuts factory/<ticket> in dir for every brief it is handed, as a real run would.
type branchingInner struct {
	api.Dispatcher
	t     *testing.T
	dir   string
	calls int
}

func (b *branchingInner) Name() string   { return "fake" }
func (b *branchingInner) Caps() api.Caps { return api.Caps{} }
func (b *branchingInner) Dispatch(_ context.Context, br api.Brief) (api.Session, error) {
	b.calls++
	git(b.t, b.dir, "branch", "factory/"+string(br.Ticket))
	return api.Session{Ticket: br.Ticket, Dispatcher: b.Name()}, nil
}

func load(t *testing.T, yaml string) config.Config {
	t.Helper()
	l, err := config.Load(config.Sources{Repo: config.Source{Name: config.RepoFileYAML, Data: []byte(yaml)}})
	if err != nil {
		t.Fatal(err)
	}
	return l.Config
}

func hasBranch(t *testing.T, dir, name string) bool {
	t.Helper()
	return exec.Command("git", "-C", dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+name).Run() == nil
}

// TestShadowModePerWorkflow loads a config that sets one workflow to observe, one to on and one to
// off, dispatches one ticket on each, and checks the branches the repo ends with. It then loads an
// old config with only `shadow: true` and proves every workflow observes: no branch at all.
func TestShadowModePerWorkflow(t *testing.T) {
	dir := repo(t)
	inner := &branchingInner{t: t, dir: dir}
	w := &memWriter{}
	cfg := load(t, "repo: acme/widgets\nworkflow: feature-to-pr\nshadow_modes:\n  feature-to-pr: observe\n  bugfix: on\n  docs: off\n")

	d := shadow.Wrap(inner, cfg, w)
	// An empty workflow is the default one, feature-to-pr, which observes.
	for _, b := range []api.Brief{{Ticket: "1", Workflow: "feature-to-pr"}, {Ticket: "2"}} {
		if _, err := d.Dispatch(t.Context(), b); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Dispatch(t.Context(), api.Brief{Ticket: "3", Workflow: "bugfix"}); err != nil {
		t.Fatal(err)
	}
	if hasBranch(t, dir, "factory/1") || hasBranch(t, dir, "factory/2") {
		t.Fatal("an observe workflow made a branch")
	}
	if !hasBranch(t, dir, "factory/3") {
		t.Fatal("the on workflow made no branch")
	}
	if _, err := d.Dispatch(t.Context(), api.Brief{Ticket: "4", Workflow: "docs"}); !errors.Is(err, shadow.ErrWorkflowOff) {
		t.Fatalf("off workflow: err = %v, want ErrWorkflowOff", err)
	}
	if hasBranch(t, dir, "factory/4") {
		t.Fatal("an off workflow made a branch")
	}
	if inner.calls != 1 || w.n != 2 {
		t.Fatalf("inner calls=%d records=%d, want 1 and 2", inner.calls, w.n)
	}

	// The migration: an old config with only `shadow: true` observes on every workflow, even one a
	// shadow_modes entry turns on.
	old := load(t, "repo: acme/widgets\nshadow: true\nshadow_modes:\n  bugfix: on\n")
	for _, wf := range []string{"", "feature-to-pr", "bugfix", "anything"} {
		if m := old.ShadowMode(wf); m != config.ShadowObserve {
			t.Fatalf("shadow: true, workflow %q: mode %q, want observe", wf, m)
		}
	}
	before := git(t, dir, "for-each-ref", "refs/heads")
	od := shadow.Wrap(inner, old, w)
	for _, wf := range []string{"feature-to-pr", "bugfix"} {
		if _, err := od.Dispatch(t.Context(), api.Brief{Ticket: api.TicketID("old-" + wf), Workflow: wf}); err != nil {
			t.Fatal(err)
		}
	}
	if after := git(t, dir, "for-each-ref", "refs/heads"); after != before {
		t.Fatalf("shadow: true made a branch:\nbefore %s\nafter  %s", before, after)
	}
	if inner.calls != 1 {
		t.Fatalf("shadow: true reached the inner dispatcher: calls=%d", inner.calls)
	}
}

// TestShadowModeRejectsUnknownValue: a shadow_modes value other than off, observe or on fails the load.
func TestShadowModeRejectsUnknownValue(t *testing.T) {
	_, err := config.Load(config.Sources{Repo: config.Source{Name: config.RepoFileYAML, Data: []byte("shadow_modes:\n  bugfix: maybe\n")}})
	if err == nil || !strings.Contains(err.Error(), "shadow_modes.bugfix") {
		t.Fatalf("err = %v, want a shadow_modes.bugfix error", err)
	}
}
