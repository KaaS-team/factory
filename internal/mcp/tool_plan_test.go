package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolPlan: plan plans a goal into tickets. It hands its input to Handlers.Plan unchanged and is hidden in
// read-only mode.
func TestToolPlan(t *testing.T) {
	args := map[string]any{"goal": "ship the board"}
	var in factorymcp.PlanInput
	checkTextTool(t, "plan", args, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Plan: func(_ context.Context, got factorymcp.PlanInput) (string, error) {
			in = got
			return answer, err
		}}
	})
	if in.Goal != "ship the board" {
		t.Errorf("plan got input %+v", in)
	}
	checkReadOnly(t, "plan", true, args)
}
