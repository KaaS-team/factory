package route

import (
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
)

func files(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "f" + string(rune('a'+i))
	}
	return out
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		name string
		t    api.Ticket
		want Size
	}{
		{"one file", api.Ticket{Files: files(1)}, Small},
		{"two files", api.Ticket{Files: files(SmallFiles)}, Small},
		{"three files", api.Ticket{Files: files(SmallFiles + 1)}, Medium},
		{"eight files", api.Ticket{Files: files(LargeFiles)}, Large},
		{"short body", api.Ticket{Body: "fix the typo"}, Small},
		{"long body", api.Ticket{Body: strings.Repeat("word ", LargeWords)}, Large},
		{"middle body", api.Ticket{Body: strings.Repeat("word ", SmallWords+1)}, Medium},
		{"files beat body", api.Ticket{Files: files(1), Body: strings.Repeat("word ", LargeWords)}, Small},
		{"label beats files", api.Ticket{Labels: []string{"bug", "Size:L"}, Files: files(1)}, Large},
		{"slash label", api.Ticket{Labels: []string{"size/small"}, Files: files(LargeFiles)}, Small},
	} {
		if got := Classify(tc.t); got != tc.want {
			t.Errorf("%s: Classify = %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestBriefRoutesBySize: small tickets get the cheaper model, large ones the strongest, medium and
// unknown agents keep the default, and a model already chosen is never replaced.
func TestBriefRoutesBySize(t *testing.T) {
	small, medium, large := api.Ticket{Files: files(1)}, api.Ticket{Files: files(4)}, api.Ticket{Files: files(LargeFiles)}
	for _, tc := range []struct {
		name string
		b    api.Brief
		t    api.Ticket
		want string
	}{
		{"small", api.Brief{}, small, "sonnet"},
		{"large", api.Brief{Agent: "claude"}, large, "opus"},
		{"medium", api.Brief{}, medium, ""},
		{"chosen", api.Brief{Model: "haiku"}, large, "haiku"},
		{"no table", api.Brief{Agent: "gemini"}, large, ""},
	} {
		if got := Brief(tc.b, tc.t).Model; got != tc.want {
			t.Errorf("%s: model = %q, want %q", tc.name, got, tc.want)
		}
	}
}
