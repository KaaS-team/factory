// Package docs holds tests that keep README.md true to the command tree.
package docs

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestReadmeListsEveryCommand fails when a top-level command in docs/cli-reference.md is missing from
// the README command list.
func TestReadmeListsEveryCommand(t *testing.T) {
	readme := read(t, "../README.md")
	skip := map[string]bool{"help": true, "completion": true, "docs": true}
	for _, m := range regexp.MustCompile(`(?m)^## factory ([a-z0-9-]+)$`).FindAllStringSubmatch(read(t, "cli-reference.md"), -1) {
		if skip[m[1]] {
			continue
		}
		if !strings.Contains(readme, "`"+m[1]+"`") {
			t.Errorf("README.md does not list the command %q", m[1])
		}
	}
}

// TestReadmeTableNamesRealCommands fails when the README command table names a command that is not
// a top-level command in docs/cli-reference.md, which a test keeps equal to `factory --help`.
func TestReadmeTableNamesRealCommands(t *testing.T) {
	_, table, ok := strings.Cut(read(t, "../README.md"), "### Command list")
	if !ok {
		t.Fatal("README.md has no Command list table")
	}
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^## factory ([a-z0-9-]+)$`).FindAllStringSubmatch(read(t, "cli-reference.md"), -1) {
		known[m[1]] = true
	}
	n := 0
	started := false
	for _, line := range strings.Split(table, "\n") {
		if !strings.HasPrefix(line, "|") {
			if started {
				break // the first line after the table ends it
			}
			continue
		}
		started = true
		if strings.HasPrefix(line, "| Group") || strings.HasPrefix(line, "|---") {
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 3 {
			continue
		}
		for _, m := range regexp.MustCompile("`([a-z0-9-]+)`").FindAllStringSubmatch(cells[2], -1) {
			n++
			if !known[m[1]] {
				t.Errorf("README.md lists %q, which is not a factory command", m[1])
			}
		}
	}
	if n == 0 {
		t.Error("README.md command table lists no commands")
	}
}

// TestReadmeShape fails on a long README, a missing install route, or the go install route that does not work.
func TestReadmeShape(t *testing.T) {
	readme := read(t, "../README.md")
	if n := strings.Count(readme, "\n"); n >= 150 {
		t.Errorf("README.md has %d lines; keep it under 150", n)
	}
	for _, want := range []string{"brew install", "install.sh | sh", "go build -o factory ./cmd/factory"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md is missing the install route %q", want)
		}
	}
	// go.mod has no /v9 suffix, so `go install ...@latest` resolves to an old v6 tag, not this line.
	for _, doc := range []string{"../README.md", "install.md"} {
		if strings.Contains(read(t, doc), "go install github.com/KaaS-team/factory/cmd/factory@") {
			t.Errorf("%s offers go install, which cannot resolve the v9 tags", doc)
		}
	}
}

// oldName is the repo name before the rename, split so this file does not match itself.
var oldName = "KaaS-" + "factory"

// TestNoOldRepoName fails when a tracked file other than CHANGELOG.md (which records the rename)
// still names the old repo.
func TestNoOldRepoName(t *testing.T) {
	out, err := exec.Command("git", "-C", "..", "grep", "-l", "-I", "-F", oldName).Output()
	if err != nil && len(out) == 0 {
		return // git grep exits 1 when nothing matches
	}
	for _, f := range strings.Fields(string(out)) {
		if f != "CHANGELOG.md" {
			t.Errorf("%s names the old repo %s; it is KaaS-team/factory", f, oldName)
		}
	}
}

// TestBrandBlock fails when the README or the README template loses its "Built by KaaS" block, the
// public-repo table is empty, or the repo has no security policy (#210).
func TestBrandBlock(t *testing.T) {
	for _, p := range []string{"../README.md", "brand.md"} {
		if s := read(t, p); !strings.Contains(s, "Built by [KaaS](https://kaas.team)") || !strings.Contains(s, "https://kaas.team") {
			t.Errorf("%s lacks the Built by KaaS block", p)
		}
	}
	if !regexp.MustCompile(`(?m)^\| kaas-team/\S+ \| \S`).MatchString(read(t, "brand.md")) {
		t.Error("docs/brand.md lists no public repo with a description")
	}
	if !strings.Contains(read(t, "../SECURITY.md"), "## Reporting") {
		t.Error("SECURITY.md has no Reporting section")
	}
}
