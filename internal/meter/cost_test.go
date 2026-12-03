package meter

import (
	"testing"
	"time"
)

var day0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func days(n int) time.Time { return day0.AddDate(0, 0, n) }

func TestCostPerSurvivingPR(t *testing.T) {
	rows := []Spend{{CostUSD: 6}, {CostUSD: 4}}
	for _, tc := range []struct {
		name  string
		prs   []PR
		churn time.Duration
		want  CostSummary
	}{
		{"no PRs", nil, 0, CostSummary{SpendUSD: 10}},
		{"one reverted inside the window", []PR{{Number: 1, MergedAt: days(0), RevertedAt: days(3)}}, 0,
			CostSummary{Merged: 1, SpendUSD: 10, RevertRate: 1}},
		{"revert outside the window survives", []PR{{Number: 1, MergedAt: days(0), RevertedAt: days(20)}}, 0,
			CostSummary{Merged: 1, Surviving: 1, SpendUSD: 10, CostPerPRUSD: 10}},
		{"revert on the last day still counts", []PR{{Number: 1, MergedAt: days(0), RevertedAt: days(14)}}, 0,
			CostSummary{Merged: 1, SpendUSD: 10, RevertRate: 1}},
		{"custom window", []PR{{Number: 1, MergedAt: days(0), RevertedAt: days(3)}}, 48 * time.Hour,
			CostSummary{Merged: 1, Surviving: 1, SpendUSD: 10, CostPerPRUSD: 10}},
		{"mixed", []PR{{Number: 1, MergedAt: days(0)}, {Number: 2, MergedAt: days(1), RevertedAt: days(2)}}, 0,
			CostSummary{Merged: 2, Surviving: 1, SpendUSD: 10, CostPerPRUSD: 10, RevertRate: 0.5}},
	} {
		if got := CostPerSurvivingPR(rows, tc.prs, tc.churn); got != tc.want {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
