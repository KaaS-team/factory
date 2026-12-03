package mcp_test

import (
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolSteer: steer sends the message to the ticket's session through the Control once, hides a
// failure's cause and is hidden in read-only mode.
func TestToolSteer(t *testing.T) {
	f := newFake()
	args := map[string]any{"ticket": "7", "message": "rebase on main"}
	if got := mustOK(t, "steer", callTool(t, connect(t, f, factorymcp.Handlers{}), "steer", args)); got != `{"done":"steer","ticket":"7"}` {
		t.Errorf("steer = %s", got)
	}
	if c := f.Calls(); len(c) != 1 || c[0] != "steer 7: rebase on main" {
		t.Errorf("control calls %v", c)
	}
	mustToolErr(t, "steer", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "steer", args), "failed")
	checkReadOnly(t, "steer", true, args)
}
