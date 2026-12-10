package cidrift

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheck(t *testing.T) {
	root := t.TempDir()
	write(t, root, "ci/same.yml", "a\n")
	write(t, root, ".github/workflows/same.yml", "a\n")
	write(t, root, "ci/changed.yml", "keep\nnew\n")
	write(t, root, ".github/workflows/changed.yml", "keep\nold\n")
	write(t, root, "ci/fresh.yaml", "x\n")
	write(t, root, "ci/noted.yml", "name: n\n  # cidrift: new\n")
	write(t, root, "ci/README.md", "not a workflow\n")
	write(t, root, ".github/workflows/unstaged.yml", "live only\n")
	got, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []Drift{
		{"changed.yml", Differs, []string{"@@ -2,1 +2,1 @@", "-old", "+new"}},
		{"fresh.yaml", NotLive, nil},
		{"noted.yml", New, nil},
		{"same.yml", Leftover, nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	fails := map[string]bool{"changed.yml": false, "fresh.yaml": true, "noted.yml": false, "same.yml": true}
	for _, d := range got {
		if d.Fails() != fails[d.Name] {
			t.Errorf("%s Fails = %v", d.Name, d.Fails())
		}
	}
	for i, s := range []string{
		"ci/changed.yml differs from .github/workflows/changed.yml",
		`ci/fresh.yaml not live: no .github/workflows/fresh.yaml and no "# cidrift: new" line`,
		"ci/noted.yml is new (no .github/workflows/noted.yml yet)",
		"ci/same.yml is left behind: it matches .github/workflows/same.yml, delete it",
	} {
		if got[i].String() != s {
			t.Errorf("String = %q, want %q", got[i], s)
		}
	}
}

func TestDiff(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want []string
	}{
		{"a b c", "a b c", nil},
		{"a b c", "a x c", []string{"@@ -2,1 +2,1 @@", "-b", "+x"}},
		{"a c", "a b c", []string{"@@ -1,0 +2,1 @@", "+b"}},
		{"a b c", "a c", []string{"@@ -2,1 +1,0 @@", "-b"}},
		{"a b c d", "x b c y z", []string{"@@ -1,1 +1,1 @@", "-a", "+x", "@@ -4,1 +4,2 @@", "-d", "+y", "+z"}},
		{"", "a", []string{"@@ -0,0 +1,1 @@", "+a"}},
	} {
		if got := Diff(strings.Fields(tc.a), strings.Fields(tc.b)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Diff(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestNoStagedDirIsClean(t *testing.T) {
	got, err := Check(t.TempDir())
	if err != nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestUnreadableStagedDirErrors(t *testing.T) {
	root := t.TempDir()
	write(t, root, "ci", "a file, not a directory")
	if _, err := Check(root); err == nil {
		t.Fatal("want an error when ci is not a directory")
	}
}

// The repo's own ci/ breaks no rule; tools/cidrift TestRepoPassesGateStep runs the gate step on it too.
func TestRepoBreaksNoRule(t *testing.T) {
	ds, err := Check(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range ds {
		if d.Fails() {
			t.Errorf("%s", d)
		}
	}
}
