package mcp_test

import (
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolQueue: queue shows the merge queue in order, an empty list rather than null, and hides a
// failure's cause.
func TestToolQueue(t *testing.T) {
	f := porttest.NewControl(api.Board{MergeQueue: []api.TicketID{"9", "7"}})
	if got := mustOK(t, "queue", callTool(t, connect(t, f, factorymcp.Handlers{}), "queue", nil)); got != `{"merge_queue":["9","7"]}` {
		t.Errorf("queue = %s", got)
	}
	if got := mustOK(t, "queue", callTool(t, connect(t, porttest.NewControl(api.Board{}), factorymcp.Handlers{}), "queue", nil)); got != `{"merge_queue":[]}` {
		t.Errorf("empty queue = %s", got)
	}
	mustToolErr(t, "queue", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "queue", nil), "failed")
	checkReadOnly(t, "queue", false, nil)
}
