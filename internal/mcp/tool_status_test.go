package mcp_test

import (
	"strings"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolStatus: status shows the board without usage or cost, adds one ticket's history when asked,
// is a tool error for a ticket not on the board, and hides a failure's cause.
func TestToolStatus(t *testing.T) {
	cs := connect(t, newFake(), factorymcp.Handlers{})
	board := mustOK(t, "status", callTool(t, cs, "status", nil))
	if !strings.Contains(board, `"merge_queue":["7"]`) || !strings.Contains(board, `"fires_left":3`) || strings.Contains(board, "detail") {
		t.Errorf("board = %s", board)
	}
	if m := leak.FindString(board); m != "" {
		t.Errorf("board leaks %q", m)
	}
	one := mustOK(t, "status", callTool(t, cs, "status", map[string]any{"ticket": "7"}))
	if !strings.Contains(one, `"detail":{"events":[{"kind":"dispatched","ticket":"7"`) || !strings.Contains(one, `"kind":"pushed"`) {
		t.Errorf("detail = %s", one)
	}
	mustToolErr(t, "status", callTool(t, cs, "status", map[string]any{"ticket": "99"}), "not on the board")
	mustToolErr(t, "status", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "status", nil), "failed")
	checkReadOnly(t, "status", false, nil)
}
