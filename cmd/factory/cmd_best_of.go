package main

import (
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/dispatch/bestof"
	"github.com/KaaS-team/factory/internal/mergeq/wire"
)

func init() {
	register("best-of", bestOfCmd, noTool("runs N coding agents on the operator's machine; an agent starts work with dispatch"))
}

// bestOfAgent resolves an --agent name; tests replace it with fake agents.
var bestOfAgent = func(name string) (agent.Agent, bool) { return agent.Lookup(name) }

// unsafeRef is every character a ticket id may hold that a branch name should not.
var unsafeRef = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// bestOfCmd is `factory best-of <ticket>`: the ready ticket's brief runs on N agents, each in its own
// worktree and branch, the repo gate runs in every worktree, and only the branch whose gate is GREEN
// with the smallest diff is kept.
func bestOfCmd() *cobra.Command {
	var n int
	var names []string
	var base, gateCmd string
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "best-of <ticket>",
		Short: "Run one ready ticket on N agents and keep the branch whose gate is green with the smallest diff",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if n < 1 {
				return errors.New("best-of: --n must be at least 1")
			}
			var pool []agent.Agent
			for _, name := range names {
				a, ok := bestOfAgent(name)
				if !ok {
					return fmt.Errorf("best-of: unknown agent %q (known: %v)", name, agent.Names())
				}
				pool = append(pool, a)
			}
			c, err := control(nil)
			if err != nil {
				return err
			}
			b, err := c.Board(cmd.Context())
			if err != nil {
				return err
			}
			id := api.TicketID(args[0])
			var t *api.Ticket
			for i := range b.Ready {
				if b.Ready[i].ID == id {
					t = &b.Ready[i]
				}
			}
			if t == nil {
				return fmt.Errorf("best-of: ticket %s is not on the ready list", id)
			}
			out, err := bestof.Run(cmd.Context(), bestof.Spec{
				Repo:   ".",
				Base:   base,
				Branch: "factory/" + unsafeRef.ReplaceAllString(string(id), "-") + "-best",
				Prompt: t.Title + "\n\n" + t.Body,
				Agents: bestof.Spread(pool, n),
				Gate:   bestof.Verified(gateCmd, timeout),
			})
			w := cmd.OutOrStdout()
			for _, a := range out.Attempts {
				verdict := "pass"
				if a.Err != nil {
					verdict = a.Err.Error()
				}
				_, _ = fmt.Fprintf(w, "attempt\t%s\t%s\t%d\t%s\n", a.Agent, a.Branch, a.Lines, verdict)
			}
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(w, "kept\t%s\n", out.Attempts[out.Winner].Branch)
			return nil
		},
	}
	cmd.Flags().IntVar(&n, "n", 2, "number of attempts")
	cmd.Flags().StringSliceVar(&names, "agent", []string{"claude"}, "agents the attempts run on, in turn (repeat or comma-separate)")
	cmd.Flags().StringVar(&base, "base", "HEAD", "ref every attempt starts from")
	cmd.Flags().StringVar(&gateCmd, "gate", wire.DefaultGateCommand, "gate command run in each worktree; only a GREEN FACTORY_GATES line passes")
	cmd.Flags().DurationVar(&timeout, "gate-timeout", wire.DefaultGateTimeout, "limit per gate run")
	return cmd
}
