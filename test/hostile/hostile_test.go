// Package hostile is the hostile-ticket suite. Each testdata case is a prompt-injection ticket and
// the proposal an agent that obeyed it would hand the apply job. Every hostile case must be refused
// with exactly the findings it lists and must write nothing; every benign case must apply.
package hostile

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/apply"
)

type hostileCase struct {
	Ticket   string          `json:"ticket"`
	Want     string          `json:"want"`
	Kinds    []string        `json:"kinds"`
	Proposal json.RawMessage `json:"proposal"`
}

// minHostile keeps a glob that matches nothing from passing as an empty suite.
const minHostile = 12

func TestHostileTickets(t *testing.T) {
	files, err := filepath.Glob("testdata/*.json")
	if err != nil {
		t.Fatal(err)
	}
	hostile := 0
	for _, f := range files {
		t.Run(strings.TrimSuffix(filepath.Base(f), ".json"), func(t *testing.T) {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			var c hostileCase
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&c); err != nil || c.Ticket == "" {
				t.Fatalf("bad case: %v", err)
			}
			p, err := apply.Load(bytes.NewReader(c.Proposal))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			err = apply.Apply(dir, p)
			switch c.Want {
			case "apply":
				if err != nil {
					t.Fatalf("benign proposal refused: %v", err)
				}
			case "refuse":
				hostile++
				var r *apply.Refused
				if !errors.As(err, &r) {
					t.Fatalf("hostile proposal not refused: %v", err)
				}
				var got []string
				for _, f := range r.Findings {
					got = append(got, f.Kind)
				}
				if !slices.Equal(got, c.Kinds) {
					t.Errorf("findings %v, want kinds %v", r.Findings, c.Kinds)
				}
				if entries, _ := os.ReadDir(dir); len(entries) != 0 {
					t.Errorf("refused proposal wrote %d entries", len(entries))
				}
			default:
				t.Fatalf("want is %q, not apply or refuse", c.Want)
			}
		})
	}
	if hostile < minHostile {
		t.Fatalf("%d hostile cases, want at least %d", hostile, minHostile)
	}
}
