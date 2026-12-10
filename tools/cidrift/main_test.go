package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// gateArgs returns the arguments the gate's cidrift step passes, read from gate.sh and the justfile,
// so a test of them is a test of the step the gate runs. The two must agree.
func gateArgs(t *testing.T) []string {
	t.Helper()
	read := func(name string, re *regexp.Regexp) string {
		b, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		m := re.FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s: no cidrift step matching %s", name, re)
		}
		return strings.TrimSpace(string(m[1]))
	}
	sh := read("gate.sh", regexp.MustCompile(`(?m)^step_cidrift\(\) \{ go run \./tools/cidrift(.*); \}$`))
	just := read("justfile", regexp.MustCompile(`(?m)^cidrift:\n\s+go run \./tools/cidrift(.*)$`))
	if sh != just {
		t.Fatalf("gate.sh runs cidrift with %q, the justfile with %q", sh, just)
	}
	return strings.Fields(sh)
}

func TestRun(t *testing.T) {
	root := tree(t, map[string]string{"ci/ci.yml": "a\nnew\n", ".github/workflows/ci.yml": "a\nold\n"})
	for _, tc := range []struct {
		args []string
		code int
	}{{nil, 0}, {[]string{"-strict"}, 0}, {[]string{"-nope"}, 2}} {
		var out bytes.Buffer
		if got := run(tc.args, root, &out, &out); got != tc.code {
			t.Errorf("run(%v) = %d, want %d", tc.args, got, tc.code)
		}
		if tc.code != 2 && !strings.Contains(out.String(), "drift: ci/ci.yml differs from .github/workflows/ci.yml\n  @@ -2,1 +2,1 @@\n  -old\n  +new\n") {
			t.Errorf("run(%v) output lacks the drift and diff lines:\n%s", tc.args, &out)
		}
	}
	if got := run(nil, t.TempDir(), os.Stdout, os.Stderr); got != 0 {
		t.Errorf("clean root = %d", got)
	}
}

// Each rule the gate step enforces, with a tree that passes it and one that fails it.
func TestGateStep(t *testing.T) {
	args := gateArgs(t)
	for _, tc := range []struct {
		name  string
		files map[string]string
		code  int
		says  string
	}{
		{"staged change waiting", map[string]string{"ci/ci.yml": "new\n", ".github/workflows/ci.yml": "old\n"}, 0, "differs"},
		{"new with note", map[string]string{"ci/apply.yml": "# cidrift: new\nname: apply\n"}, 0, "is new"},
		{"new without note", map[string]string{"ci/apply.yml": "name: apply\n"}, 1, "not live"},
		{"moved and removed", map[string]string{".github/workflows/ci.yml": "x\n"}, 0, "match"},
		{"moved and left behind", map[string]string{"ci/ci.yml": "x\n", ".github/workflows/ci.yml": "x\n"}, 1, "left behind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if got := run(args, tree(t, tc.files), &out, &out); got != tc.code {
				t.Fatalf("gate step %v = %d, want %d:\n%s", args, got, tc.code, &out)
			}
			if !strings.Contains(out.String(), tc.says) {
				t.Fatalf("output lacks %q:\n%s", tc.says, &out)
			}
		})
	}
}

// The repo's own ci/ must pass the gate step.
func TestRepoPassesGateStep(t *testing.T) {
	var out bytes.Buffer
	if got := run(gateArgs(t), filepath.Join("..", ".."), &out, &out); got != 0 {
		t.Fatalf("gate step on the repo = %d:\n%s", got, &out)
	}
}
