package apply

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/scan"
)

func TestApplyWritesACleanProposal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "old.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := Proposal{Task: "T1", Changes: []scan.Change{
		{Path: "internal/x/x.go", Content: "package x\n"},
		{Path: "old.txt", Delete: true},
		{Path: "gone.txt", Delete: true},
	}}
	if err := Apply(dir, p); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "internal/x/x.go")); err != nil || string(b) != "package x\n" {
		t.Fatalf("x.go = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old.txt not removed: %v", err)
	}
}

func TestApplyRefusesACIEditAndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	p := Proposal{Task: "T2", Changes: []scan.Change{
		{Path: "main.go", Content: "package main\n"},
		{Path: ".github/workflows/release.yml", Content: "on: push\n"},
	}}
	err := Apply(dir, p)
	var r *Refused
	if !errors.As(err, &r) || len(r.Findings) != 1 || r.Findings[0].Kind != scan.CIEdit {
		t.Fatalf("err = %v, want one ci-edit refusal", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("refused proposal wrote %d entries", len(entries))
	}
}

func TestApplyStaysInsideTheCheckout(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip("no symlinks:", err)
	}
	err := Apply(dir, Proposal{Task: "T3", Changes: []scan.Change{{Path: "link/x.txt", Content: "x"}}})
	if err == nil {
		t.Fatal("write through a symlink out of the checkout succeeded")
	}
	if _, err := os.Stat(filepath.Join(outside, "x.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file escaped the checkout: %v", err)
	}
}

func TestApplyRejectsABadAllowlist(t *testing.T) {
	err := Apply(t.TempDir(), Proposal{Task: "T4", Egress: []string{"0.0.0.0/0"}, Changes: []scan.Change{{Path: "a", Content: "x"}}})
	var r *Refused
	if err == nil || errors.As(err, &r) {
		t.Fatalf("err = %v, want an allowlist error", err)
	}
}

func TestLoad(t *testing.T) {
	good := `{"task":"T1","egress":["api.github.com"],"changes":[{"path":"a.go","content":"package a"}]}`
	if p, err := Load(strings.NewReader(good)); err != nil || p.Task != "T1" || len(p.Changes) != 1 {
		t.Fatalf("Load good = %+v, %v", p, err)
	}
	for name, in := range map[string]string{
		"unknown field": `{"task":"T1","approved":true,"changes":[{"path":"a"}]}`,
		"trailing":      good + `{"task":"T2"}`,
		"no changes":    `{"task":"T1","changes":[]}`,
		"no task":       `{"changes":[{"path":"a"}]}`,
		"oversize":      `{"task":"T1","changes":[{"path":"a","content":"` + strings.Repeat("x", MaxProposal) + `"}]}`,
	} {
		if _, err := Load(strings.NewReader(in)); err == nil {
			t.Errorf("%s: Load accepted it", name)
		}
	}
}
