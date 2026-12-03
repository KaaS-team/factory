package mcp_test

import (
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolHandOffTask: hand_off_task hands a ticket to a new assignee with a note, refuses a missing
// id or assignee before the Control sees it, hides a failure's cause and is hidden in read-only mode.
func TestToolHandOffTask(t *testing.T) {
	f := newFake()
	cs := connect(t, f, factorymcp.Handlers{})
	args := map[string]any{"id": "7", "to": "bob", "note": "n"}
	if got := mustOK(t, "hand_off_task", callTool(t, cs, "hand_off_task", args)); got != `{"done":"hand_off_task","ticket":"7"}` {
		t.Errorf("hand_off_task = %s", got)
	}
	mustToolErr(t, "hand_off_task", callTool(t, cs, "hand_off_task", map[string]any{"id": "7", "to": ""}), "to must not be empty")
	mustToolErr(t, "hand_off_task", callTool(t, cs, "hand_off_task", map[string]any{"id": "", "to": "bob"}), "id must not be empty")
	if c := f.Calls(); len(c) != 1 || c[0] != "hand_off 7 to bob: n" {
		t.Errorf("control calls %v", c)
	}
	mustToolErr(t, "hand_off_task", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "hand_off_task", args), "failed")
	checkReadOnly(t, "hand_off_task", true, args)
}
