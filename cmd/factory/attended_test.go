package main

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/api/porttest"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/config"
)

// TestDashboardShowsAttention runs `factory dashboard` and reads the inbox and the board: the
// Control the command serves keeps the attention store, so the inbox lists the items most urgent
// first and the board card carries its evidence badge.
func TestDashboardShowsAttention(t *testing.T) {
	t.Chdir(t.TempDir())
	st, err := attention.Open(attentionFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Raise(attention.PlanApproval, "101", "plan waits"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Raise(attention.BudgetStop, "202", "budget hit"); err != nil {
		t.Fatal(err)
	}
	old := newControl
	newControl = func(config.Config) (api.Control, error) {
		return porttest.NewControl(api.Board{Slots: []api.Slot{{Ticket: api.Ticket{ID: "101", Title: "Alpha task"}, Phase: api.PhaseRunning}}}), nil
	}
	t.Cleanup(func() { newControl = old })

	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	root := newRoot()
	root.SetOut(pw)
	root.SetArgs([]string{"dashboard", "--addr", "127.0.0.1:0"})
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSpace(strings.TrimPrefix(line, "dashboard on "))
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	inbox := getURL(t, base+"/attention")
	b, p := strings.Index(inbox, "Stopped at its budget"), strings.Index(inbox, "Plan to approve")
	if b < 0 || p < 0 || b > p {
		t.Errorf("inbox: want the budget stop listed before the plan approval, got budget at %d, plan at %d\n%s", b, p, inbox)
	}
	if board := getURL(t, base+"/"); !strings.Contains(board, "Plan waiting") {
		t.Errorf("board: want the Plan waiting badge on ticket 101\n%s", board)
	}
}

func getURL(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", url, resp.StatusCode)
	}
	return string(body)
}
