// Package integrations holds one manifest.json per integration and the test that keeps each one
// pointing at Go code that exists.
package integrations

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// manifest is the shape of integrations/<name>/manifest.json. Unknown fields fail the test, so a
// stale key such as the TypeScript-era "module" cannot come back unnoticed.
type manifest struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	ConfigKind string   `json:"configKind"`
	Summary    string   `json:"summary"`
	Env        []string `json:"env"`
	Enable     string   `json:"enable"`
	Entry      string   `json:"entry"`
	Contract   string   `json:"contract"`
	Default    bool     `json:"default"`
}

var kinds = map[string]bool{"tracker": true, "runtime": true, "agent": true, "intake": true, "notifier": true}

// root is the repository root, relative to this package directory.
const root = ".."

func load(path string) (manifest, error) {
	var m manifest
	b, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return m, dec.Decode(&m)
}

// checkEntry returns why entry is not a Go package directory with non-test code, or "".
func checkEntry(entry string) string {
	if entry == "" {
		return "entry is empty"
	}
	ents, err := os.ReadDir(filepath.Join(root, entry))
	if err != nil {
		return "entry " + entry + " does not exist"
	}
	for _, e := range ents {
		if n := e.Name(); !e.IsDir() && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			return ""
		}
	}
	return "entry " + entry + " holds no non-test Go file"
}

// checkContract returns why contract is not an existing Go test file inside entry, or "".
func checkContract(entry, contract string) string {
	if !strings.HasSuffix(contract, "_test.go") {
		return "contract " + contract + " is not a Go test file"
	}
	if filepath.Dir(contract) != entry {
		return "contract " + contract + " is not in entry " + entry
	}
	if _, err := os.Stat(filepath.Join(root, contract)); err != nil {
		return "contract " + contract + " does not exist"
	}
	return ""
}

// TestEveryManifestNamesGoCodeThatExists walks every integrations/*/manifest.json and fails when a
// path it names does not exist, so a manifest cannot outlive the code it describes.
func TestEveryManifestNamesGoCodeThatExists(t *testing.T) {
	paths, err := filepath.Glob("*/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no integrations/*/manifest.json found")
	}
	for _, p := range paths {
		m, err := load(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if dir := filepath.Dir(p); m.Name != dir {
			t.Errorf("%s: name %q, want the directory name %q", p, m.Name, dir)
		}
		if !kinds[m.Kind] {
			t.Errorf("%s: unknown kind %q", p, m.Kind)
		}
		if m.Summary == "" || m.Enable == "" {
			t.Errorf("%s: summary and enable must be set", p)
		}
		if why := checkEntry(m.Entry); why != "" {
			t.Errorf("%s: %s", p, why)
		} else if why := checkContract(m.Entry, m.Contract); why != "" {
			t.Errorf("%s: %s", p, why)
		}
	}
}

// TestEveryIntegrationDirHasAManifest fails on an integrations/ directory with no manifest.json,
// which the walk above would skip.
func TestEveryIntegrationDirHasAManifest(t *testing.T) {
	ents, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(e.Name(), "manifest.json")); err != nil {
			t.Errorf("integrations/%s has no manifest.json", e.Name())
		}
	}
}

// TestChecksRejectBrokenPaths proves the checks catch a missing entry, a test-only entry and a
// missing contract, using real repo paths.
func TestChecksRejectBrokenPaths(t *testing.T) {
	if checkEntry("internal/tracker/nosuch") == "" {
		t.Error("checkEntry accepted a missing directory")
	}
	if checkEntry("internal/e2e/enterprise") == "" {
		t.Error("checkEntry accepted a directory with only test files")
	}
	if checkEntry("internal/a2a") != "" {
		t.Error("checkEntry rejected internal/a2a")
	}
	if checkContract("internal/a2a", "internal/a2a/nosuch_test.go") == "" {
		t.Error("checkContract accepted a missing file")
	}
	if checkContract("internal/a2a", "internal/a2a/a2a.go") == "" {
		t.Error("checkContract accepted a non-test file")
	}
	if checkContract("internal/a2a", "internal/audit/audit_test.go") == "" {
		t.Error("checkContract accepted a test outside the entry")
	}
}
