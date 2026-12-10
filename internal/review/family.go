package review

import (
	"context"
	"fmt"
	"slices"

	"github.com/KaaS-team/factory/internal/agent"
)

// families maps an agent name to the model family behind it. An agent that can run any vendor's
// model (opencode, cursor) has no fixed family and is left out, so it is never picked as "other".
var families = map[string]string{
	"claude":    "anthropic",
	"codex":     "openai",
	"codex-acp": "openai",
	"gemini":    "google",
}

// Family is the model family of a named agent, or "" when the agent has no fixed one.
func Family(name string) string { return families[name] }

// Fresh runs every review as a new session of an agent: no resume, so it carries nothing from the
// build session, and read permission, so it can only report.
type Fresh struct {
	Agent agent.Agent
}

// Run returns the agent's final message.
func (f Fresh) Run(ctx context.Context, dir, prompt string) (string, error) {
	res, err := f.Agent.Run(ctx, agent.Request{Dir: dir, Prompt: prompt, Permission: agent.PermRead}, func(agent.Event) {})
	return res.Text, err
}

// claudeReviewer is the agent a non-Claude builder's work is reviewed by when it is installed.
const claudeReviewer = "claude"

// OtherFamily picks the reviewer for Runner.Second as a fresh session: claude when the builder is
// outside the anthropic family and claude is installed, else the first installed agent whose model
// family differs from the builder's. installed is in preference order. A builder with no fixed family
// cannot be told apart from anything, so it gets an error rather than a guess.
func OtherFamily(builder string, installed []string) (Fresh, error) {
	mine := Family(builder)
	if mine == "" {
		return Fresh{}, fmt.Errorf("review: agent %q has no fixed model family to differ from", builder)
	}
	if mine != Family(claudeReviewer) && slices.Contains(installed, claudeReviewer) {
		installed = append([]string{claudeReviewer}, installed...)
	}
	for _, n := range installed {
		if f := Family(n); f != "" && f != mine {
			if a, ok := agent.Lookup(n); ok {
				return Fresh{Agent: a}, nil
			}
		}
	}
	return Fresh{}, fmt.Errorf("review: no installed agent outside the %s family to review %s's work", mine, builder)
}
