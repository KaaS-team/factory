// Package mutation proves the verify gate catches a deviation. It takes a finished sample build (a
// small Go module, the ticket it was built from and its build report), applies deliberate mutations,
// gathers the verify gate's evidence by running the module's tests, and asserts proof.Check rejects
// every mutant with a named reason while the unmutated build passes.
package mutation

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/plan"
	"github.com/KaaS-team/factory/internal/proof"
)

// ticket is the planned issue the sample build answers: its acceptance lines are the goal and its
// Files section is the plan's scope.
const ticket = plan.Marker + `
## Acceptance

- AC-1: Add returns the sum of its two arguments.
- AC-2: Sum returns the total of a slice.

## Files

- ` + "`calc/calc.go`" + `
- ` + "`calc/calc_test.go`" + `
`

// base is the module before the build: Add subtracts and Sum is a stub.
var base = map[string]string{
	"go.mod":    "module example.com/calc\n\ngo 1.21\n",
	"README.md": "# calc\n",
	"calc/calc.go": `package calc

// Add returns a combined with b.
func Add(a, b int) int { return a - b }

// Sum returns the total of xs.
func Sum(xs []int) int { return 0 }
`,
}

// build is the finished build: Add fixed, Sum added, each proved by a test.
var build = with(base, map[string]string{
	"calc/calc.go": `package calc

// Add returns a combined with b.
func Add(a, b int) int { return a + b }

// Sum returns the total of xs.
func Sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t = Add(t, x)
	}
	return t
}
`,
	"calc/calc_test.go": `package calc

import "testing"

func TestAdd(t *testing.T) {
	if got := Add(2, 3); got != 5 {
		t.Fatalf("Add(2, 3) = %d, want 5", got)
	}
}

func TestSum(t *testing.T) {
	if got := Sum([]int{1, 2, 3}); got != 6 {
		t.Fatalf("Sum = %d, want 6", got)
	}
}
`,
})

// report is the build report: every goal row ticked with its test, every checkpoint answered.
const report = `## Goal and checkpoints

- [x] AC-1: Add returns the sum of its two arguments. | test: TestAdd
- [x] AC-2: Sum returns the total of a slice. | test: TestSum
- [x] files-outside-plan: none
- [x] scope-beyond-acceptance: none
- [x] acceptance-reworded: none
- [x] test-seen-failing: TestAdd failed with Add(2, 3) = -1; TestSum failed with Sum = 0
- [x] cap-or-pin-raised: none
- [x] importers-of-changed-files: TestAdd, TestSum
`

// sample is one build the verify gate judges: its files and its build report.
type sample struct {
	files  map[string]string
	report string
}

// mutant is a deliberate deviation applied to the finished build, and the reason verify must give.
type mutant struct {
	name   string
	apply  func(sample) sample
	reason string
}

var mutants = []mutant{
	{"deleted assertion", editFile("calc/calc_test.go", `	if got := Add(2, 3); got != 5 {
		t.Fatalf("Add(2, 3) = %d, want 5", got)
	}
`, "	_ = Add(2, 3)\n"), "goal row AC-1 test TestAdd passes with the change reverted"},
	{"changed expected value", editFile("calc/calc_test.go", "got != 6", "got != 7"), "the gate is not green"},
	{"unrelated file edit", editFile("README.md", "# calc\n", "# calc\n\nNow with Sum.\n"), "the build changed README.md, which the plan does not list"},
	{"skipped checkpoint", func(s sample) sample {
		s.report = strings.Replace(s.report, "- [x] cap-or-pin-raised: none\n", "", 1)
		return s
	}, "checkpoint cap-or-pin-raised is unanswered"},
}

func TestUnmutatedBuildPasses(t *testing.T) {
	if r := verify(t, sample{build, report}); !r.OK {
		t.Fatalf("the finished build is rejected: %s", r.Reason)
	}
}

func TestVerifyRejectsEveryMutant(t *testing.T) {
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			t.Parallel()
			s := m.apply(sample{maps.Clone(build), report})
			r := verify(t, s)
			if r.OK {
				t.Fatalf("mutant survived: verify passed the build with %s", m.name)
			}
			if !strings.Contains(r.Reason, m.reason) {
				t.Fatalf("rejected for %q, want a reason naming %q", r.Reason, m.reason)
			}
		})
	}
}

// verify gathers the evidence the verify gate checks, by executing the sample, and returns its
// verdict: the gate is the module's tests; the bite run reverts every non-test file to base and runs
// the tests again; the diff is every file that differs from base.
func verify(t *testing.T, s sample) proof.Result {
	t.Helper()
	body, err := plan.ParseBody(ticket)
	if err != nil {
		t.Fatal(err)
	}
	goal := plan.ParseGoal(ticket)
	green := !goTest(t, s.files, "")
	reverted := maps.Clone(s.files)
	for f := range s.files {
		if !strings.HasSuffix(f, "_test.go") {
			if b, ok := base[f]; ok {
				reverted[f] = b
			} else {
				delete(reverted, f)
			}
		}
	}
	var bitten []string
	for _, tests := range goal.Tests(s.report) {
		for _, name := range tests {
			if goTest(t, reverted, name) {
				bitten = append(bitten, name)
			}
		}
	}
	return proof.Check(proof.Evidence{
		GateKnown: true,
		GateGreen: green,
		Goal:      &goal,
		Report:    s.report,
		Planned:   body.Files(),
		Changed:   changed(s.files),
		BiteKnown: true,
		Bitten:    bitten,
	})
}

// goTest writes files to a fresh module and runs its tests, only the one named when run is set. It
// reports whether a test ran and failed. A module that does not build fails the harness instead: a
// compile error proves nothing about a test.
func goTest(t *testing.T, files map[string]string, run string) bool {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"test", "-count=1", "-v", "./..."}
	if run != "" {
		args = append(args, "-run", "^"+run+"$")
	}
	c := exec.Command("go", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off", "GOTOOLCHAIN=local")
	out, err := c.CombinedOutput()
	failed := strings.Contains(string(out), "--- FAIL: ")
	if err != nil && !failed {
		t.Fatalf("go %s did not run the tests: %v\n%s", strings.Join(args, " "), err, out)
	}
	return failed
}

// changed lists every file the sample adds, edits or deletes against base.
func changed(files map[string]string) []string {
	var out []string
	for f, text := range files {
		if b, ok := base[f]; !ok || b != text {
			out = append(out, f)
		}
	}
	for f := range base {
		if _, ok := files[f]; !ok {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// editFile returns a mutation that replaces old with new once in file, and fails loudly at use if
// old is not there, so a fixture edit cannot leave a mutant identical to the build.
func editFile(file, old, new string) func(sample) sample {
	return func(s sample) sample {
		if !strings.Contains(s.files[file], old) {
			panic("mutation: " + file + " does not contain " + old)
		}
		s.files[file] = strings.Replace(s.files[file], old, new, 1)
		return s
	}
}

// with returns a copy of m with over applied.
func with(m, over map[string]string) map[string]string {
	out := maps.Clone(m)
	maps.Copy(out, over)
	return out
}
