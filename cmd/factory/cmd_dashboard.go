package main

import (
	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/dashboard"
)

func init() {
	register("dashboard", func() *cobra.Command {
		dash := dashboard.NewCommand()
		attach(dash, dashboard.WithControl)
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
