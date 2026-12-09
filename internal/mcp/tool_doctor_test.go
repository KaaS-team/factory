package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolDoctor: doctor checks the tools and settings the factory needs; it answers the Handlers.Doctor text and is kept in read-only mode.
func TestToolDoctor(t *testing.T) {
	checkTextTool(t, "doctor", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Doctor: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "doctor", false, nil)
}
