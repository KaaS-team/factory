package core

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/graph"
	"github.com/KaaS-team/factory/internal/route"
)

// TestRoutingConfigPicksStageModel: changing the routing config changes the model a stage runs on.
// The fake agent binary records its argv, so the test reads the --model the agent was given.
func TestRoutingConfigPicksStageModel(t *testing.T) {
	g, err := graph.ParseYAML("w", []byte("steps:\n  build: { uses: build }\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		cfg  route.Config
		want string
	}{
		{"built-in size default", route.Config{BySize: true}, "sonnet"},
		{"stage routed by config", route.Config{BySize: true, Models: map[string]string{"stage_build": "opus"}}, "opus"},
		{"kind routed by config", route.Config{Models: map[string]string{"kind_docs": "haiku"}}, "haiku"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tk := tkt("9", 1)
			tk.Labels = []string{"docs"}
			c, mark := localRig(t, tk)
			c.cfg.Route = tc.cfg
			c.d.Stages = &Stages{Graph: func(string, api.TicketID) (*graph.Graph, error) { return g, nil }}
			c.Tick(context.Background())
			waitFile(t, mark)
			argv, err := os.ReadFile(mark)
			if err != nil {
				t.Fatal(err)
			}
			if got := modelArg(strings.Fields(string(argv))); got != tc.want {
				t.Fatalf("agent got --model %q, want %q", got, tc.want)
			}
		})
	}
}

// modelArg is the value after --model in an agent's argv, or "".
func modelArg(argv []string) string {
	for i, a := range argv[:max(len(argv)-1, 0)] {
		if a == "--model" {
			return argv[i+1]
		}
	}
	return ""
}
