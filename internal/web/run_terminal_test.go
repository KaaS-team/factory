package web

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/events"
)

var termAt = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

// out is an output event for run 101.
func out(stream string, seq int, text string) api.Event {
	return events.Output(termAt, "101", events.Chunk{Stream: stream, Seq: seq, Text: text})
}

// An operator's run page renders the run's past output in the terminal pane, as text, with
// colours and secrets gone, and keeps it off the timeline and the event log.
func TestRunPageRendersTerminal(t *testing.T) {
	f := newFleet(t)
	f.Seed("101",
		out(events.Stdout, 0, "\x1b[32mok\x1b[0m  internal/web\n"),
		out(events.Stderr, 1, "<script>x</script> key ghp_"+strings.Repeat("a", 36)+"\n"),
	)
	body := call(t, Handler(f, Options{Operator: true}), "GET", "/runs/101", "", nil).Body.String()
	for _, want := range []string{`data-terminal`, `<span data-stream="stdout">ok  internal/web`, `<span data-stream="stderr">&lt;script&gt;x&lt;/script&gt;`} {
		if !strings.Contains(body, want) {
			t.Errorf("terminal lacks %q", want)
		}
	}
	for _, bad := range []string{"\x1b[", "ghp_aaaa", "<script>x", "data-terminal-empty", "output stream="} {
		if strings.Contains(body, bad) {
			t.Errorf("run page carries %q", bad)
		}
	}

	empty := call(t, Handler(newFleet(t), Options{Operator: true}), "GET", "/runs/101", "", nil).Body.String()
	if !strings.Contains(empty, "data-terminal-empty") || !strings.Contains(empty, "Waiting for the agent to print.") {
		t.Error("an operator's run with no output lacks the empty terminal")
	}
	customer := call(t, Handler(f, Options{}), "GET", "/runs/101", "", nil).Body.String()
	if strings.Contains(customer, "data-terminal") || strings.Contains(customer, "internal/web") {
		t.Error("a customer sees raw agent output")
	}
}

// The run stream carries each output chunk as terminal text in order, after the same cleaning as
// the page; a customer's stream and the board stream carry none.
func TestRunStreamRendersOutput(t *testing.T) {
	f := newFleet(t)
	srv := httptest.NewServer(Handler(f, Options{Operator: true}))
	defer srv.Close()
	push := []api.Event{
		out(events.Stdout, 0, "\x1b[1mbuilding\x1b[0m\r\n"),
		{V: api.EventVersion, Time: termAt, Kind: "pushed", Ticket: "101", Data: map[string]any{"branch": "factory/101-a2"}},
		out(events.Stderr, 1, "FAIL TestX\n"),
	}
	got := readSSE(t, srv, "/runs/101/events", "", f, push, 3)
	if len(got) != 3 {
		t.Fatalf("run stream %v", got)
	}
	var first, third liveEvent
	if json.Unmarshal([]byte(got[0]), &first) != nil || json.Unmarshal([]byte(got[2]), &third) != nil {
		t.Fatalf("not JSON: %v", got)
	}
	if first.Output == nil || *first.Output != (termText{Stream: "stdout", Text: "building\n"}) || first.Log.Text != "" {
		t.Errorf("first chunk %s", got[0])
	}
	if third.Output == nil || *third.Output != (termText{Stream: "stderr", Text: "FAIL TestX\n"}) {
		t.Errorf("second chunk %s", got[2])
	}
	if !strings.Contains(got[1], "pushed branch=factory/101-a2") || strings.Contains(got[1], `"output"`) {
		t.Errorf("a plain event changed shape: %s", got[1])
	}

	cf := newFleet(t)
	csrv := httptest.NewServer(Handler(cf, Options{}))
	defer csrv.Close()
	if got := readSSE(t, csrv, "/runs/101/events", "", cf, push, 1); len(got) != 1 || strings.Contains(got[0], "building") {
		t.Errorf("customer run stream %v", got)
	}
	bf := newFleet(t)
	bsrv := httptest.NewServer(Handler(bf, Options{Operator: true}))
	defer bsrv.Close()
	if got := readSSE(t, bsrv, "/events", "", bf, push, 1); len(got) != 1 || !strings.Contains(got[0], `"pushed"`) {
		t.Errorf("board stream %v", got)
	}
}
