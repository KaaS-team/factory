package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
)

// acpVersion is the Agent Client Protocol version this client speaks.
const acpVersion = 1

// ACP runs an agent that speaks the Agent Client Protocol on stdio: JSON-RPC 2.0, one message per line.
// The client offers no file system or terminal methods, so the agent does its own I/O and asks
// session/request_permission before a tool call; the answer follows Request.Permission.
type ACP struct {
	ID   string
	Argv []string // the command that starts the agent in ACP mode
}

// Name is the config name.
func (a ACP) Name() string { return a.ID }

// Binary is the executable looked up on PATH.
func (a ACP) Binary() string { return a.Argv[0] }

// Capabilities: ACP streams session/update and takes every level; resume needs the agent to advertise
// loadSession, else Run returns ErrUnsupported. The protocol carries no cost.
func (ACP) Capabilities() Capabilities {
	return Capabilities{Streams: true, Resumes: true, Permissions: []Permission{PermRead, PermEdit, PermFull}}
}

// permitted lists the ACP tool kinds each level allows without a person.
var permitted = map[Permission][]string{
	PermRead: {"read", "search", "think"},
	PermEdit: {"read", "search", "think", "edit"},
}

func allows(p Permission, kind string) bool {
	return p == PermFull || slices.Contains(permitted[p], kind)
}

// Run starts the agent, opens or loads a session, sends the prompt and waits for its stop reason.
func (a ACP) Run(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	if err := check(a.Capabilities(), req); err != nil {
		return Result{}, err
	}
	cwd, err := filepath.Abs(req.Dir)
	if err != nil {
		return Result{}, err
	}
	cmd := exec.CommandContext(ctx, a.Argv[0], a.Argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = req.Env
	in, err := cmd.StdinPipe()
	if err != nil {
		return Result{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("agent %s: %w", a.ID, err)
	}
	res, err := a.Drive(ctx, out, in, cwd, req, emit)
	_ = in.Close()
	if err != nil {
		_ = cmd.Process.Kill() // a protocol error leaves the agent waiting for input that never comes
	}
	if werr := cmd.Wait(); err == nil && werr != nil {
		err = werr
	}
	if err != nil {
		return res, fmt.Errorf("agent %s: %w", a.ID, err)
	}
	return res, nil
}

// Drive runs one turn with an agent already started in ACP mode: r is its stdout, w its stdin and cwd
// its absolute working directory. It reads r to EOF in the background and leaves w open. Run is Drive
// on a process Run starts; the local dispatcher drives a process it started in its own sandbox.
func (a ACP) Drive(ctx context.Context, r io.Reader, w io.Writer, cwd string, req Request, emit func(Event)) (Result, error) {
	if err := check(a.Capabilities(), req); err != nil {
		return Result{}, err
	}
	s := &acpSession{w: w, perm: req.Permission, emit: emit, pending: map[int]chan rpcMsg{}}
	go s.read(r)
	return s.turn(ctx, cwd, req)
}

// turn is the protocol exchange of one Run.
func (s *acpSession) turn(ctx context.Context, cwd string, req Request) (Result, error) {
	var init struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities struct {
			LoadSession bool `json:"loadSession"`
		} `json:"agentCapabilities"`
	}
	noIO := map[string]any{"fs": map[string]bool{"readTextFile": false, "writeTextFile": false}, "terminal": false}
	if err := s.call(ctx, "initialize", map[string]any{"protocolVersion": acpVersion, "clientCapabilities": noIO}, &init); err != nil {
		return Result{}, err
	}
	if init.ProtocolVersion != acpVersion {
		return Result{}, fmt.Errorf("%w: protocol version %d", ErrUnsupported, init.ProtocolVersion)
	}
	res := Result{SessionID: req.Resume}
	if req.Resume != "" {
		if !init.AgentCapabilities.LoadSession {
			return res, fmt.Errorf("%w: the agent cannot load a session", ErrUnsupported)
		}
		s.mute(true) // session/load replays the history as updates; they are not this turn
		err := s.call(ctx, "session/load", map[string]any{"sessionId": req.Resume, "cwd": cwd, "mcpServers": []any{}}, nil)
		s.mute(false)
		if err != nil {
			return res, err
		}
	} else {
		var n struct {
			SessionID string `json:"sessionId"`
		}
		if err := s.call(ctx, "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}}, &n); err != nil {
			return res, err
		}
		res.SessionID = n.SessionID
	}
	var p struct {
		StopReason string `json:"stopReason"`
	}
	prompt := []map[string]string{{"type": "text", "text": req.Prompt}}
	err := s.call(ctx, "session/prompt", map[string]any{"sessionId": res.SessionID, "prompt": prompt}, &p)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		_ = s.send(rpcMsg{Method: "session/cancel", Params: raw(map[string]string{"sessionId": res.SessionID})})
	}
	s.mu.Lock()
	res.Text, res.StopReason = s.text, p.StopReason
	s.mu.Unlock()
	return res, err
}

// rpcMsg is one JSON-RPC 2.0 message in either direction.
type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v) // the values here always encode
	return b
}

// acpSession is the client side of one connection; mu guards pending, muted and text.
type acpSession struct {
	w       io.Writer
	wmu     sync.Mutex
	perm    Permission
	emit    func(Event)
	mu      sync.Mutex
	next    int
	pending map[int]chan rpcMsg
	muted   bool
	text    string
	readErr error
}

func (s *acpSession) mute(on bool) {
	s.mu.Lock()
	s.muted = on
	s.mu.Unlock()
}

func (s *acpSession) send(m rpcMsg) error {
	m.JSONRPC = "2.0"
	b := append(raw(m), '\n')
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err := s.w.Write(b)
	return err
}

// call sends a request and waits for its response, the read loop ending, or ctx.
func (s *acpSession) call(ctx context.Context, method string, params, out any) error {
	s.mu.Lock()
	if s.readErr != nil { // the read loop has ended and would never answer
		s.mu.Unlock()
		return fmt.Errorf("%s: connection closed: %w", method, s.readErr)
	}
	s.next++
	id, ch := s.next, make(chan rpcMsg, 1)
	s.pending[id] = ch
	s.mu.Unlock()
	if err := s.send(rpcMsg{ID: raw(id), Method: method, Params: raw(params)}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case m, ok := <-ch:
		if !ok {
			return fmt.Errorf("%s: connection closed: %w", method, s.readErr)
		}
		if m.Error != nil {
			return fmt.Errorf("%s: %s (%d)", method, m.Error.Message, m.Error.Code)
		}
		if out == nil || len(m.Result) == 0 {
			return nil
		}
		return json.Unmarshal(m.Result, out)
	}
}

// read dispatches every line the agent writes until it closes stdout.
func (s *acpSession) read(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		var m rpcMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch {
		case m.Method == "session/update":
			s.update(m.Params)
		case m.Method != "" && m.ID != nil:
			s.answer(m)
		case m.Method == "":
			s.deliver(m)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readErr = sc.Err()
	if s.readErr == nil {
		s.readErr = io.EOF
	}
	for id, ch := range s.pending {
		close(ch)
		delete(s.pending, id)
	}
}

func (s *acpSession) deliver(m rpcMsg) {
	id, err := strconv.Atoi(string(m.ID))
	if err != nil {
		return
	}
	s.mu.Lock()
	ch := s.pending[id]
	delete(s.pending, id)
	s.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

// update emits the message chunks and tool calls of the running turn.
func (s *acpSession) update(params json.RawMessage) {
	var p struct {
		Update struct {
			Kind    string `json:"sessionUpdate"`
			Title   string `json:"title"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	}
	s.mu.Lock()
	muted := s.muted
	s.mu.Unlock()
	if muted || json.Unmarshal(params, &p) != nil {
		return
	}
	switch u := p.Update; u.Kind {
	case "agent_message_chunk":
		if u.Content.Type == "text" {
			s.mu.Lock()
			s.text += u.Content.Text
			s.mu.Unlock()
			s.emit(Event{EventText, u.Content.Text})
		}
	case "tool_call":
		s.emit(Event{EventTool, u.Title})
	}
}

// acpOption is one choice a permission request offers.
type acpOption struct {
	OptionID string `json:"optionId"`
	Kind     string `json:"kind"`
}

// answer replies to a request from the agent. Only session/request_permission is offered.
func (s *acpSession) answer(m rpcMsg) {
	if m.Method != "session/request_permission" {
		_ = s.send(rpcMsg{ID: m.ID, Error: &rpcError{-32601, "method not found: " + m.Method}})
		return
	}
	var p struct {
		ToolCall struct {
			Title string `json:"title"`
			Kind  string `json:"kind"`
		} `json:"toolCall"`
		Options []acpOption `json:"options"`
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		_ = s.send(rpcMsg{ID: m.ID, Error: &rpcError{-32602, err.Error()}})
		return
	}
	verb, kinds := "reject", []string{"reject_once", "reject_always"}
	if allows(s.perm, p.ToolCall.Kind) {
		verb, kinds = "allow", []string{"allow_once", "allow_always"}
	}
	outcome := map[string]string{"outcome": "cancelled"}
	for _, k := range kinds {
		if i := slices.IndexFunc(p.Options, func(o acpOption) bool { return o.Kind == k }); i >= 0 {
			outcome = map[string]string{"outcome": "selected", "optionId": p.Options[i].OptionID}
			break
		}
	}
	s.mu.Lock()
	muted := s.muted
	s.mu.Unlock()
	if !muted {
		s.emit(Event{EventPermission, verb + " " + p.ToolCall.Title})
	}
	_ = s.send(rpcMsg{ID: m.ID, Result: raw(map[string]any{"outcome": outcome})})
}
