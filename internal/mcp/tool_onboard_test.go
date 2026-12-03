package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolOnboard: onboard previews onboarding and writes nothing; it answers the Handlers.Onboard text and is kept in read-only mode.
func TestToolOnboard(t *testing.T) {
	checkTextTool(t, "onboard", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Onboard: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "onboard", false, nil)
}
