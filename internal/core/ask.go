package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/dispatch/local"
	"github.com/KaaS-team/factory/internal/observe"
	"github.com/KaaS-team/factory/internal/redact"
	"github.com/KaaS-team/factory/internal/review"
	"github.com/KaaS-team/factory/internal/tracker/sanitize"
)

// Asker answers the question an ask ticket holds, from the code and without changing it.
type Asker interface {
	Answer(ctx context.Context, t api.Ticket) (string, error)
}

// KindAnswered is published when an ask ticket's answer is posted and the ticket closed.
const KindAnswered = "answered"

// cite is a file:line reference such as internal/core/ask.go:42 or README.md:3-9.
var cite = regexp.MustCompile(`[\w./-]+\.\w+:\d+`)

// uncited returns the first claim line of answer that cites no file and line. Blank lines, headings
// and lines inside code fences are not claims.
func uncited(answer string) string {
	fence := false
	for _, l := range strings.Split(answer, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "```") {
			fence = !fence
			continue
		}
		if fence || l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !cite.MatchString(l) {
			return l
		}
	}
	return ""
}

// askPass answers every open ask ticket in one read-only stage: one comment with the answer, then the
// ticket is closed. It never dispatches, so no branch or pull request is made. A ticket whose answer
// fails or cites nothing is handed to a human, and one already answered only retries the close.
func (c *Core) askPass(ctx context.Context) {
	at, ok := c.d.Tracker.(observe.AskTracker)
	if c.d.Ask == nil || !ok {
		return
	}
	ts, err := at.Asks(ctx)
	if err != nil {
		c.report(err)
		return
	}
	c.asks = map[api.TicketID]bool{}
	for _, t := range ts {
		c.asks[t.ID] = true
		if c.parked[t.ID] || ctx.Err() != nil {
			continue
		}
		if !c.answered[t.ID] {
			answer, err := c.d.Ask.Answer(ctx, t)
			if err == nil && strings.TrimSpace(answer) == "" {
				err = errors.New("empty answer")
			}
			if err == nil {
				if l := uncited(answer); l != "" {
					err = fmt.Errorf("a claim cites no file:line: %q", l)
				}
			}
			if err != nil {
				c.escalate(ctx, t.ID, "the ask stage gave no answer ("+err.Error()+")")
				continue
			}
			if err := c.d.Tracker.Comment(ctx, t.ID, "**Answer** (read-only ask stage, no branch made)\n\n"+strings.TrimSpace(answer)); err != nil {
				c.report(err)
				continue
			}
			c.answered[t.ID] = true
		}
		if err := at.Close(ctx, t.ID); err != nil {
			c.report(err)
			continue
		}
		delete(c.answered, t.ID)
		c.hub.emit(KindAnswered, t.ID, nil)
	}
}

// AgentAsker runs the ask stage as one session of a coding agent at the read permission level, in a
// throwaway detached worktree of Ref in the repo at Dir and with a scrubbed environment. It refuses
// the answer when the session changed the worktree anyway.
type AgentAsker struct {
	Agent agent.Agent
	Dir   string
	Ref   string // the commit the agent reads; HEAD when empty
}

// Answer runs the question and returns the agent's final message.
func (a AgentAsker) Answer(ctx context.Context, t api.Ticket) (string, error) {
	ref := a.Ref
	if ref == "" {
		ref = "HEAD"
	}
	// Ticket text is untrusted, so the agent never runs in the live checkout: a file it writes lands
	// in a worktree that is deleted on return.
	w, err := review.Detached(ctx, a.Dir, ref)
	if err != nil {
		return "", fmt.Errorf("ask: make the read-only worktree: %w", err)
	}
	defer w.Remove()
	dir := w.Dir()
	before, err := treeState(ctx, dir)
	if err != nil {
		return "", err
	}
	res, err := a.Agent.Run(ctx, agent.Request{Dir: dir, Prompt: askPrompt(t), Permission: agent.PermRead, Env: askEnv(os.Environ())}, func(agent.Event) {})
	if err != nil {
		return "", err
	}
	after, err := treeState(ctx, dir)
	if err != nil {
		return "", err
	}
	if after != before {
		return "", errors.New("the read-only ask stage changed the checkout")
	}
	// An answer that held a credential is refused whole: posting a redacted copy would still show
	// where the agent found one.
	if redact.Strict(res.Text) != res.Text {
		return "", errors.New("the answer held a credential")
	}
	return res.Text, nil
}

// askEnv is the agent session's allow-listed environment (path, home, locale, proxy and the agent's
// own login) with no provider, tracker or other token. The ask stage never pushes, so it also drops
// SSH_AUTH_SOCK.
func askEnv(parent []string) []string {
	var out []string
	for _, kv := range local.ChildEnv(parent, nil) {
		if !strings.HasPrefix(kv, "SSH_AUTH_SOCK=") {
			out = append(out, kv)
		}
	}
	return out
}

// treeState is the checkout's HEAD plus every changed or untracked file, so any write shows.
func treeState(ctx context.Context, dir string) (string, error) {
	head, err := exec.CommandContext(ctx, "git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("ask: read the checkout head: %w", err)
	}
	status, err := exec.CommandContext(ctx, "git", "-C", dir, "status", "--porcelain", "--untracked-files=all").Output()
	if err != nil {
		return "", fmt.Errorf("ask: read the checkout status: %w", err)
	}
	return string(head) + string(status), nil
}

func askPrompt(t api.Ticket) string {
	return "Answer the question in this issue from the code in this repository. Read only: change no file.\n" +
		"Reply in markdown. Every line that states a fact must cite the file and line it rests on as path:line " +
		"(for example internal/core/core.go:42). Leave out anything you cannot cite.\n\n" +
		"# " + sanitize.Prompt(t.Title) + "\n\n" + sanitize.Prompt(t.Body)
}
