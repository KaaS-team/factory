package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolShadow: shadow summarizes what shadow mode would have dispatched; it answers the Handlers.Shadow text and is kept in read-only mode.
func TestToolShadow(t *testing.T) {
	checkTextTool(t, "shadow", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Shadow: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "shadow", false, nil)
}
