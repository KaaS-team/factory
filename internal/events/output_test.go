package events

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/KaaS-team/factory/internal/api"
)

// The wire shape of an output event is the contract: this exact line is what a v2 client reads.
// A change here is an api.EventVersion bump.
func TestOutputEventSchema(t *testing.T) {
	if api.EventVersion != 2 {
		t.Fatalf("api.EventVersion = %d; the output kind is version 2", api.EventVersion)
	}
	at := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	e := Output(at, "768", Chunk{Stream: Stderr, Seq: 3, Text: "go test ./...\n"})
	got, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"v":2,"time":"2026-12-03T09:00:00Z","kind":"output","ticket":"768","data":{"seq":3,"stream":"stderr","text":"go test ./...\n"}}`
	if string(got) != want {
		t.Errorf("wire shape\n got %s\nwant %s", got, want)
	}
	var back api.Event
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatal(err)
	}
	c, err := Parse(back)
	if err != nil || c != (Chunk{Stream: Stderr, Seq: 3, Text: "go test ./...\n"}) {
		t.Errorf("round trip: %+v %v", c, err)
	}
}

func TestParseRejects(t *testing.T) {
	ok := func() api.Event { return Output(time.Time{}, "1", Chunk{Stream: Stdout, Text: "x"}) }
	cases := map[string]func(*api.Event){
		"other kind":   func(e *api.Event) { e.Kind = "pushed" },
		"old version":  func(e *api.Event) { e.V = 1 },
		"bad stream":   func(e *api.Event) { e.Data["stream"] = "tty" },
		"no text":      func(e *api.Event) { delete(e.Data, "text") },
		"text not str": func(e *api.Event) { e.Data["text"] = 7 },
		"no seq":       func(e *api.Event) { delete(e.Data, "seq") },
		"neg seq":      func(e *api.Event) { e.Data["seq"] = -1 },
		"frac seq":     func(e *api.Event) { e.Data["seq"] = 1.5 },
	}
	for name, mut := range cases {
		e := ok()
		mut(&e)
		if _, err := Parse(e); err == nil {
			t.Errorf("%s: parsed", name)
		}
	}
	if _, err := Parse(ok()); err != nil {
		t.Errorf("valid event: %v", err)
	}
}

func TestSplitKeepsRunesAndOrder(t *testing.T) {
	text := strings.Repeat("é", MaxChunk) // 2 bytes each, so the cut lands mid-rune
	cs := Split(Stdout, 5, text)
	var joined strings.Builder
	for i, c := range cs {
		if c.Seq != 5+i || c.Stream != Stdout || len(c.Text) > MaxChunk || !utf8.ValidString(c.Text) {
			t.Fatalf("chunk %d: seq %d len %d valid %v", i, c.Seq, len(c.Text), utf8.ValidString(c.Text))
		}
		joined.WriteString(c.Text)
	}
	if joined.String() != text || len(cs) != 2 {
		t.Errorf("split into %d chunks, rejoined equal %v", len(cs), joined.String() == text)
	}
	if Split(Stdout, 0, "") != nil {
		t.Error("empty text gave chunks")
	}
}

func TestPlainStripsControl(t *testing.T) {
	in := "\x1b[1;32mok\x1b[0m  pkg\r\n\x1b]0;title\x07done\x1b(B\ttab\x00\n"
	if got, want := Plain(in), "ok  pkg\ndone\ttab\n"; got != want {
		t.Errorf("Plain = %q, want %q", got, want)
	}
}
