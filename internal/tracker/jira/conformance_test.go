package jira_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
)

func TestConformance(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Fixture {
		f := newFakeJira(t)
		f.add(1, "Ready")
		f.add(2, "To Do")
		return trackertest.Fixture{
			Tracker: newTracker(t, f, nil), Ready: "SHOP-1", Other: "SHOP-2", Missing: "SHOP-99",
			Comments: func(id api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				for _, c := range f.find(string(id)).Comments {
					var b strings.Builder // ADF; its text nodes show in the JSON, with < left unescaped
					e := json.NewEncoder(&b)
					e.SetEscapeHTML(false)
					_ = e.Encode(c["body"])
					out = append(out, b.String())
				}
				return out
			},
		}
	})
}
