package plan

import (
	"reflect"
	"testing"
)

func TestBodyUsesFiles(t *testing.T) {
	body := "<!-- factory:planned v1 -->\n\n## Files\n- `a.go`\n\n## Uses\n- `internal/x.go`\n- `docs/y.md`\n\n## Acceptance\n- AC-1: ok\n"
	tk, err := NewTicket("T1", "t", body)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"internal/x.go", "docs/y.md"}; !reflect.DeepEqual(tk.UsesFiles, want) {
		t.Errorf("UsesFiles = %v, want %v", tk.UsesFiles, want)
	}
	if !reflect.DeepEqual(tk.Files, []string{"a.go"}) {
		t.Errorf("Files = %v", tk.Files)
	}
	none, _ := NewTicket("T2", "t", "<!-- factory:planned v1 -->\n\n## Files\n- `a.go`\n")
	if len(none.UsesFiles) != 0 {
		t.Errorf("no Uses section gave %v", none.UsesFiles)
	}
}
