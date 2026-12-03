package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolVersion: version prints the factory version; it answers the Handlers.Version text and is kept in read-only mode.
func TestToolVersion(t *testing.T) {
	checkTextTool(t, "version", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Version: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "version", false, nil)
}
