package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolPolicy: policy runs factorymcp.PolicyRun, which only the enterprise build sets. It passes
// the input through, hides a failure's cause and is kept in read-only mode.
func TestToolPolicy(t *testing.T) {
	t.Cleanup(func() { factorymcp.PolicyRun = nil })
	args := map[string]any{"action": "explain", "check": "model", "value": "m1"}
	var in factorymcp.PolicyInput
	checkTextTool(t, "policy", args, func(answer string, err error) factorymcp.Handlers {
		factorymcp.PolicyRun = func(_ context.Context, got factorymcp.PolicyInput) (string, error) {
			in = got
			return answer, err
		}
		return factorymcp.Handlers{}
	})
	if in.Action != "explain" || in.Check != "model" || in.Value != "m1" {
		t.Errorf("policy got input %+v", in)
	}
	checkReadOnly(t, "policy", false, args)
}
