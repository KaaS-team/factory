package schedule

import (
	"slices"
	"testing"
	"time"
)

func TestFolders(t *testing.T) {
	body := "Owns:\n- `internal/merge/`\n- `internal/queue/watch.go`\n- `.github/workflows/**`\n" +
		"Not a path: `just check`, `go.mod`, `https://x.io/a`, `ci/pending-workflows/<name>.yml`\n- `internal/merge` again"
	want := []string{"internal/merge", "internal/queue", ".github/workflows"}
	if got := Folders(body); !slices.Equal(got, want) {
		t.Fatalf("Folders = %q, want %q", got, want)
	}
}

func TestOverlap(t *testing.T) {
	for _, tc := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"internal/merge"}, []string{"internal/merge"}, true},
		{[]string{"internal"}, []string{"internal/merge"}, true},
		{[]string{"internal/merge"}, []string{"internal/mergeq"}, false},
		{[]string{"docs"}, []string{"internal/queue", "docs/roadmap"}, true},
		{nil, []string{"docs"}, false},
	} {
		if got := Overlap(tc.a, tc.b); got != tc.want {
			t.Errorf("Overlap(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestOverlappingTicketsRunOldestFirst(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	tk := func(id string, h int, body string) Ticket {
		return Ticket{ID: id, Created: t0.Add(time.Duration(h) * time.Hour), Body: body}
	}
	// Listed newest first on purpose: the order must come from Created, not from the slice.
	tickets := []Ticket{
		tk("d", 3, "Owns `internal/merge/limits.go`"),
		tk("c", 2, "Owns `docs/`"),
		tk("b", 1, "Owns `internal/`"),
		tk("a", 0, "Owns `internal/merge/`"),
	}
	blockers := Blockers(tickets)
	if !slices.Equal(blockers["b"], []string{"a"}) || !slices.Equal(blockers["d"], []string{"a", "b"}) || len(blockers["c"])+len(blockers["a"]) != 0 {
		t.Fatalf("blockers = %v", blockers)
	}
	ids := func(ts []Ticket) []string {
		var out []string
		for _, t := range ts {
			out = append(out, t.ID)
		}
		return out
	}
	steps := []struct {
		done, running []string
		want          []string
	}{
		{nil, nil, []string{"a", "c"}},
		{nil, []string{"a", "c"}, nil},
		{[]string{"a"}, []string{"c"}, []string{"b"}},
		{[]string{"a", "b"}, nil, []string{"c", "d"}},
		{[]string{"a", "b", "c", "d"}, nil, nil},
	}
	set := func(ids []string) map[string]bool {
		m := map[string]bool{}
		for _, id := range ids {
			m[id] = true
		}
		return m
	}
	for i, s := range steps {
		if got := ids(Ready(tickets, set(s.done), set(s.running))); !slices.Equal(got, s.want) {
			t.Errorf("step %d: Ready = %v, want %v", i, got, s.want)
		}
	}
}

func TestSameTimeBreaksOnID(t *testing.T) {
	t0 := time.Now()
	tickets := []Ticket{{ID: "y", Created: t0, Body: "`a/b`"}, {ID: "x", Created: t0, Body: "`a/b`"}}
	if got := Blockers(tickets); !slices.Equal(got["y"], []string{"x"}) || len(got["x"]) != 0 {
		t.Fatalf("blockers = %v, want y after x", got)
	}
}
