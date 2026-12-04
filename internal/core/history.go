package core

import (
	"context"
	"sync"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/events"
)

// HistoryLimit is how many events the core keeps per ticket; the oldest are dropped first.
const HistoryLimit = 500

// OutputLimit is how many raw output chunks the core keeps per ticket, apart from HistoryLimit,
// so a chatty agent cannot push the run's other events out.
const OutputLimit = 500

// history is the in-memory per-ticket event log. A restart loses it.
type history struct {
	mu  sync.Mutex
	n   int // events added, numbering each so the two logs merge back in order
	log map[api.TicketID][]numbered
	out map[api.TicketID][]numbered
}

type numbered struct {
	n  int
	ev api.Event
}

func newHistory() *history {
	return &history{log: map[api.TicketID][]numbered{}, out: map[api.TicketID][]numbered{}}
}

// add records an event for its ticket. Events without a ticket are not kept.
func (h *history) add(ev api.Event) {
	if ev.Ticket == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	logs, limit := h.log, HistoryLimit
	if ev.Kind == events.KindOutput {
		logs, limit = h.out, OutputLimit
	}
	h.n++
	l := append(logs[ev.Ticket], numbered{h.n, ev})
	if len(l) > limit {
		l = append([]numbered(nil), l[len(l)-limit:]...)
	}
	logs[ev.Ticket] = l
}

// History returns a copy of the ticket's last events, oldest first, from the same path that publishes them.
func (c *Core) History(_ context.Context, id api.TicketID) ([]api.Event, error) {
	h := c.hub.hist
	h.mu.Lock()
	defer h.mu.Unlock()
	a, b := h.log[id], h.out[id]
	evs := make([]api.Event, 0, len(a)+len(b))
	for len(a) > 0 || len(b) > 0 {
		if len(b) == 0 || (len(a) > 0 && a[0].n < b[0].n) {
			evs, a = append(evs, a[0].ev), a[1:]
		} else {
			evs, b = append(evs, b[0].ev), b[1:]
		}
	}
	return evs, nil
}
