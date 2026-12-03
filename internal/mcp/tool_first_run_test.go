package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolFirstRun: first_run walks a first run; it answers the Handlers.FirstRun text and is kept in read-only mode.
func TestToolFirstRun(t *testing.T) {
	checkTextTool(t, "first_run", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{FirstRun: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "first_run", false, nil)
}
