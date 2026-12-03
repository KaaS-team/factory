package queue

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/KaaS-team/factory/internal/merge"
)

// sim is a fake repository: a stacked prefix is green unless it holds a broken change.
type sim struct {
	mu     sync.Mutex
	broken map[string]bool
	tested [][]string
	landed [][]string
	fixes  []Fix
}

func (s *sim) Test(_ context.Context, ids []string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tested = append(s.tested, slices.Clone(ids))
	return !slices.ContainsFunc(ids, func(id string) bool { return s.broken[id] }), nil
}

func (s *sim) Land(_ context.Context, ids []string) (string, error) {
	s.landed = append(s.landed, slices.Clone(ids))
	return "m-" + strings.Join(ids, "+"), nil
}

func (s *sim) FileFix(_ context.Context, f Fix) error {
	s.fixes = append(s.fixes, f)
	return nil
}

func queueOf(mode merge.Mode, auto merge.Autopilot, s *sim) *Queue {
	p := merge.Policy{Mode: mode, Autopilot: auto, Threshold: 0.7, Limits: merge.Limits{MaxFiles: 10, MaxLines: 400, Denied: []string{".github/workflows/**"}}}
	return &Queue{Policy: p, Test: s, Land: s, Tickets: s}
}

func items(ids ...string) []Item {
	var out []Item
	for _, id := range ids {
		out = append(out, Item{Branch: "cloud/" + id, Change: merge.Change{ID: id, Files: []string{id + ".go"}, Lines: 10, Confidence: 0.9, CI: merge.CIGreen, Approved: true}})
	}
	return out
}

func TestSimOffTouchesNothing(t *testing.T) {
	s := &sim{}
	r, err := queueOf(merge.ModeOff, merge.AutopilotDev, s).Run(context.Background(), items("a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.tested)+len(s.landed)+len(s.fixes) != 0 || len(r.Landed) != 0 {
		t.Fatalf("off mode acted: tested %v landed %v fixes %v", s.tested, s.landed, s.fixes)
	}
	if r.Decisions["a"].Action != merge.Hold {
		t.Fatalf("decision %v, want hold", r.Decisions["a"])
	}
}

func TestSimTrialTestsButLandsNothing(t *testing.T) {
	s := &sim{broken: map[string]bool{"c": true}}
	r, err := queueOf(merge.ModeTrial, merge.AutopilotDev, s).Run(context.Background(), items("a", "b", "c", "d"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.tested) != 4 {
		t.Fatalf("trial ran %d prefixes, want 4: %v", len(s.tested), s.tested)
	}
	if len(s.landed) != 0 || len(s.fixes) != 0 {
		t.Fatalf("trial changed the world: landed %v fixes %v", s.landed, s.fixes)
	}
	if !slices.Equal(r.WouldLand, []string{"a", "b"}) || !slices.Equal(r.Ejected, []string{"c"}) {
		t.Fatalf("would land %v eject %v, want [a b] and [c]", r.WouldLand, r.Ejected)
	}
}

func TestSimConfidentLandsLongestGreenPrefix(t *testing.T) {
	s := &sim{broken: map[string]bool{"c": true}}
	in := items("a", "b", "c", "d")
	in[3].Change.Confidence = 0.5
	r, err := queueOf(merge.ModeConfident, merge.AutopilotDev, s).Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	// d is under the threshold, so the batch is a, b, c and all three prefixes run in one round.
	want := [][]string{{"a"}, {"a", "b"}, {"a", "b", "c"}}
	if !slices.EqualFunc(r.Tested, want, slices.Equal) {
		t.Fatalf("tested %v, want %v", r.Tested, want)
	}
	if len(s.landed) != 1 || !slices.Equal(s.landed[0], []string{"a", "b"}) || r.LandedSHA != "m-a+b" {
		t.Fatalf("landed %v (%s), want one landing of [a b]", s.landed, r.LandedSHA)
	}
	if len(s.fixes) != 1 || s.fixes[0].ChangeID != "c" || s.fixes[0].Branch != "cloud/c" {
		t.Fatalf("fixes %v, want one for c on cloud/c", s.fixes)
	}
	if r.Decisions["d"].Action != merge.Hold {
		t.Fatalf("d decision %v, want hold", r.Decisions["d"])
	}
}

func TestSimGreenPastARedPrefixDoesNotLand(t *testing.T) {
	s := &sim{broken: map[string]bool{"a": true}}
	r, err := queueOf(merge.ModeConfident, merge.AutopilotDev, s).Run(context.Background(), items("a", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.landed) != 0 || !slices.Equal(r.Ejected, []string{"a"}) {
		t.Fatalf("landed %v ejected %v, want nothing landed and a ejected", s.landed, r.Ejected)
	}
}

func TestSimAutopilotModes(t *testing.T) {
	in := items("a", "b", "c")
	in[0].Change.CI = merge.CIPending
	in[1].Change.Approved = false
	for auto, want := range map[merge.Autopilot][]string{
		merge.AutopilotDev:   {"a", "b", "c"},
		merge.AutopilotStage: {"b", "c"},
		merge.AutopilotProd:  {"c"},
	} {
		s := &sim{}
		r, err := queueOf(merge.ModeConfident, auto, s).Run(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(r.Landed, want) {
			t.Errorf("%s landed %v, want %v", auto, r.Landed, want)
		}
	}
}

func TestSimRedCIFilesFixOnSameBranch(t *testing.T) {
	s := &sim{}
	in := items("a", "b")
	in[1].Change.CI = merge.CIRed
	r, err := queueOf(merge.ModeConfident, merge.AutopilotStage, s).Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.fixes) != 1 || s.fixes[0] != (Fix{ChangeID: "b", Branch: "cloud/b", Reason: "CI is red"}) {
		t.Fatalf("fixes %v, want one on cloud/b", s.fixes)
	}
	if !slices.Equal(r.Landed, []string{"a"}) {
		t.Fatalf("landed %v, want [a]", r.Landed)
	}
}

func TestSimLimitsRejectWithoutTicket(t *testing.T) {
	s := &sim{}
	in := items("a", "b")
	in[0].Change.Files = []string{".github/workflows/go.yml"}
	r, err := queueOf(merge.ModeConfident, merge.AutopilotDev, s).Run(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if r.Decisions["a"].Action != merge.Reject || len(s.fixes) != 0 || !slices.Equal(r.Landed, []string{"b"}) {
		t.Fatalf("decision %v fixes %v landed %v", r.Decisions["a"], s.fixes, r.Landed)
	}
}

func TestSimMaxBatch(t *testing.T) {
	s := &sim{}
	q := queueOf(merge.ModeConfident, merge.AutopilotDev, s)
	q.MaxBatch = 2
	r, err := q.Run(context.Background(), items("a", "b", "c"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Landed, []string{"a", "b"}) || len(s.tested) != 2 {
		t.Fatalf("landed %v after %d tests, want [a b] after 2", r.Landed, len(s.tested))
	}
}
