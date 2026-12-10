package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
)

// claudeModes maps a permission level to Claude Code's --permission-mode.
var claudeModes = map[Permission]string{PermRead: "plan", PermEdit: "acceptEdits", PermFull: "bypassPermissions"}

// ClaudeHead is the start of every `claude -p` argv: the prompt, the resume fork, stream-json output
// and the permission mode. The stage preset in internal/dispatch/local appends its own flags to it.
func ClaudeHead(prompt, resume, mode string) []string {
	argv := []string{"claude", "-p", prompt}
	if resume != "" {
		argv = append(argv, "--resume", resume, "--fork-session")
	}
	return append(argv, "--output-format", "stream-json", "--verbose", "--permission-mode", mode)
}

// Claude is the native adapter: it runs `claude -p` and reads its stream-json.
type Claude struct {
	Bin string // replaces "claude"; for tests
}

// Name is "claude".
func (Claude) Name() string { return "claude" }

// Binary is the executable looked up on PATH.
func (c Claude) Binary() string {
	if c.Bin != "" {
		return c.Bin
	}
	return "claude"
}

// Capabilities: Claude Code streams, resumes by forking, takes every level and reports cost.
func (Claude) Capabilities() Capabilities {
	return Capabilities{Streams: true, Resumes: true, Permissions: []Permission{PermRead, PermEdit, PermFull}, ReportsCost: true}
}

// claudeLine is the part of a stream-json line the adapter reads.
type claudeLine struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Message   struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			Name string `json:"name"`
		} `json:"content"`
	} `json:"message"`
	Result  string   `json:"result"`
	IsError bool     `json:"is_error"`
	Total   *float64 `json:"total_cost_usd"`
}

// Run runs one prompt and returns the result line.
func (c Claude) Run(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	if err := check(c.Capabilities(), req); err != nil {
		return Result{}, err
	}
	argv := ClaudeHead(req.Prompt, req.Resume, claudeModes[req.Permission])
	cmd := exec.CommandContext(ctx, c.Binary(), argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("agent claude: %w", err)
	}
	var res Result
	failed := false
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		var l claudeLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		if l.SessionID != "" {
			res.SessionID = l.SessionID
		}
		switch l.Type {
		case "assistant":
			for _, b := range l.Message.Content {
				switch b.Type {
				case "text":
					emit(Event{EventText, b.Text})
				case "tool_use":
					emit(Event{EventTool, b.Name})
				}
			}
		case "result":
			res.Text, res.CostUSD, res.StopReason, failed = l.Result, l.Total, l.Subtype, l.IsError
			if l.Subtype == "success" {
				res.StopReason = "end_turn"
			}
		}
	}
	scanErr := sc.Err()
	if err := cmd.Wait(); err != nil {
		return res, fmt.Errorf("agent claude: %w", err)
	}
	if scanErr != nil {
		return res, fmt.Errorf("agent claude: %w", scanErr)
	}
	if failed {
		return res, fmt.Errorf("agent claude: turn ended with %s", res.StopReason)
	}
	return res, nil
}
