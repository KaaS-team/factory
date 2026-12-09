package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/apply"
)

// applyRefused is a proposal the threat scan flagged. It exits 3, apart from a usage error (1), so
// an apply job can tell "refused" from "broken".
type applyRefused struct{ *apply.Refused }

func (applyRefused) ExitCode() int { return 3 }

func init() {
	register("apply", func() *cobra.Command {
		var dir string
		cmd := &cobra.Command{
			Use:   "apply <proposal.json>",
			Short: "Threat-scan an agent's proposal file and write its changes only when the scan is clean",
			Long: "Reads one proposal (task, egress allowlist, changes) strictly, runs the threat scan for secrets,\n" +
				"CI or hook edits, paths that leave the checkout and exfiltration, and writes the changes under\n" +
				"--dir only when the scan finds nothing. A refused proposal writes nothing, prints each finding\n" +
				"and exits 3.",
			Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				f, err := os.Open(args[0])
				if err != nil {
					return err
				}
				defer func() { _ = f.Close() }()
				p, err := apply.Load(f)
				if err != nil {
					return err
				}
				err = apply.Apply(dir, p)
				var r *apply.Refused
				if errors.As(err, &r) {
					for _, fd := range r.Findings {
						_, _ = fmt.Fprintln(cmd.ErrOrStderr(), fd)
					}
					return applyRefused{r}
				}
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "applied %d change(s) for %s\n", len(p.Changes), p.Task)
				return nil
			},
		}
		cmd.Flags().StringVar(&dir, "dir", ".", "checkout to write the changes into")
		return cmd
	}, noTool("the apply job holds write access; an agent that proposes changes must never apply its own proposal"))
}
