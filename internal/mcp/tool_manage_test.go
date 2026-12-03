package mcp_test

import (
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolManage: manage runs one manager pass. A running ticket with no push for longer than the
// restart limit is retried through the Control; an idle board changes nothing. It hides a failure's
// cause and is hidden in read-only mode.
func TestToolManage(t *testing.T) {
	f := newFake() // ticket 7 is running and has never pushed
	mustOK(t, "manage", callTool(t, connect(t, f, factorymcp.Handlers{}), "manage", nil))
	if c := f.Calls(); len(c) != 1 || c[0] != "retry 7" {
		t.Errorf("control calls %v, want [retry 7]", c)
	}
	idle := porttest.NewControl(api.Board{})
	mustOK(t, "manage", callTool(t, connect(t, idle, factorymcp.Handlers{}), "manage", nil))
	if c := idle.Calls(); len(c) != 0 {
		t.Errorf("idle board: control calls %v", c)
	}
	mustToolErr(t, "manage", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "manage", nil), "failed")
	checkReadOnly(t, "manage", true, nil)
}
