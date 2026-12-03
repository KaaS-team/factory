package mcp_test

import (
	"encoding/json"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolListTickets: list_tickets lists running tickets, then ready ones, and hides a failure's cause.
func TestToolListTickets(t *testing.T) {
	got := mustOK(t, "list_tickets", callTool(t, connect(t, newFake(), factorymcp.Handlers{}), "list_tickets", nil))
	var out struct{ Tickets []api.Ticket }
	if err := json.Unmarshal([]byte(got), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Tickets) != 2 || out.Tickets[0].ID != "7" || out.Tickets[1].ID != "8" {
		t.Errorf("list_tickets = %s", got)
	}
	mustToolErr(t, "list_tickets", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "list_tickets", nil), "failed")
	checkReadOnly(t, "list_tickets", false, nil)
}
