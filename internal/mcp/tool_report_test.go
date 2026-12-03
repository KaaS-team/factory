package mcp_test

import (
	"context"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolReport: report reports on finished work; it answers the Handlers.Report text and is kept in read-only mode.
func TestToolReport(t *testing.T) {
	checkTextTool(t, "report", nil, func(answer string, err error) factorymcp.Handlers {
		return factorymcp.Handlers{Report: func(context.Context) (string, error) { return answer, err }}
	})
	checkReadOnly(t, "report", false, nil)
}
