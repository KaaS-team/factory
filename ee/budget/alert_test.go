//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package budget

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/KaaS-team/factory/ee/contract"
	ib "github.com/KaaS-team/factory/internal/budget"
	"github.com/KaaS-team/factory/internal/notify"
)

type inbox struct{ got []notify.Message }

func (*inbox) Name() string { return "inbox" }
func (i *inbox) Notify(_ context.Context, m notify.Message) error {
	i.got = append(i.got, m)
	return nil
}

func (i *inbox) take() []string {
	var out []string
	for _, m := range i.got {
		out = append(out, string(m.Severity)+": "+m.Title)
	}
	i.got = nil
	return out
}

// charge reserves and commits usd on keys.
func charge(t *testing.T, b *Budget, usd float64, keys ...contract.BudgetKey) {
	t.Helper()
	ctx := context.Background()
	r, err := b.Reserve(ctx, keys, Micros(usd))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Commit(ctx, r.ID, Micros(usd)); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetAlertsAtThresholds(t *testing.T) {
	day := contract.BudgetKey{Scope: contract.BudgetTeam, ID: "core"}
	month := contract.BudgetKey{Scope: contract.BudgetOrg, ID: "acme"}
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	in := &inbox{}
	path := filepath.Join(t.TempDir(), "budget.json")
	cfg := Config{Path: path, Notify: in, Now: func() time.Time { return now }, Limits: []Limit{
		{Key: day, Micros: Micros(10), Period: contract.PeriodDay},
		{Key: month, Micros: Micros(100), Period: contract.PeriodMonth},
	}}
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	step := func(name string, usd float64, want ...string) {
		t.Helper()
		charge(t, b, usd, day, month)
		if got := in.take(); !slices.Equal(got, want) {
			t.Fatalf("%s: alerts %q, want %q", name, got, want)
		}
	}
	const dayWarn = "warning: Budget team core reached 80% of its daily limit"
	const monthWarn = "warning: Budget org acme reached 80% of its monthly limit"
	step("under 80%", 7.99)
	step("crosses 80% of the day", 0.01, dayWarn)

	b, err = New(cfg) // a restart keeps what was sent
	if err != nil {
		t.Fatal(err)
	}
	step("80% alerts once per window, across a restart", 1)
	step("reaches the cap", 1, "critical: Budget team core reached 100% of its daily limit")

	now = now.AddDate(0, 0, 1) // a new day resets the daily window; the month keeps counting (18 of 100)
	step("80% of the new day", 8, dayWarn)
	charge(t, b, 62, month)
	if got := in.take(); !slices.Equal(got, []string{monthWarn}) {
		t.Fatalf("month at 80: alerts %q", got)
	}

	now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC) // a new month alerts again
	charge(t, b, 80, month)
	if got := in.take(); !slices.Equal(got, []string{monthWarn}) {
		t.Fatalf("new month at 80: alerts %q", got)
	}
}

func TestBudgetWithoutNotifierSendsNothing(t *testing.T) {
	k := contract.BudgetKey{Scope: contract.BudgetTeam, ID: "core"}
	b, err := New(Config{Limits: []Limit{{Key: k, Micros: Micros(1)}}})
	if err != nil {
		t.Fatal(err)
	}
	charge(t, b, 1, k)
	if len(b.st.Alerted) != 0 {
		t.Fatalf("alerts marked with no notifier: %v", b.st.Alerted)
	}
}

// The spend rows a running factory reads reach Notify through FromLegacy and Alert: nothing at
// 79.99% of the day or month limit, one warning at 80% per period, kept across a reload, and again
// in the next period.
func TestLegacyAlertFiresAtEightyPercent(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	in := &inbox{}
	cfg := Config{Path: filepath.Join(t.TempDir(), "alerts.json"), Notify: in, Now: func() time.Time { return now }}
	bs := []ib.Budget{{Scope: "team:core", LimitUSD: 10, Period: ib.Day}, {Scope: "team:web", LimitUSD: 100, Period: ib.Month}}
	var rows []ib.Row
	step := func(name, team string, usd float64, want ...string) {
		t.Helper()
		if usd > 0 {
			rows = append(rows, ib.Row{Team: team, At: now, CostUSD: usd})
		}
		b, err := FromLegacy(cfg, bs, rows) // rebuilt on every check, as the factory does
		if err != nil {
			t.Fatal(err)
		}
		if err := b.Alert(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := in.take(); !slices.Equal(got, want) {
			t.Fatalf("%s: alerts %q, want %q", name, got, want)
		}
	}
	const dayWarn = "warning: Budget team core reached 80% of its daily limit"
	const monthWarn = "warning: Budget team web reached 80% of its monthly limit"
	step("day under 80%", "core", 7.99)
	step("month under 80%", "web", 79.99)
	step("day at 80%", "core", 0.01, dayWarn)
	step("month at 80%", "web", 0.01, monthWarn)
	step("once per period", "", 0)
	now = now.AddDate(0, 0, 1)
	step("new day under 80%", "core", 7)
	step("new day at 80%", "core", 1, dayWarn)
	now = time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	step("new month at 80%", "web", 80, monthWarn)
}
