package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolAsk: ask answers a read-only question about one run. It hands its input to Handlers.Ask unchanged and is kept in
// read-only mode.
func TestToolAsk(t *testing.T) {
	args := map[string]any{"ticket": "7", "question": "why failed"}
	var in factorymcp.AskInput
	checkTextTool(t, "ask", args, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Ask: func(_ context.Context, got factorymcp.AskInput) (string, error) {
			in = got
			return answer, err
		}}
	})
	if in.Ticket != "7" || in.Question != "why failed" {
		t.Errorf("ask got input %+v", in)
	}
	checkReadOnly(t, "ask", false, args)
}
