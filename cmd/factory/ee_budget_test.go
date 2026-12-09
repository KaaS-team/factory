//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/budget"
)

// TestRunSendsBudgetAlertAtEightyPercent: a running factory sends the ee budget alert through the
// configured notify channel once a team's spend reaches 80% of its day or month limit, not before,
// and once per period across restarts.
func TestRunSendsBudgetAlertAtEightyPercent(t *testing.T) {
	use(t, &fakeControl{})
	var hook recorder
	writeFactoryYAML(t, "notify:\n  channels: [webhook]\n")
	t.Setenv(envWebhookURL, hook.server(t).URL)
	if err := os.WriteFile(budget.DefaultPath, []byte("budgets:\n  - scope: team:core\n    limit_usd: 10\n    period: day\n"+
		"  - scope: team:web\n    limit_usd: 100\n    period: month\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Format(time.RFC3339)
	var rows []string
	run := func(name string, spend map[string]float64, want ...string) {
		t.Helper()
		for team, usd := range spend {
			rows = append(rows, fmt.Sprintf(`{"team":%q,"at":%q,"cost_usd":%v}`, team, at, usd))
		}
		if err := os.MkdirAll(".factory/state", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(spendPath, []byte("["+strings.Join(rows, ",")+"]"), 0o600); err != nil {
			t.Fatal(err)
		}
		before := strings.Count(hook.all(), "Budget team")
		if _, errOut, err := runCLI(t, "run", "--headless"); err != nil {
			t.Fatalf("%s: %v: %s", name, err, errOut)
		}
		sent := hook.all()
		if got := strings.Count(sent, "Budget team"); got != before+len(want) {
			t.Fatalf("%s: %d new budget alerts, want %d: %q", name, got-before, len(want), sent)
		}
		for _, w := range want {
			if !strings.Contains(sent, w) {
				t.Fatalf("%s: no %q in %q", name, w, sent)
			}
		}
	}
	run("under 80%", map[string]float64{"core": 7.99, "web": 79.99})
	run("at 80%", map[string]float64{"core": 0.01, "web": 0.01},
		"Budget team core reached 80% of its daily limit", "Budget team web reached 80% of its monthly limit")
	run("once per period", nil)
}
