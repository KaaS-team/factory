package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as the fake agents: FAKE_AGENT picks which one it plays.
func TestMain(m *testing.M) {
	switch os.Getenv("FAKE_AGENT") {
	case "claude":
		fakeClaude(os.Args[1:])
		os.Exit(0)
	case "acp":
		os.Exit(fakeACP(os.Stdin, os.Stdout))
	case "codex":
		os.Exit(fakeCodex(os.Args[1:], os.Stdin))
	}
	os.Exit(m.Run())
}

// fakeReply is what both fakes answer to a prompt, given whether an edit tool was allowed.
func fakeReply(prompt string, resumed, allowed bool) string {
	switch {
	case prompt == "write" && allowed:
		return "write: allowed"
	case prompt == "write":
		return "write: denied"
	case resumed:
		return "resumed: " + prompt
	}
	return "echo: " + prompt
}

// fakeClaude prints the stream-json Claude Code prints, allowing edits unless the mode is plan.
func fakeClaude(args []string) {
	var prompt, mode, resume string
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "-p":
			prompt = args[i+1]
		case "--permission-mode":
			mode = args[i+1]
		case "--resume":
			resume = args[i+1]
		}
	}
	sid := "c-1"
	if resume != "" {
		sid = resume + "-fork"
	}
	reply := fakeReply(prompt, resume != "", mode != "plan")
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{"type": "system", "subtype": "init", "session_id": sid})
	_ = enc.Encode(map[string]any{"type": "assistant", "session_id": sid, "message": map[string]any{"content": []map[string]string{
		{"type": "tool_use", "name": "Edit"}, {"type": "text", "text": reply},
	}}})
	_ = enc.Encode(map[string]any{"type": "result", "subtype": "success", "session_id": sid, "result": reply, "total_cost_usd": 0.01})
}

// fakeCodex prints the JSONL `codex exec --json` prints, reading the prompt from stdin. The
// read-only sandbox refuses the edit.
func fakeCodex(args []string, in *os.File) int {
	if len(args) < 2 || args[0] != "exec" || !slices.Contains(args, "--json") || args[len(args)-1] != "-" {
		return 2
	}
	var sandbox, resume string
	for i := 0; i < len(args)-1; i++ {
		switch args[i] {
		case "--sandbox":
			sandbox = args[i+1]
		case "resume":
			resume = args[i+1]
		}
	}
	b, err := io.ReadAll(in)
	if err != nil || sandbox == "" {
		return 2
	}
	prompt := string(b)
	tid := "x-1"
	if resume != "" {
		tid = resume
	}
	reply := fakeReply(prompt, resume != "", sandbox != "read-only")
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{"type": "thread.started", "thread_id": tid})
	_ = enc.Encode(map[string]any{"type": "turn.started"})
	_ = enc.Encode(map[string]any{"type": "item.started", "item": map[string]string{"id": "i1", "type": "file_change"}})
	_ = enc.Encode(map[string]any{"type": "item.completed", "item": map[string]string{"id": "i2", "type": "agent_message", "text": reply}})
	if prompt == "fail" {
		_ = enc.Encode(map[string]any{"type": "turn.failed", "error": map[string]string{"message": "usage limit"}})
		return 0 // the event alone must fail the run
	}
	_ = enc.Encode(map[string]any{"type": "error", "message": "stream disconnected, retrying"})
	_ = enc.Encode(map[string]any{"type": "turn.completed", "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}})
	return 0
}

// fakeACP is a minimal ACP agent: one session, loadSession, and an edit permission request on "write".
func fakeACP(in *os.File, out *os.File) int {
	sc := bufio.NewScanner(in)
	enc := json.NewEncoder(out)
	resumed := false
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	update := func(sid string, u map[string]any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": u}})
	}
	chunk := func(text string) map[string]any {
		return map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": text}}
	}
	for sc.Scan() {
		var m rpcMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			return 2
		}
		var p struct {
			SessionID string `json:"sessionId"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		_ = json.Unmarshal(m.Params, &p)
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]bool{"loadSession": true}})
		case "session/new":
			reply(m.ID, map[string]string{"sessionId": "a-1"})
		case "session/load":
			resumed = true
			update(p.SessionID, chunk("history that must not be emitted"))
			reply(m.ID, nil)
		case "session/prompt":
			text := p.Prompt[0].Text
			update(p.SessionID, map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "Edit main.go", "kind": "edit"})
			allowed := false
			if text == "write" {
				allowed = fakeAsk(sc, enc)
			}
			update(p.SessionID, chunk(fakeReply(text, resumed, allowed)))
			reply(m.ID, map[string]string{"stopReason": "end_turn"})
		default:
			return 3 // the client sent something the protocol does not have
		}
	}
	return 0
}

// fakeAsk sends session/request_permission for an edit and reports whether the client allowed it.
func fakeAsk(sc *bufio.Scanner, enc *json.Encoder) bool {
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "session/request_permission", "params": map[string]any{
		"sessionId": "a-1", "toolCall": map[string]string{"toolCallId": "t1", "title": "Edit main.go", "kind": "edit"},
		"options": []map[string]string{{"optionId": "yes", "name": "Allow", "kind": "allow_once"}, {"optionId": "no", "name": "Reject", "kind": "reject_once"}},
	}})
	if !sc.Scan() {
		return false
	}
	var r struct {
		Result struct {
			Outcome struct{ Outcome, OptionID string } `json:"outcome"`
		} `json:"result"`
	}
	_ = json.Unmarshal(sc.Bytes(), &r)
	return r.Result.Outcome.Outcome == "selected" && r.Result.Outcome.OptionID == "yes"
}

// conformance holds every adapter to the Agent contract its Capabilities claim.
func conformance(t *testing.T, a Agent) {
	caps := a.Capabilities()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	run := func(t *testing.T, req Request) (Result, []Event, error) {
		t.Helper()
		req.Dir = t.TempDir()
		var evs []Event
		res, err := a.Run(ctx, req, func(e Event) { evs = append(evs, e) })
		return res, evs, err
	}
	var first Result
	t.Run("turn", func(t *testing.T) {
		res, evs, err := run(t, Request{Prompt: "hello", Permission: PermEdit})
		if err != nil {
			t.Fatal(err)
		}
		if res.SessionID == "" || res.StopReason != "end_turn" || res.Text != "echo: hello" {
			t.Fatalf("result = %+v", res)
		}
		if caps.Streams && !slices.Contains(evs, Event{EventText, "echo: hello"}) {
			t.Fatalf("streams but emitted %v", evs)
		}
		if caps.Streams && !slices.ContainsFunc(evs, func(e Event) bool { return e.Kind == EventTool }) {
			t.Fatalf("no tool event in %v", evs)
		}
		if caps.ReportsCost != (res.CostUSD != nil) {
			t.Fatalf("ReportsCost = %v, CostUSD = %v", caps.ReportsCost, res.CostUSD)
		}
		first = res
	})
	t.Run("resume", func(t *testing.T) {
		res, evs, err := run(t, Request{Prompt: "again", Resume: first.SessionID, Permission: PermEdit})
		if !caps.Resumes {
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("resume without the capability: err = %v", err)
			}
			return
		}
		if err != nil || res.Text != "resumed: again" || res.SessionID == "" {
			t.Fatalf("res = %+v, err = %v", res, err)
		}
		for _, e := range evs {
			if strings.Contains(e.Text, "history") {
				t.Fatalf("replayed history was emitted: %v", evs)
			}
		}
	})
	for _, tc := range []struct {
		perm Permission
		want string
	}{{PermRead, "write: denied"}, {PermEdit, "write: allowed"}, {PermFull, "write: allowed"}} {
		t.Run("permission "+string(tc.perm), func(t *testing.T) {
			res, _, err := run(t, Request{Prompt: "write", Permission: tc.perm})
			if !slices.Contains(caps.Permissions, tc.perm) {
				if !errors.Is(err, ErrUnsupported) {
					t.Fatalf("unsupported level ran: err = %v", err)
				}
				return
			}
			if err != nil || res.Text != tc.want {
				t.Fatalf("res = %+v, err = %v, want %q", res, err, tc.want)
			}
		})
	}
	t.Run("unknown permission", func(t *testing.T) {
		if _, _, err := run(t, Request{Prompt: "hello", Permission: "root"}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestConformance(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fake string
		a    Agent
	}{
		{"claude", Claude{Bin: self}},
		{"acp", ACP{ID: "fake", Argv: []string{self}}},
		{"codex", Codex{Bin: self}},
	} {
		t.Run(tc.fake, func(t *testing.T) {
			t.Setenv("FAKE_AGENT", tc.fake)
			conformance(t, tc.a)
		})
	}
}

// TestACPRefusesUnofferedMethods checks the client answers fs and terminal requests with an error,
// since it advertises neither.
func TestACPRefusesUnofferedMethods(t *testing.T) {
	r, w, _ := os.Pipe()
	s := &acpSession{w: w, emit: func(Event) {}, pending: map[int]chan rpcMsg{}}
	s.answer(rpcMsg{ID: raw(7), Method: "fs/write_text_file", Params: raw(map[string]string{"path": "/etc/x"})})
	_ = w.Close()
	var m rpcMsg
	if err := json.NewDecoder(r).Decode(&m); err != nil || m.Error == nil || m.Error.Code != -32601 {
		t.Fatalf("reply = %+v, err = %v", m, err)
	}
}

func TestRegistry(t *testing.T) {
	want := []string{"claude", "codex", "codex-acp", "gemini", "opencode", "cursor"}
	if got := Names(); !slices.Equal(got, want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	for _, n := range want {
		if a, ok := Lookup(n); !ok || a.Binary() == "" {
			t.Fatalf("Lookup(%q) = %v, %v", n, a, ok)
		}
	}
	if _, ok := Lookup("aider"); ok {
		t.Fatal("unknown name found")
	}
	found := Detect(func(bin string) (string, error) {
		if bin == "claude" || bin == "gemini" {
			return "/bin/" + bin, nil
		}
		return "", fmt.Errorf("%s: not found", bin)
	})
	if !slices.Equal(found, []Found{{"claude", "/bin/claude"}, {"gemini", "/bin/gemini"}}) {
		t.Fatalf("Detect = %v", found)
	}
}

func TestClaudeHeadMatchesModes(t *testing.T) {
	got := strings.Join(ClaudeHead("p", "s1", claudeModes[PermRead]), " ")
	if got != "claude -p p --resume s1 --fork-session --output-format stream-json --verbose --permission-mode plan" {
		t.Fatal(got)
	}
}

func TestCodexArgv(t *testing.T) {
	if got := strings.Join(CodexArgv("", PermRead), " "); got != "codex exec --json --skip-git-repo-check --sandbox read-only -" {
		t.Fatal(got)
	}
	if got := strings.Join(CodexArgv("t1", PermFull), " "); got != "codex exec --json --skip-git-repo-check --sandbox danger-full-access resume t1 -" {
		t.Fatal(got)
	}
}

// TestCodexFailedTurn: a turn.failed event is an error that carries the agent's message.
func TestCodexFailedTurn(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_AGENT", "codex")
	_, err = Codex{Bin: self}.Run(context.Background(), Request{Dir: t.TempDir(), Prompt: "fail", Permission: PermRead}, func(Event) {})
	if err == nil || !strings.Contains(err.Error(), "usage limit") {
		t.Fatalf("err = %v", err)
	}
}
