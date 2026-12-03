package notify

import (
	"context"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/core"
)

type sink struct{ got []Message }

func (*sink) Name() string { return "sink" }
func (s *sink) Notify(_ context.Context, m Message) error {
	s.got = append(s.got, m)
	return nil
}

func (s *sink) kinds() string {
	var k []string
	for _, m := range s.got {
		k = append(k, m.Kind+"/"+string(m.Ticket))
	}
	return strings.Join(k, ",")
}

func TestEventKindsMatchCore(t *testing.T) {
	for ours, theirs := range map[string]string{eventStalled: core.KindStalled, eventPushed: core.KindPushed, eventRetried: core.KindRetried, eventNeedsHuman: core.KindNeedsHuman, eventMerged: core.KindMerged} {
		if ours != theirs {
			t.Errorf("notify reads %q, core emits %q", ours, theirs)
		}
	}
}

func ev(kind string, id api.TicketID, data map[string]any) api.Event {
	return api.Event{Kind: kind, Ticket: id, Data: data}
}

func TestStalledAlertsOncePerStall(t *testing.T) {
	s := &sink{}
	a := &Alerter{Out: s}
	ctx := context.Background()
	for _, e := range []api.Event{ev(eventStalled, "1", nil), ev(eventStalled, "1", nil), ev(eventPushed, "1", nil), ev(eventStalled, "1", nil)} {
		if err := a.Event(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if s.kinds() != "stalled/1,stalled/1" || s.got[0].Severity != Warning {
		t.Fatalf("got %s", s.kinds())
	}
}

func TestRepeatedFailuresAlertAtTheLimit(t *testing.T) {
	s := &sink{}
	a := &Alerter{Out: s, Rules: Rules{FailureLimit: 2}}
	ctx := context.Background()
	for _, e := range []api.Event{
		ev(eventRetried, "2", map[string]any{"manual": true}), // an operator retry is not a failure
		ev(eventRetried, "2", nil),
		ev(eventNeedsHuman, "2", nil),
		ev(eventRetried, "2", nil), // already alerted
		ev(eventRetried, "3", nil),
	} {
		_ = a.Event(ctx, e)
	}
	if s.kinds() != "failures/2" || s.got[0].Severity != Critical || s.got[0].Title != "Ticket 2 failed 2 times" {
		t.Fatalf("got %s %+v", s.kinds(), s.got)
	}
	_ = a.Event(ctx, ev(eventMerged, "2", nil))
	_ = a.Event(ctx, ev(eventRetried, "2", nil))
	if len(s.got) != 1 {
		t.Fatal("merge did not reset the failure count")
	}
}

func TestBudgetThresholdsAlertOnceEachWithoutNumbers(t *testing.T) {
	s := &sink{}
	a := &Alerter{Out: s}
	board := func(tokens int64, usd float64) api.Board {
		return api.Board{Slots: []api.Slot{{
			Ticket: api.Ticket{ID: "5"},
			Usage:  api.Usage{InputTokens: tokens, CostUSD: usd},
			Budget: api.Budget{Tokens: 1000, USD: 10},
		}}}
	}
	ctx := context.Background()
	for _, b := range []api.Board{board(100, 1), board(850, 1), board(850, 1), board(900, 10.5)} {
		_ = a.Board(ctx, b)
	}
	if s.kinds() != "budget/5,budget/5" || s.got[0].Severity != Warning || s.got[1].Severity != Critical {
		t.Fatalf("got %s", s.kinds())
	}
	if s.got[1].Title != "Ticket 5 reached 100% of its budget" {
		t.Fatalf("title %q", s.got[1].Title)
	}
	_ = a.Board(ctx, api.Board{Slots: []api.Slot{{Ticket: api.Ticket{ID: "6"}, Usage: api.Usage{InputTokens: 1 << 40}}}})
	if len(s.got) != 2 {
		t.Fatal("a ticket with no budget alerted")
	}
}

func TestSensitiveFilesAlert(t *testing.T) {
	s := &sink{}
	a := &Alerter{Out: s}
	o := api.Observation{Ticket: "8", DiffFiles: []string{"README.md", ".env", "svc/.env.local", ".github/workflows/go.yml", "infra/main.tf", "internal/ci.go", "prod.env"}}
	_ = a.Observation(context.Background(), o)
	_ = a.Observation(context.Background(), o)
	var files []string
	for _, m := range s.got {
		files = append(files, m.Text)
	}
	if got := strings.Join(files, ","); got != ".env,svc/.env.local,.github/workflows/go.yml,infra/main.tf,prod.env" {
		t.Fatalf("alerted on %s", got)
	}
}
