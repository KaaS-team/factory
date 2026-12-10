package local

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/agent"
)

// fakeACPServer is the ACP agent the test binary plays when FAKE_ACP is set: it writes its argv,
// the prompt and its answer to one edit permission request into its working directory, then ends
// the turn with FAKE_ACP_STOP (default end_turn) and exits when stdin closes.
func fakeACPServer(args []string, in io.Reader, out io.Writer) int {
	_ = os.WriteFile("argv.txt", []byte(strings.Join(args, "\n")), 0o644)
	sc := bufio.NewScanner(in)
	enc := json.NewEncoder(out)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Cwd    string `json:"cwd"`
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			return 2
		}
		switch m.Method {
		case "initialize":
			reply(m.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]bool{}})
		case "session/new":
			// Compare resolved paths: on macOS the temp dir is a symlink (/var to /private/var).
			wd, _ := os.Getwd()
			got, _ := filepath.EvalSymlinks(m.Params.Cwd)
			if want, _ := filepath.EvalSymlinks(wd); got != want {
				return 4 // the client must name the directory the agent runs in
			}
			reply(m.ID, map[string]string{"sessionId": "s-1"})
		case "session/prompt":
			_ = os.WriteFile("prompt.txt", []byte(m.Params.Prompt[0].Text), 0o644)
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "session/request_permission", "params": map[string]any{
				"sessionId": "s-1", "toolCall": map[string]string{"toolCallId": "t1", "title": "Edit main.go", "kind": "edit"},
				"options": []map[string]string{{"optionId": "yes", "kind": "allow_once"}, {"optionId": "no", "kind": "reject_once"}},
			}})
			if !sc.Scan() {
				return 5
			}
			_ = os.WriteFile("perm.txt", sc.Bytes(), 0o644)
			stop := os.Getenv("FAKE_ACP_STOP")
			if stop == "" {
				stop = "end_turn"
			}
			reply(m.ID, map[string]string{"stopReason": stop})
		default:
			return 3
		}
	}
	return 0
}

// acpScript is an agent binary that runs this test binary as the fake ACP server.
func acpScript(t *testing.T, env string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return script(t, env+" FAKE_ACP=1 exec '"+exe+"' \"$@\"\n")
}

// Naming an ACP agent first in `agents` starts the dispatcher, and a stage runs through the ACP
// client: the agent starts with its ACP argv, gets the brief's prompt as session/prompt, and its
// edit request is allowed in a build stage. Every ACP agent in the registry is walked.
func TestACPAgentRunsStage(t *testing.T) {
	for _, a := range agent.ACPs() {
		t.Run(a.ID, func(t *testing.T) {
			wt := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			d, err := New(ctx, Config{Worktrees: dirWorktrees{wt}, Binary: acpScript(t, ""), Environ: []string{"PATH=" + os.Getenv("PATH")}, Agent: a.ID})
			if err != nil {
				t.Fatalf("start-up: %v", err)
			}
			s, err := d.Dispatch(context.Background(), bf)
			if err != nil {
				t.Fatal(err)
			}
			wait(t, d, s)
			if got, want := read(t, filepath.Join(wt, "argv.txt")), strings.Join(a.Argv[1:], "\n"); got != want {
				t.Errorf("argv = %q, want %q", got, want)
			}
			if p := read(t, filepath.Join(wt, "prompt.txt")); !strings.Contains(p, bf.Name) {
				t.Errorf("prompt %q does not name the brief %s", p, bf.Name)
			}
			if perm := read(t, filepath.Join(wt, "perm.txt")); !strings.Contains(perm, `"optionId":"yes"`) {
				t.Errorf("build stage did not allow the edit: %s", perm)
			}
		})
	}
}

// The -plan preset answers the same edit request with a reject.
func TestACPPlanRejectsEdits(t *testing.T) {
	wt := t.TempDir()
	d, err := New(t.Context(), Config{Worktrees: dirWorktrees{wt}, Binary: acpScript(t, ""), Environ: []string{"PATH=" + os.Getenv("PATH")}, Agent: "gemini-plan"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.Dispatch(context.Background(), bf)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, d, s)
	if perm := read(t, filepath.Join(wt, "perm.txt")); !strings.Contains(perm, `"optionId":"no"`) {
		t.Errorf("plan stage did not reject the edit: %s", perm)
	}
}

// A turn that ends with any stop reason but end_turn fails the run, though the agent exits 0.
func TestACPTurnMustEnd(t *testing.T) {
	d, err := New(t.Context(), Config{Worktrees: dirWorktrees{t.TempDir()}, Binary: acpScript(t, "FAKE_ACP_STOP=refusal"), Environ: []string{"PATH=" + os.Getenv("PATH")}, Agent: "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.Dispatch(context.Background(), bf)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Wait(t.Context(), s); err == nil || !strings.Contains(err.Error(), `stop reason "refusal"`) {
		t.Fatalf("err = %v", err)
	}
}
