package mcp_test

import (
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolCreateTask: create_task files one ticket and returns its id, refuses an empty title before
// the Control sees it, hides a failure's cause and is hidden in read-only mode.
func TestToolCreateTask(t *testing.T) {
	f := newFake()
	cs := connect(t, f, factorymcp.Handlers{})
	if got := mustOK(t, "create_task", callTool(t, cs, "create_task", map[string]any{"title": "t", "body": "b"})); got != `{"id":"new-1"}` {
		t.Errorf("create_task = %s", got)
	}
	mustToolErr(t, "create_task", callTool(t, cs, "create_task", map[string]any{"title": " "}), "title must not be empty")
	if c := f.Calls(); len(c) != 1 || c[0] != "create: t: b" {
		t.Errorf("control calls %v", c)
	}
	mustToolErr(t, "create_task", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "create_task", map[string]any{"title": "t"}), "failed")
	checkReadOnly(t, "create_task", true, map[string]any{"title": "t"})
}
