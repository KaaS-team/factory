package linear_test

import (
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/tracker/trackertest"
)

func TestConformance(t *testing.T) {
	trackertest.Run(t, func(t *testing.T) trackertest.Fixture {
		f := newFakeLinear(t)
		f.add(1, "s-ready")
		f.add(2, "s-backlog")
		return trackertest.Fixture{
			Tracker: newTracker(t, f, nil), Ready: "ENG-1", Other: "ENG-2", Missing: "ENG-99",
			Comments: func(id api.TicketID) []string {
				f.mu.Lock()
				defer f.mu.Unlock()
				var out []string
				for _, c := range f.find(string(id)).Comments {
					out = append(out, c["body"].(string))
				}
				return out
			},
		}
	})
}
