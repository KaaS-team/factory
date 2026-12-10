// Package agent is the seam between the factory and a coding agent CLI. An adapter states what it can
// do (Capabilities) and runs one prompt as a session (Run), after the provider adapter design in
// pingdotgg/t3code. Claude Code and Codex have native adapters; every other agent runs through the
// Agent Client Protocol (ACP). Run does not sandbox the process: the dispatcher that calls it does.
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Permission is how much a session may do without asking a person.
type Permission string

// The permission levels, from least to most.
const (
	PermRead Permission = "read" // read and search only
	PermEdit Permission = "edit" // also edit files; no commands
	PermFull Permission = "full" // also run commands and fetch
)

// Capabilities are what an adapter supports.
type Capabilities struct {
	Streams     bool         // Run emits events while the turn runs
	Resumes     bool         // Request.Resume continues an earlier session
	Permissions []Permission // the levels Request.Permission may take
	ReportsCost bool         // Result.CostUSD is set
}

// Request is one prompt to run as a session.
type Request struct {
	Dir        string
	Prompt     string
	Resume     string // an earlier Result.SessionID; empty starts a new session
	Permission Permission
	Env        []string // the agent process's environment; nil inherits the factory's
}

// EventKind names what an Event carries.
type EventKind string

// The event kinds.
const (
	EventText       EventKind = "text"       // agent message text
	EventTool       EventKind = "tool"       // a tool call, by title
	EventPermission EventKind = "permission" // a permission decision: "allow <title>" or "reject <title>"
)

// Event is one streamed item of a running session.
type Event struct {
	Kind EventKind
	Text string
}

// Result is how a session's turn ended.
type Result struct {
	SessionID  string
	Text       string   // the agent's final message text
	StopReason string   // "end_turn" when the turn finished normally
	CostUSD    *float64 // nil unless Capabilities.ReportsCost
}

// Agent runs prompts on one coding agent CLI. Run calls emit from one goroutine at a time.
type Agent interface {
	Name() string
	Binary() string
	Capabilities() Capabilities
	Run(ctx context.Context, req Request, emit func(Event)) (Result, error)
}

// ErrUnsupported is returned when a request needs a capability the adapter or the agent lacks.
var ErrUnsupported = errors.New("agent: not supported")

// check refuses a request the adapter's capabilities do not cover.
func check(caps Capabilities, req Request) error {
	if !slices.Contains(caps.Permissions, req.Permission) {
		return fmt.Errorf("%w: permission %q", ErrUnsupported, req.Permission)
	}
	if req.Resume != "" && !caps.Resumes {
		return fmt.Errorf("%w: resume", ErrUnsupported)
	}
	return nil
}

// registry is every agent the `agents` config key may name, the native adapters first.
var registry = []Agent{
	Claude{},
	Codex{},
	ACP{ID: "codex-acp", Argv: []string{"codex-acp"}},
	ACP{ID: "gemini", Argv: []string{"gemini", "--experimental-acp"}},
	ACP{ID: "opencode", Argv: []string{"opencode", "acp"}},
	ACP{ID: "cursor", Argv: []string{"cursor-agent", "acp"}},
}

// ACPs lists the registry's ACP agents in registry order.
func ACPs() []ACP {
	var out []ACP
	for _, a := range registry {
		if x, ok := a.(ACP); ok {
			out = append(out, x)
		}
	}
	return out
}

// Names lists the known agent names in registry order.
func Names() []string {
	out := make([]string, len(registry))
	for i, a := range registry {
		out[i] = a.Name()
	}
	return out
}

// Lookup returns the adapter for a name.
func Lookup(name string) (Agent, bool) {
	for _, a := range registry {
		if a.Name() == name {
			return a, true
		}
	}
	return nil, false
}

// Found is an agent whose binary is on PATH.
type Found struct {
	Name, Path string
}

// Detect returns the known agents whose binary lookPath finds, in registry order.
func Detect(lookPath func(string) (string, error)) []Found {
	var out []Found
	for _, a := range registry {
		if p, err := lookPath(a.Binary()); err == nil {
			out = append(out, Found{a.Name(), p})
		}
	}
	return out
}
