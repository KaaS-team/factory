package config_test

import (
	"testing"

	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/initwiz"
)

// TestFreshInitWritesLocal: every tier of `factory init`, with no dispatcher answered, writes a
// config that loads as dispatcher local, and so does a config that sets nothing.
func TestFreshInitWritesLocal(t *testing.T) {
	empty, err := config.Load(config.Sources{})
	if err != nil {
		t.Fatal(err)
	}
	if empty.Config.Dispatcher != "local" {
		t.Errorf("builtin dispatcher = %q, want local", empty.Config.Dispatcher)
	}
	for _, tier := range initwiz.Tiers() {
		b, err := initwiz.Render(initwiz.Answers{Tier: tier, Tracker: "github"})
		if err != nil {
			t.Fatal(err)
		}
		l, err := config.Load(config.Sources{Repo: config.Source{Name: "factory.yaml", Data: b}})
		if err != nil {
			t.Fatal(err)
		}
		if l.Config.Dispatcher != "local" {
			t.Errorf("tier %s writes dispatcher %q, want local", tier, l.Config.Dispatcher)
		}
	}
}

// TestExistingClaudeCloudConfigIsKeptWithANote: a config that names claude-cloud still resolves to
// it, and only that dispatcher gets the one-line note.
func TestExistingClaudeCloudConfigIsKeptWithANote(t *testing.T) {
	l, err := config.Load(config.Sources{Repo: config.Source{Name: "factory.yaml", Data: []byte("dispatcher: claude-cloud\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if l.Config.Dispatcher != "claude-cloud" {
		t.Fatalf("dispatcher = %q, want claude-cloud kept", l.Config.Dispatcher)
	}
	if n := config.DispatcherNote("claude-cloud"); n == "" || len(n) > 160 {
		t.Errorf("note = %q, want one short line", n)
	}
	for _, d := range []string{"local", "fire"} {
		if n := config.DispatcherNote(d); n != "" {
			t.Errorf("note for %s = %q, want none", d, n)
		}
	}
}
