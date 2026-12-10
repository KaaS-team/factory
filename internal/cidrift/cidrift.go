// Package cidrift compares the staged workflow copies in ci/ with the live ones in .github/workflows.
// Cloud sessions cannot push .github/workflows/**, so they stage the change in ci/ and a person copies it over.
package cidrift

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Kind says how a staged workflow differs from the live one.
type Kind string

const (
	// Differs means both files exist and their bytes differ: a staged change waiting for a person to land it.
	Differs Kind = "differs"
	// NotLive means the staged file has no live counterpart and no NewNote line.
	NotLive Kind = "not live"
	// New means the staged file has no live counterpart and carries the NewNote line.
	New Kind = "new"
	// Leftover means the staged file equals its live copy: it was moved live and the ci/ copy stayed behind.
	Leftover Kind = "left behind"
)

// NewNote is the line a staged workflow carries when it has no live counterpart on purpose.
const NewNote = "# cidrift: new"

// Drift is one staged workflow that the live tree does not match.
type Drift struct {
	Name string
	Kind Kind
	// Diff holds the changed lines, live first, for a Differs drift; it is nil for the other kinds.
	Diff []string
}

func (d Drift) String() string {
	switch d.Kind {
	case New:
		return fmt.Sprintf("ci/%s is new (no .github/workflows/%s yet)", d.Name, d.Name)
	case Leftover:
		return fmt.Sprintf("ci/%s is left behind: it matches .github/workflows/%s, delete it", d.Name, d.Name)
	case NotLive:
		return fmt.Sprintf("ci/%s not live: no .github/workflows/%s and no %q line", d.Name, d.Name, NewNote)
	}
	return fmt.Sprintf("ci/%s %s from .github/workflows/%s", d.Name, d.Kind, d.Name)
}

// Fails reports whether the drift breaks a rule: a staged file with no live copy and no NewNote, or a
// ci/ copy left behind after the move. A Differs or New drift is reported, not failed.
func (d Drift) Fails() bool { return d.Kind == NotLive || d.Kind == Leftover }

// Check returns each file in root/ci whose live copy under root/.github/workflows is missing, different or
// the same, sorted by name. A repo with no ci/ directory has no drift. Live files with no staged copy are not drift.
func Check(root string) ([]Drift, error) {
	staged, err := os.ReadDir(filepath.Join(root, "ci"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Drift
	for _, e := range staged {
		n := e.Name()
		if e.IsDir() || (!strings.HasSuffix(n, ".yml") && !strings.HasSuffix(n, ".yaml")) {
			continue
		}
		want, err := os.ReadFile(filepath.Join(root, "ci", n))
		if err != nil {
			return nil, err
		}
		got, err := os.ReadFile(filepath.Join(root, ".github", "workflows", n))
		switch {
		case os.IsNotExist(err) && hasNewNote(want):
			out = append(out, Drift{Name: n, Kind: New})
		case os.IsNotExist(err):
			out = append(out, Drift{Name: n, Kind: NotLive})
		case err != nil:
			return nil, err
		case bytes.Equal(want, got):
			out = append(out, Drift{Name: n, Kind: Leftover})
		default:
			out = append(out, Drift{Name: n, Kind: Differs, Diff: Diff(lines(got), lines(want))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func hasNewNote(b []byte) bool {
	for _, l := range lines(b) {
		if strings.TrimSpace(l) == NewNote {
			return true
		}
	}
	return false
}

func lines(b []byte) []string {
	s := strings.TrimSuffix(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// Diff returns the lines that turn a into b as zero-context unified hunks: an "@@ -l,n +l,n @@" header,
// then "-" for each line of a removed and "+" for each line of b added.
func Diff(a, b []string) []string {
	// lcs[i][j] is the length of the longest common subsequence of a[i:] and b[j:].
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out, del, add []string
	i, j, hi, hj := 0, 0, 0, 0
	flush := func() {
		if len(del)+len(add) > 0 {
			out = append(out, fmt.Sprintf("@@ -%s +%s @@", span(hi, len(del)), span(hj, len(add))))
			out = append(append(out, del...), add...)
		}
		del, add = nil, nil
	}
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			flush()
			i, j = i+1, j+1
		case j == len(b) || (i < len(a) && lcs[i+1][j] >= lcs[i][j+1]):
			if len(del)+len(add) == 0 {
				hi, hj = i, j
			}
			del = append(del, "-"+a[i])
			i++
		default:
			if len(del)+len(add) == 0 {
				hi, hj = i, j
			}
			add = append(add, "+"+b[j])
			j++
		}
	}
	flush()
	return out
}

// span formats a hunk range the way diff -U0 does: the line before the hunk when it is empty.
func span(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start)
	}
	return fmt.Sprintf("%d,%d", start+1, n)
}
