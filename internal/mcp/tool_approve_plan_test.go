package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolApprovePlan: approve_plan plans and approves a goal in one call. It hands its input to Handlers.ApprovePlan unchanged and is hidden in
// read-only mode.
func TestToolApprovePlan(t *testing.T) {
	args := map[string]any{"goal": "ship the board"}
	var in factorymcp.ApprovePlanInput
	checkTextTool(t, "approve_plan", args, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{ApprovePlan: func(_ context.Context, got factorymcp.ApprovePlanInput) (string, error) {
			in = got
			return answer, err
		}}
	})
	if in.Goal != "ship the board" {
		t.Errorf("approve_plan got input %+v", in)
	}
	checkReadOnly(t, "approve_plan", true, args)
}
