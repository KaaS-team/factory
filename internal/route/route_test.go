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

// TestResolveOrder: each routing step, and which one wins when several name a model. Size routing
// sends small tickets to the cheaper model and large ones to the strongest; config overrides it.
func TestResolveOrder(t *testing.T) {
	small, medium, large := api.Ticket{Files: files(1)}, api.Ticket{Files: files(4)}, api.Ticket{Files: files(LargeFiles)}
	bug := api.Ticket{Files: files(LargeFiles), Labels: []string{"P1", "Bug"}}
	cfg := Config{BySize: true, Models: map[string]string{
		"stage_verify": "m-verify", "fast": "m-fast", "kind_bug": "m-bug", "medium": "m-medium",
	}}
	for _, tc := range []struct {
		name string
		c    Config
		b    api.Brief
		t    api.Ticket
		want string
	}{
		{"default small", Config{BySize: true}, api.Brief{}, small, "sonnet"},
		{"default large", Config{BySize: true}, api.Brief{Agent: "claude"}, large, "opus"},
		{"default medium", Config{BySize: true}, api.Brief{}, medium, ""},
		{"no table", Config{BySize: true}, api.Brief{Agent: "gemini"}, large, ""},
		{"size off", Config{}, api.Brief{}, large, ""},
		{"chosen kept", Config{BySize: true}, api.Brief{Model: "haiku"}, large, "haiku"},
		{"stage beats tier", cfg, api.Brief{Node: "verify", Model: "fast"}, bug, "m-verify"},
		{"tier mapped", cfg, api.Brief{Node: "build", Model: "fast"}, bug, "m-fast"},
		{"tier unmapped kept", cfg, api.Brief{Model: "haiku"}, bug, "haiku"},
		{"kind beats size", cfg, api.Brief{Node: "build"}, bug, "m-bug"},
		{"size from config", cfg, api.Brief{}, medium, "m-medium"},
		{"size default under config", cfg, api.Brief{}, large, "opus"},
		{"kind without size", Config{Models: cfg.Models}, api.Brief{}, bug, "m-bug"},
	} {
		if got := tc.c.Resolve(tc.b, tc.t).Model; got != tc.want {
			t.Errorf("%s: model = %q, want %q", tc.name, got, tc.want)
		}
	}
}
