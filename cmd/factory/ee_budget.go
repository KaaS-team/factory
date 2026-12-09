//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package main

import (
	"context"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/spf13/cobra"

	eebudget "github.com/KaaS-team/factory/ee/budget"
	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/budget"
	"github.com/KaaS-team/factory/internal/notify"
)

// budgetAlertsPath records which budget alerts were sent in which window, so each fires once.
const budgetAlertsPath = ".factory/state/budget-alerts.json"

// defaultRunEstimateUSD is what a run is expected to cost when FACTORY_RUN_ESTIMATE_USD is unset.
const defaultRunEstimateUSD = 0.25

func init() {
	rootHooks = append(rootHooks, enforceBudgets)
	budgetAlerts = sendBudgetAlerts
}

var budgetAlertsMu sync.Mutex

// sendBudgetAlerts sends out the alerts the repo's budgets and spend rows have newly reached: 80%
// and 100% of each day and month limit, once per window.
func sendBudgetAlerts(ctx context.Context, out notify.Notifier) error {
	budgetAlertsMu.Lock()
	defer budgetAlertsMu.Unlock()
	bs, err := budget.Load(budget.DefaultPath)
	if err != nil || len(bs) == 0 {
		return err
	}
	rows, err := loadSpend(spendPath)
	if err != nil {
		return err
	}
	b, err := eebudget.FromLegacy(eebudget.Config{Path: budgetAlertsPath, Notify: out}, bs, rows)
	if err != nil {
		return err
	}
	return b.Alert(ctx)
}

// enforceBudgets makes the dispatch guard refuse a run whose team has less left than a run is
// expected to cost. Limits and spend are read from the repo on every check.
func enforceBudgets(*cobra.Command) {
	est := defaultRunEstimateUSD
	if v, err := strconv.ParseFloat(os.Getenv("FACTORY_RUN_ESTIMATE_USD"), 64); err == nil && v >= 0 {
		est = v
	}
	budget.SetEnforcer(&budget.Enforcer{
		Estimate: eebudget.Micros(est),
		Open: func() (contract.Budget, error) {
			bs, err := budget.Load(budget.DefaultPath)
			if err != nil {
				return nil, err
			}
			rows, err := loadSpend(spendPath)
			if err != nil {
				return nil, err
			}
			return eebudget.FromLegacy(eebudget.Config{Now: time.Now}, bs, rows)
		},
	})
}
