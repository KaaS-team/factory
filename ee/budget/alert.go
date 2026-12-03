//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package budget

import (
	"fmt"
	"strconv"

	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/internal/budget"
	"github.com/KaaS-team/factory/internal/notify"
)

// DefaultAlertAt is the soft alert (budget.DefaultAlertPercent) and the cap itself.
var DefaultAlertAt = []float64{budget.DefaultAlertPercent / 100.0, 1}

// crossed marks and returns the alerts keys have newly reached in their current window. The
// caller holds mu and saves the state, so a restart does not repeat an alert.
func (b *Budget) crossed(keys []contract.BudgetKey) []notify.Message {
	if b.cfg.Notify == nil {
		return nil
	}
	at := b.cfg.AlertAt
	if len(at) == 0 {
		at = DefaultAlertAt
	}
	if b.st.Alerted == nil {
		b.st.Alerted = map[string]string{}
	}
	var out []notify.Message
	for _, k := range keys {
		l, ok := b.limits[k]
		if !ok || l.Micros <= 0 {
			continue
		}
		used, win := float64(b.spent(k))/float64(l.Micros), b.window(k)
		for _, f := range at {
			id := keyName(k) + "/" + strconv.FormatFloat(f, 'g', -1, 64)
			if last, sent := b.st.Alerted[id]; used < f || (sent && last == win) {
				continue
			}
			b.st.Alerted[id] = win
			out = append(out, alertFor(l, f))
		}
	}
	return out
}

// alertFor names the key, the period and the fraction; never the spend or the limit.
func alertFor(l Limit, f float64) notify.Message {
	of := map[contract.Period]string{contract.PeriodDay: "its daily limit", contract.PeriodWeek: "its weekly limit",
		contract.PeriodMonth: "its monthly limit"}[l.Period]
	if of == "" {
		of = "its limit"
	}
	sev := notify.Warning
	if f >= 1 {
		sev = notify.Critical
	}
	return notify.Message{Kind: notify.KindBudget, Severity: sev,
		Title: fmt.Sprintf("Budget %s %s reached %.0f%% of %s", l.Key.Scope, l.Key.ID, f*100, of)}
}
