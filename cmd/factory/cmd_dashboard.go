package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/dashboard"
)

func init() {
	register("dashboard", func() *cobra.Command {
		dash := dashboard.NewCommand()
		attach(dash, func(ctx context.Context, ctl api.Control) context.Context {
			return dashboard.WithControl(ctx, withAttention(ctl))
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
