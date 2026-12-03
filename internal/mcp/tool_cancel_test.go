package mcp_test

import "testing"

// TestToolCancel: cancel writes "cancel 7" to the Control once, answers which ticket it acted on, hides a
// failure's cause and is hidden in read-only mode.
func TestToolCancel(t *testing.T) {
	checkTicketAct(t, "cancel", "cancel 7")
}
