// Package events defines the raw agent output stream, carried on the api.Event contract.
//
// A runner that captures what an agent prints publishes it as events of kind "output", one
// event per chunk, in order. Clients read them back with Parse. The shape below is part of
// api.EventVersion 2: a change to it is a version bump.
package events

import (
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/KaaS-team/factory/internal/api"
)

// KindOutput is a chunk of raw agent output. Data: stream, seq, text.
const KindOutput = "output"

// The streams a chunk may come from.
const (
	Stdout = "stdout"
	Stderr = "stderr"
)

// MaxChunk is the most text, in bytes, one output event carries. Split cuts longer text.
const MaxChunk = 8 << 10

// Chunk is one piece of output. Seq counts chunks within a ticket's attempt from 0, so a client
// can tell a gap (a dropped subscriber) from a pause.
type Chunk struct {
	Stream string
	Seq    int
	Text   string
}

// Output is the event for one chunk.
func Output(now time.Time, id api.TicketID, c Chunk) api.Event {
	return api.Event{V: api.EventVersion, Time: now, Kind: KindOutput, Ticket: id,
		Data: map[string]any{"stream": c.Stream, "seq": c.Seq, "text": c.Text}}
}

// Split cuts text into chunks of at most MaxChunk bytes, never inside a UTF-8 rune, numbered
// from seq. Empty text gives no chunks.
func Split(stream string, seq int, text string) []Chunk {
	var out []Chunk
	for text != "" {
		n := min(len(text), MaxChunk)
		for n < len(text) && n > 0 && !utf8.RuneStart(text[n]) {
			n--
		}
		out = append(out, Chunk{Stream: stream, Seq: seq, Text: text[:n]})
		text, seq = text[n:], seq+1
	}
	return out
}

// ErrNotOutput is Parse on an event of another kind.
var ErrNotOutput = errors.New("events: not an output event")

// Parse reads a chunk back from an output event, whether built by Output or decoded from JSON.
func Parse(e api.Event) (Chunk, error) {
	if e.Kind != KindOutput {
		return Chunk{}, ErrNotOutput
	}
	if e.V != api.EventVersion {
		return Chunk{}, fmt.Errorf("events: output event version %d, want %d", e.V, api.EventVersion)
	}
	var c Chunk
	stream, _ := e.Data["stream"].(string)
	if stream != Stdout && stream != Stderr {
		return Chunk{}, fmt.Errorf("events: output stream %q", stream)
	}
	text, ok := e.Data["text"].(string)
	if !ok {
		return Chunk{}, errors.New("events: output event has no text")
	}
	switch s := e.Data["seq"].(type) {
	case int:
		c.Seq = s
	case float64: // decoded from JSON
		if s != float64(int(s)) || s < 0 {
			return Chunk{}, fmt.Errorf("events: output seq %v", s)
		}
		c.Seq = int(s)
	default:
		return Chunk{}, fmt.Errorf("events: output seq %v", e.Data["seq"])
	}
	if c.Seq < 0 {
		return Chunk{}, fmt.Errorf("events: output seq %d", c.Seq)
	}
	c.Stream, c.Text = stream, text
	return c, nil
}

// ansi matches terminal control sequences: CSI (colours, cursor moves), OSC (titles,
// links), charset picks and two-byte escapes.
var ansi = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[@-_]`)

// Plain is text with terminal control sequences and carriage returns removed, for a view that
// shows output as text.
func Plain(text string) string {
	text = ansi.ReplaceAllString(text, "")
	b := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		if c := text[i]; c == '\r' || (c < 0x20 && c != '\n' && c != '\t') || c == 0x7f {
			continue
		}
		b = append(b, text[i])
	}
	return string(b)
}

// Relay carries chunks from a runner to the publisher connected after it was built: the
// dispatcher is made before the core that publishes its output. Send before Connect drops the chunk.
type Relay struct {
	mu sync.Mutex
	to func(api.TicketID, Chunk)
}

// Connect sets where Send delivers.
func (r *Relay) Connect(to func(api.TicketID, Chunk)) {
	r.mu.Lock()
	r.to = to
	r.mu.Unlock()
}

// Send delivers one chunk of a ticket's output to the connected publisher, if any.
func (r *Relay) Send(id api.TicketID, c Chunk) {
	r.mu.Lock()
	to := r.to
	r.mu.Unlock()
	if to != nil {
		to(id, c)
	}
}
