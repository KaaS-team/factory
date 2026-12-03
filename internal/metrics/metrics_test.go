package metrics

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
)

type board struct {
	b   api.Board
	err error
}

func (f board) Board(context.Context) (api.Board, error) { return f.b, f.err }

func fixture() api.Board {
	return api.Board{
		Slots: []api.Slot{
			{Ticket: api.Ticket{ID: "T-1"}, Phase: api.PhaseRunning,
				Usage:  api.Usage{InputTokens: 600, OutputTokens: 200, CostUSD: 1.5},
				Budget: api.Budget{Tokens: 1000, USD: 10}},
			{Ticket: api.Ticket{ID: `T-"2"`}, Phase: api.PhaseRunning, Usage: api.Usage{CostUSD: 0.25}},
			{Ticket: api.Ticket{ID: "T-3"}, Phase: api.PhaseQueued, Budget: api.Budget{USD: 2}, Usage: api.Usage{CostUSD: 2}},
		},
		Ready:      []api.Ticket{{ID: "T-4"}, {ID: "T-5"}},
		MergeQueue: []api.TicketID{"T-3"},
		FiresLeft:  7,
	}
}

var line = regexp.MustCompile(`^([a-z_]+)(\{[^}]*\})? (\S+)$`)

// scrape GETs the endpoint and parses every sample as Prometheus would, keyed "name{labels}".
func scrape(t *testing.T, src Boarder) (map[string]float64, *http.Response) {
	t.Helper()
	srv := httptest.NewServer(Handler(src))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	if resp.StatusCode != http.StatusOK {
		return got, resp
	}
	typed := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if name, ok := strings.CutPrefix(l, "# TYPE "); ok {
			typed[strings.Fields(name)[0]] = true
			continue
		}
		if strings.HasPrefix(l, "# HELP ") {
			continue
		}
		m := line.FindStringSubmatch(l)
		if m == nil {
			t.Fatalf("not a sample line: %q", l)
		}
		if !typed[m[1]] {
			t.Fatalf("sample %s before its TYPE line", m[1])
		}
		v, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			t.Fatalf("value of %q: %v", l, err)
		}
		got[m[1]+m[2]] = v
	}
	return got, resp
}

func TestScrape(t *testing.T) {
	got, resp := scrape(t, board{b: fixture()})
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != ContentType {
		t.Fatalf("status %d, content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	want := map[string]float64{
		`factory_up`:                                     1,
		`factory_slots{phase="running"}`:                 2,
		`factory_slots{phase="merge-queue"}`:             1,
		`factory_ready_tickets`:                          2,
		`factory_merge_queue_length`:                     1,
		`factory_fires_left`:                             7,
		`factory_spend_usd`:                              3.75,
		`factory_tokens{direction="input"}`:              600,
		`factory_tokens{direction="output"}`:             200,
		`factory_ticket_spend_usd{ticket="T-1"}`:         1.5,
		`factory_ticket_spend_usd{ticket="T-\"2\""}`:     0.25,
		`factory_ticket_tokens{ticket="T-1"}`:            800,
		`factory_ticket_budget_used_ratio{ticket="T-1"}`: 0.8,
		`factory_ticket_budget_used_ratio{ticket="T-3"}`: 1,
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("%s = %v (present %v), want %v", k, g, ok, v)
		}
	}
	if _, ok := got[`factory_ticket_budget_used_ratio{ticket="T-\"2\""}`]; ok {
		t.Error("a run with no cap reported a budget ratio")
	}
}

func TestScrapeBoardError(t *testing.T) {
	_, resp := scrape(t, board{err: errors.New("dial tcp 10.0.0.1: refused")})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", resp.StatusCode)
	}
}

// names returns every metric name a scrape can emit.
func names() []string {
	out := make([]string, len(families))
	for i, f := range families {
		out[i] = f.name
	}
	return out
}

// TestGrafanaQueriesOnlyExportedMetrics holds deploy/grafana/factory.json and families to each other:
// every metric a panel queries is exported, and every exported metric has a panel.
func TestGrafanaQueriesOnlyExportedMetrics(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/grafana/factory.json")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		UID    string `json:"uid"`
		Panels []struct {
			Title   string `json:"title"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if d.UID == "" || len(d.Panels) == 0 {
		t.Fatal("dashboard has no uid or no panels")
	}
	names := names()
	used := map[string]bool{}
	word := regexp.MustCompile(`factory_[a-z_]+`)
	for _, p := range d.Panels {
		if len(p.Targets) == 0 {
			t.Errorf("panel %q has no query", p.Title)
		}
		for _, tg := range p.Targets {
			for _, n := range word.FindAllString(tg.Expr, -1) {
				if !slices.Contains(names, n) {
					t.Errorf("panel %q queries %s, which the scrape does not export", p.Title, n)
				}
				used[n] = true
			}
		}
	}
	for _, n := range names {
		if !used[n] {
			t.Errorf("metric %s has no panel in deploy/grafana/factory.json", n)
		}
	}
}
