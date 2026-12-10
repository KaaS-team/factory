package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/attention"
	"github.com/KaaS-team/factory/internal/dashboard"
	"github.com/KaaS-team/factory/internal/dispatch/shadow"
)

func init() {
	register("dashboard", func() *cobra.Command {
		dash := dashboard.NewCommand()
		attach(dash, func(ctx context.Context, ctl api.Control) context.Context {
			return dashboard.WithControl(ctx, withObserve(ctl, dashboardTracker()))
		})
		pre := dash.PersistentPreRunE
		dash.PersistentPreRunE = func(c *cobra.Command, args []string) error {
			if err := pre(c, args); err != nil {
				return err
			}
			return eeDashboard(c)
		}
		return dash
	}, noTool("a long-running web server; the status tool returns the same board"))
}

// observed is the dashboard's Control: attended, plus the observe runs from the shadow log, each
// beside the human outcome the tracker reports for the same ticket.
type observed struct {
	attended
	log     string
	tracker api.Tracker // nil leaves titles empty and outcomes unknown
}

var (
	_ api.Observed     = observed{}
	_ attention.Lister = observed{}
)

// withObserve wraps ctl with the attention store and the shadow log at shadow.DefaultPath.
func withObserve(ctl api.Control, trk api.Tracker) api.Control {
	return observed{attended: attended{Control: ctl, file: attentionFile}, log: shadow.DefaultPath, tracker: trk}
}

func (o observed) ObserveRuns(ctx context.Context) ([]api.ObserveRun, error) {
	return shadow.ReadRuns(ctx, o.log, o.tracker)
}

// dashboardTracker is the configured tracker the observe page reads human outcomes from, or nil
// when it cannot be built; the page then shows each outcome as not known.
func dashboardTracker() api.Tracker {
	l, err := loadConfig(nil)
	if err != nil {
		return nil
	}
	trk, err := buildTracker(l.Config)
	if err != nil {
		return nil
	}
	return trk
}
