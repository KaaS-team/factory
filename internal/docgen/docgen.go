// Package docgen renders the CLI and config reference documents from the code, deterministically.
package docgen

import (
	"fmt"
	"strings"

	"github.com/KaaS-team/factory/internal/config"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// CLI renders one markdown section per visible command under root, in command-name order, with use, short text and flags.
func CLI(root *cobra.Command) string {
	var b strings.Builder
	b.WriteString("# CLI reference\n\nGenerated from the command tree. Do not edit by hand.\n")
	walk(&b, root)
	return b.String()
}

func walk(b *strings.Builder, c *cobra.Command) {
	fmt.Fprintf(b, "\n## %s\n\n`%s`\n", c.CommandPath(), c.UseLine())
	if c.Short != "" {
		fmt.Fprintf(b, "\n%s\n", c.Short)
	}
	var rows []string
	add := func(f *pflag.Flag) {
		name := "--" + f.Name
		if f.Shorthand != "" {
			name = "-" + f.Shorthand + ", " + name
		}
		rows = append(rows, fmt.Sprintf("| `%s` | %s | `%s` | %s |", name, f.Value.Type(), f.DefValue, f.Usage))
	}
	c.NonInheritedFlags().VisitAll(add)
	if len(rows) > 0 {
		b.WriteString("\n| Flag | Type | Default | Description |\n|---|---|---|---|\n" + strings.Join(rows, "\n") + "\n")
	}
	for _, sub := range c.Commands() {
		if sub.Hidden || !sub.IsAvailableCommand() && sub.Name() != "help" {
			continue
		}
		if sub.Name() == "help" || sub.Name() == "completion" {
			continue
		}
		walk(b, sub)
	}
}

// Config renders every config key from internal/config with its type, default and org-layer rule.
func Config() string {
	var b strings.Builder
	b.WriteString("# Config reference\n\nGenerated from `internal/config`. Do not edit by hand.\n\n")
	b.WriteString("Layers, lowest to highest precedence: ")
	for i, l := range config.Layers() {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(string(l))
	}
	b.WriteString(".\nEach key is a path in `.factory/factory.yaml` and the variable `FACTORY_<KEY>` with dots as underscores.\n")
	b.WriteString("The flags layer has one key: `slots`, set by `factory run --slots`.\n")
	b.WriteString("Keys under `models.` are open: any tier name takes a string. A session's model is the first of: `models.stage_<node>` for its workflow stage, its tier through `models.<tier>`, `models.kind_<label>` for a ticket label, then with `route_by_size` on `models.small`, `models.medium` or `models.large` for the ticket's size, else the built-in size default.\n")
	b.WriteString("Keys under `shadow_modes.` are open: any workflow name takes `off`, `observe` or `on` (no entry is `on`). Observe records what the factory would do and makes no branch or pull request; off dispatches nothing. `factory run` refuses an `off` or `observe` entry that names no workflow in the repo. A layer below the org can only lower a mode (`off`, then `observe`, then `on`). The legacy `shadow: true` means observe for every workflow that is not off. Modes are matched on workflow names, which the repo chooses, so an org that must hold a repo back sets `shadow: true`.\n\n")
	b.WriteString("| Key | Type | Default | Layer rule |\n|---|---|---|---|\n")
	for _, k := range config.Describe() {
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | %s |\n", k.Key, k.Type, k.Default, k.Rule)
	}
	return b.String()
}
