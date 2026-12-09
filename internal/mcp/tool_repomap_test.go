package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolRepomap: repomap prints a budgeted symbol map. It hands its input to Handlers.Repomap unchanged and is kept in
// read-only mode.
func TestToolRepomap(t *testing.T) {
	args := map[string]any{"ticket": "fix the queue", "budget": 64}
	var in factorymcp.RepomapInput
	checkTextTool(t, "repomap", args, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Repomap: func(_ context.Context, got factorymcp.RepomapInput) (string, error) {
			in = got
			return answer, err
		}}
	})
	if in.Ticket != "fix the queue" || in.Budget != 64 {
		t.Errorf("repomap got input %+v", in)
	}
	checkReadOnly(t, "repomap", false, args)
}
