// Package metrics renders the board as a Prometheus scrape in the text exposition format 0.0.4.
//
// Every value is a gauge read from one api.Board snapshot, so a scrape never changes state.
// families lists every metric the scrape can emit; deploy/grafana/factory.json may query only
// those, and a test holds the dashboard to that list. The endpoint is operator detail: serve mounts it
// behind the run.read action, never on a customer view.
package metrics

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/KaaS-team/factory/internal/api"
)

// ContentType is the media type of the text exposition format.
const ContentType = "text/plain; version=0.0.4; charset=utf-8"

// metric is one family: its name, help line and the samples a board gives it.
type metric struct {
	name, help string
	samples    func(api.Board) []sample
}

type sample struct {
	labels [][2]string
	value  float64
}

func one(v float64) []sample { return []sample{{value: v}} }

// families is the one list of what a scrape exposes, in output order.
var families = []metric{
	{"factory_up", "1 while the factory answers a scrape.", func(api.Board) []sample { return one(1) }},
	{"factory_slots", "Runs on the board by phase.", phases},
	{"factory_ready_tickets", "Tickets ready to dispatch.", func(b api.Board) []sample { return one(float64(len(b.Ready))) }},
	{"factory_merge_queue_length", "Tickets waiting in the merge queue.", func(b api.Board) []sample { return one(float64(len(b.MergeQueue))) }},
	{"factory_fires_left", "Dispatches left before the fire limit.", func(b api.Board) []sample { return one(float64(b.FiresLeft)) }},
	{"factory_spend_usd", "Known spend of the runs on the board, in US dollars.", func(b api.Board) []sample {
		var s float64
		for _, sl := range b.Slots {
			s += sl.Usage.CostUSD
		}
		return one(s)
	}},
	{"factory_tokens", "Tokens used by the runs on the board, by direction.", func(b api.Board) []sample {
		var in, out int64
		for _, sl := range b.Slots {
			in += sl.Usage.InputTokens
			out += sl.Usage.OutputTokens
		}
		return []sample{{labels: [][2]string{{"direction", "input"}}, value: float64(in)}, {labels: [][2]string{{"direction", "output"}}, value: float64(out)}}
	}},
	{"factory_ticket_spend_usd", "Known spend of one run, in US dollars.", perTicket(func(s api.Slot) (float64, bool) { return s.Usage.CostUSD, true })},
	{"factory_ticket_tokens", "Tokens used by one run, input plus output.", perTicket(func(s api.Slot) (float64, bool) {
		return float64(s.Usage.InputTokens + s.Usage.OutputTokens), true
	})},
	{"factory_ticket_budget_used_ratio", "Fraction of one run's budget used: the larger of tokens and dollars. Absent without a cap.", perTicket(budgetUsed)},
}

func phases(b api.Board) []sample {
	n := map[api.Phase]int{}
	for _, s := range b.Slots {
		n[s.Phase]++
	}
	keys := make([]string, 0, len(n))
	for p := range n {
		keys = append(keys, string(p))
	}
	slices.Sort(keys)
	out := make([]sample, len(keys))
	for i, p := range keys {
		out[i] = sample{labels: [][2]string{{"phase", p}}, value: float64(n[api.Phase(p)])}
	}
	return out
}

func perTicket(v func(api.Slot) (float64, bool)) func(api.Board) []sample {
	return func(b api.Board) []sample {
		var out []sample
		for _, s := range b.Slots {
			if x, ok := v(s); ok {
				out = append(out, sample{labels: [][2]string{{"ticket", string(s.Ticket.ID)}}, value: x})
			}
		}
		return out
	}
}

// budgetUsed is the larger of the token and dollar fractions; a slot with no cap has none.
func budgetUsed(s api.Slot) (float64, bool) {
	var f float64
	capped := false
	if s.Budget.Tokens > 0 {
		f, capped = float64(s.Usage.InputTokens+s.Usage.OutputTokens)/float64(s.Budget.Tokens), true
	}
	if s.Budget.USD > 0 {
		f, capped = max(f, s.Usage.CostUSD/s.Budget.USD), true
	}
	return f, capped
}

// Write renders b as one scrape.
func Write(w io.Writer, b api.Board) error {
	bw := bufio.NewWriter(w)
	for _, f := range families {
		_, _ = fmt.Fprintf(bw, "# HELP %s %s\n# TYPE %s gauge\n", f.name, f.help, f.name)
		for _, s := range f.samples(b) {
			_, _ = bw.WriteString(f.name)
			if len(s.labels) > 0 {
				parts := make([]string, len(s.labels))
				for i, l := range s.labels {
					parts[i] = l[0] + `="` + escape(l[1]) + `"`
				}
				_, _ = bw.WriteString("{" + strings.Join(parts, ",") + "}")
			}
			_, _ = bw.WriteString(" " + strconv.FormatFloat(s.value, 'g', -1, 64) + "\n")
		}
	}
	return bw.Flush()
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escape(v string) string { return labelEscaper.Replace(v) }

// Boarder is the one call the endpoint makes; api.Control satisfies it.
type Boarder interface {
	Board(ctx context.Context) (api.Board, error)
}

// Handler serves a scrape of src's board. A failed board read is a 503 with no detail.
func Handler(src Boarder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := src.Board(r.Context())
		if err != nil {
			http.Error(w, "board unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", ContentType)
		_ = Write(w, b)
	}
}
