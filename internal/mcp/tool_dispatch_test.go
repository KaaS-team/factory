package mcp_test

import "testing"

// TestToolDispatch: dispatch writes "dispatch 7" to the Control once, answers which ticket it acted on, hides a
// failure's cause and is hidden in read-only mode.
func TestToolDispatch(t *testing.T) {
	checkTicketAct(t, "dispatch", "dispatch 7")
}
