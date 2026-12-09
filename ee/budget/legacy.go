//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package budget

import (
	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/budget"
)

// FromLegacy builds a Budget from the repo's budgets.yaml entries and its spend rows; cfg gives
// Now, Path and Notify, and its Limits are replaced. Only team scopes map to a contract key. Spend
// inside the current window is committed up front, so the result answers Remaining the way
// budget.Check counts. Only the alerts already sent are kept from cfg.Path: the rows are the spend.
func FromLegacy(cfg Config, bs []budget.Budget, rows []budget.Row) (*Budget, error) {
	cfg.Limits = nil
	for _, l := range bs {
		if k, ok := budget.KeyFor(l.Scope); ok {
			cfg.Limits = append(cfg.Limits, Limit{Key: k, Micros: Micros(l.LimitUSD), Period: contract.Period(l.Period)})
		}
	}
	b, err := New(cfg)
	if err != nil {
		return nil, err
	}
	b.st.Spent, b.st.Open = map[string]counter{}, map[string]contract.Reservation{}
	for _, s := range budget.Check(rows, bs, b.cfg.Now()) {
		k, ok := budget.KeyFor(s.Scope)
		if !ok || s.Spent <= 0 {
			continue
		}
		b.st.Spent[keyName(k)] = counter{Spent: Micros(s.Spent), Since: b.window(k)}
	}
	return b, nil
}
