package mcp_test

import (
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolQueueFollowup: queue_followup queues one message per call, refuses an empty id or message
// before the Control sees it, hides a failure's cause and is hidden in read-only mode.
func TestToolQueueFollowup(t *testing.T) {
	f := newFake()
	cs := connect(t, f, factorymcp.Handlers{})
	args := map[string]any{"id": "7", "message": "m"}
	for range 2 {
		if got := mustOK(t, "queue_followup", callTool(t, cs, "queue_followup", args)); got != `{"done":"queue_followup","ticket":"7"}` {
			t.Errorf("queue_followup = %s", got)
		}
	}
	mustToolErr(t, "queue_followup", callTool(t, cs, "queue_followup", map[string]any{"id": "7", "message": ""}), "message must not be empty")
	if c := f.Calls(); len(c) != 2 || c[0] != "followup 7: m" || c[1] != c[0] {
		t.Errorf("control calls %v", c)
	}
	mustToolErr(t, "queue_followup", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "queue_followup", args), "failed")
	checkReadOnly(t, "queue_followup", true, args)
}
