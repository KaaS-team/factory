package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolPacks: packs lists the pinned packs; it answers the Handlers.Packs text and is kept in read-only mode.
func TestToolPacks(t *testing.T) {
	checkTextTool(t, "packs", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Packs: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "packs", false, nil)
}
