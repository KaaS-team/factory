package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/audit"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/manager"
	"github.com/KaaS-team/factory/internal/mergeq/wire"
	"github.com/KaaS-team/factory/internal/observe"
	"github.com/KaaS-team/factory/internal/observe/ghsource"
)

func init() {
	register("manage", manageCmd)
}

// auditPort writes manager actions to the factory audit log.
type auditPort struct{}

func (auditPort) Record(ctx context.Context, action, ticket, detail string, err error) {
	audit.Record(ctx, action, detail, ticket, err)
}

// managePort is the manager's view of the runs. With the GitHub tracker it also finds each run's
// pull request and reads its build report through wire.Facts, the reader the landing guard uses, so
// the agent is steered on the same check that holds the merge.
func managePort(c config.Config, ctl api.Control, out io.Writer) (manager.ControlPort, error) {
	p := manager.ControlPort{C: ctl, Out: out}
	if c.Tracker != "github" {
		return p, nil
	}
	g, err := newGitHubConn(c)
	if err != nil {
		return p, err
	}
	client, err := g.client()
	if err != nil {
		return p, err
	}
	src := ghsource.New(client, g.owner, g.repo, c.Base)
	p.PR = func(ctx context.Context, ticket string, attempt int) (int, error) {
		pr, found, err := src.PullRequest(ctx, observe.WorkBranch(api.TicketID(ticket), attempt))
		if err != nil || !found || !pr.Open {
			return 0, err
		}
		return pr.Number, nil
	}
	p.Reports = wire.Facts{Client: client, Owner: g.owner, Repo: g.repo}
	return p, nil
}

func manageCmd() *cobra.Command {
	var every, stall, restart time.Duration
	var once bool
	cmd := &cobra.Command{
		Use:   "manage",
		Short: "Watch active runs: nudge or restart stalled ones, handle failing CI, feed review comments back",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			l, err := loadConfig(nil)
			if err != nil {
				return err
			}
			c, err := newControl(l.Config)
			if err != nil {
				return err
			}
			p, err := managePort(l.Config, c, cmd.OutOrStdout())
			if err != nil {
				return err
			}
			m := manager.New(manager.Config{Interval: every, StallAfter: stall, RestartAt: restart}, p, p, auditPort{})
			if once {
				return m.Pass(cmd.Context())
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "factory manage: every %s\n", every)
			if err := m.Run(ctx); ctx.Err() == nil {
				return err
			}
			return nil
		},
	}
	cmd.Flags().DurationVar(&every, "every", 5*time.Minute, "time between passes")
	cmd.Flags().DurationVar(&stall, "stall-after", 30*time.Minute, "no progress for this long: send a nudge")
	cmd.Flags().DurationVar(&restart, "restart-after", 2*time.Hour, "no progress for this long: queue a new attempt (0 = never)")
	cmd.Flags().BoolVar(&once, "once", false, "run one pass and exit")
	return cmd
}
