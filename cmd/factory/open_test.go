package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/store"
)

// openFixture records a session for ticket 7 on dispatcher d in a fresh checkout and makes its
// worktree. It returns the worktree path.
func openFixture(t *testing.T, d string) string {
	t.Helper()
	repo := t.TempDir()
	t.Chdir(repo)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []int{1, 2} {
		if err := st.PutSession(context.Background(), api.Session{Key: "k", ID: "k", Ticket: "7", Attempt: a, Dispatcher: d}); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	dir := filepath.Join(repo, ".factory", "worktrees", "factory-7-a2")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeT3 writes an executable named name into a new PATH dir; it writes its working directory to out.
func fakeT3(t *testing.T, path, name, out string) {
	t.Helper()
	script := "#!/bin/sh\npwd > '" + out + "'\necho " + name + " >> '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(path, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestOpenPrintsLatestWorktree(t *testing.T) {
	dir := openFixture(t, "local")
	out, _, err := runCLI(t, "open", "7")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != dir {
		t.Errorf("open printed %q, want %q", out, dir)
	}
}

// TestOpenT3StartsT3codeInWorktree runs a fake t3code from PATH and checks it started in the
// worktree of the latest attempt, and that t3code wins over the npm `t3` name.
func TestOpenT3StartsT3codeInWorktree(t *testing.T) {
	dir := openFixture(t, "k8s")
	bin, got := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	fakeT3(t, bin, "t3", got)
	fakeT3(t, bin, "t3code", got)
	t.Setenv("PATH", bin)
	out, _, err := runCLI(t, "open", "7", "--t3")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "opening "+dir+" in t3code") {
		t.Errorf("stdout %q", out)
	}
	raw, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("t3code did not run: %v", err)
	}
	real, _ := filepath.EvalSymlinks(dir)
	if lines := strings.Fields(string(raw)); len(lines) != 2 || (lines[0] != dir && lines[0] != real) || lines[1] != "t3code" {
		t.Errorf("t3code ran as %q, want t3code in %s", raw, dir)
	}
}

func TestOpenT3FallsBackToT3(t *testing.T) {
	openFixture(t, "local")
	bin, got := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	fakeT3(t, bin, "t3", got)
	t.Setenv("PATH", bin)
	if _, _, err := runCLI(t, "open", "7", "--t3"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(got); !strings.Contains(string(raw), "t3") {
		t.Errorf("t3 did not run: %q", raw)
	}
}

func TestOpenT3NotInstalledNamesWorktree(t *testing.T) {
	dir := openFixture(t, "local")
	t.Setenv("PATH", t.TempDir())
	_, _, err := runCLI(t, "open", "7", "--t3")
	if err == nil || !strings.Contains(err.Error(), "t3code is not installed") || !strings.Contains(err.Error(), dir) {
		t.Errorf("err = %v, want not installed and the worktree path", err)
	}
}

func TestOpenRefusesRunsWithoutLocalWorktree(t *testing.T) {
	openFixture(t, "routines")
	if _, _, err := runCLI(t, "open", "7"); err == nil || !strings.Contains(err.Error(), "no local worktree") {
		t.Errorf("err = %v", err)
	}
	if _, _, err := runCLI(t, "open", "8"); err == nil || !strings.Contains(err.Error(), "not recorded") {
		t.Errorf("unknown ticket: err = %v", err)
	}
}
