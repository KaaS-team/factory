package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// codexSandboxes maps a permission level to `codex exec --sandbox`. Codex has no level that edits
// without running commands: at PermEdit it runs commands inside its workspace-write sandbox, which
// writes only under the working directory and has no network.
var codexSandboxes = map[Permission]string{PermRead: "read-only", PermEdit: "workspace-write", PermFull: "danger-full-access"}

// CodexArgv is the `codex exec` argv for one turn. The prompt goes on stdin (the trailing "-"), so it
// never shows in a process listing. Resume continues the earlier thread in place.
func CodexArgv(resume string, perm Permission) []string {
	argv := []string{"codex", "exec", "--json", "--skip-git-repo-check", "--sandbox", codexSandboxes[perm]}
	if resume != "" {
		argv = append(argv, "resume", resume)
	}
	return append(argv, "-")
}

// Codex is the native Codex adapter: it runs `codex exec --json` and reads its JSONL events, with no
// ACP bridge in between.
type Codex struct {
	Bin string // replaces "codex"; for tests
}

// Name is "codex".
func (Codex) Name() string { return "codex" }

// Binary is the executable looked up on PATH.
func (c Codex) Binary() string {
	if c.Bin != "" {
		return c.Bin
	}
	return "codex"
}

// Capabilities: Codex streams, resumes a thread and takes every level; its events carry token
// usage but no cost.
func (Codex) Capabilities() Capabilities {
	return Capabilities{Streams: true, Resumes: true, Permissions: []Permission{PermRead, PermEdit, PermFull}}
}

// codexLine is the part of a `codex exec --json` event the adapter reads.
type codexLine struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Message  string `json:"message"`
	Item     struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Command string `json:"command"`
	} `json:"item"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

// codexTool is the title an item gets as an EventTool, or "" when the item is not a tool call.
func codexTool(l codexLine) string {
	switch l.Item.Type {
	case "command_execution":
		return "command " + l.Item.Command
	case "file_change", "mcp_tool_call", "web_search":
		return l.Item.Type
	}
	return ""
}

// Run runs one prompt and returns the last agent message.
func (c Codex) Run(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	if err := check(c.Capabilities(), req); err != nil {
		return Result{}, err
	}
	argv := CodexArgv(req.Resume, req.Permission)
	cmd := exec.CommandContext(ctx, c.Binary(), argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Env = req.Env
	cmd.Stdin = strings.NewReader(req.Prompt)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("agent codex: %w", err)
	}
	res := Result{SessionID: req.Resume}
	var failure string
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64*1024), 16<<20)
	for sc.Scan() {
		var l codexLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.Type {
		case "thread.started":
			res.SessionID = l.ThreadID
		case "item.started":
			if t := codexTool(l); t != "" {
				emit(Event{EventTool, t})
			}
		case "item.completed":
			if l.Item.Type == "agent_message" {
				res.Text = l.Item.Text
				emit(Event{EventText, l.Item.Text})
			}
		case "turn.completed":
			// Codex also sends "error" for failures it retries, so a finished turn drops them.
			res.StopReason, failure = "end_turn", ""
		case "turn.failed":
			res.StopReason, failure = "failed", l.Error.Message
		case "error":
			failure = l.Message
		}
	}
	scanErr := sc.Err()
	if err := cmd.Wait(); err != nil {
		return res, fmt.Errorf("agent codex: %w", err)
	}
	if scanErr != nil {
		return res, fmt.Errorf("agent codex: %w", scanErr)
	}
	if failure != "" || res.StopReason != "end_turn" {
		return res, fmt.Errorf("agent codex: turn did not finish: %s", failure)
	}
	return res, nil
}
