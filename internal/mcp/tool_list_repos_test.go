package mcp_test

import (
	"testing"

	factorymcp "github.com/KaaS-team/factory/internal/mcp"
)

// TestToolListRepos: list_repos returns the Control's repositories, an empty list rather than null
// when there are none, and hides a failure's cause.
func TestToolListRepos(t *testing.T) {
	f := newFake()
	f.ReposVal = []string{"o/r", "o/s"}
	if got := mustOK(t, "list_repos", callTool(t, connect(t, f, factorymcp.Handlers{}), "list_repos", nil)); got != `{"repos":["o/r","o/s"]}` {
		t.Errorf("list_repos = %s", got)
	}
	if got := mustOK(t, "list_repos", callTool(t, connect(t, newFake(), factorymcp.Handlers{}), "list_repos", nil)); got != `{"repos":[]}` {
		t.Errorf("empty list_repos = %s", got)
	}
	mustToolErr(t, "list_repos", callTool(t, connect(t, &spy{Control: newFake(), failWith: errOperator}, factorymcp.Handlers{}), "list_repos", nil), "failed")
	checkReadOnly(t, "list_repos", false, nil)
}
