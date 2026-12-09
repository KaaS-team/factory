package mcp_test

import "testing"

// TestToolRetry: retry writes "retry 7" to the Control once, answers which ticket it acted on, hides a
// failure's cause and is hidden in read-only mode.
func TestToolRetry(t *testing.T) {
	checkTicketAct(t, "retry", "retry 7")
}
