package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolExplainConfig: explain_config explains which layer set a config key. It hands its input to Handlers.ExplainConfig unchanged and is kept in
// read-only mode.
func TestToolExplainConfig(t *testing.T) {
	args := map[string]any{"key": "tracker"}
	var in factorymcp.ExplainConfigInput
	checkTextTool(t, "explain_config", args, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{ExplainConfig: func(_ context.Context, got factorymcp.ExplainConfigInput) (string, error) {
			in = got
			return answer, err
		}}
	})
	if in.Key != "tracker" {
		t.Errorf("explain_config got input %+v", in)
	}
	checkReadOnly(t, "explain_config", false, args)
}
