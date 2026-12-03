package mcp_test

import (
	"strings"
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolListEvents: list_events returns a run's events in order without their free-form data,
// refuses an empty id, and is a tool error when the Control keeps no history.
func TestToolListEvents(t *testing.T) {
	cs := connect(t, newFake(), factorymcp.Handlers{})
	got := mustOK(t, "list_events", callTool(t, cs, "list_events", map[string]any{"id": "7"}))
	want := `{"events":[{"kind":"dispatched","ticket":"7","time":"1970-01-01T00:00:10Z"},{"kind":"pushed","ticket":"7","time":"1970-01-01T00:00:20Z"}]}`
	if got != want {
		t.Errorf("list_events = %s, want %s", got, want)
	}
	if strings.Contains(got, "secret-model") {
		t.Errorf("event data leaked: %s", got)
	}
	mustToolErr(t, "list_events", callTool(t, cs, "list_events", map[string]any{"id": ""}), "id must not be empty")
	mustToolErr(t, "list_events", callTool(t, connect(t, newFake().ControlOnly(), factorymcp.Handlers{}), "list_events", map[string]any{"id": "7"}), "history is unavailable")
	mustToolErr(t, "list_events", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "list_events", map[string]any{"id": "7"}), "failed")
	checkReadOnly(t, "list_events", false, nil)
}
