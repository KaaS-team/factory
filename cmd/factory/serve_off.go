//go:build !ee

package main

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/serve"
)

// eeServe mounts the enterprise site in `factory serve`; without ee there is none.
func eeServe(context.Context, *serve.Options) error { return nil }

// eeDashboard gives `factory dashboard` the enterprise identity; without ee there is none.
func eeDashboard(*cobra.Command) error { return nil }
