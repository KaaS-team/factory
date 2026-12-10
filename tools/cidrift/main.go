// Command cidrift prints the drift between the staged ci/ workflows and .github/workflows, with the diff
// lines of each staged file that differs. It exits 1 when the comparison cannot run, and with -strict also
// when a staged file has no live copy and no "# cidrift: new" line, or a ci/ copy matches its live file.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/KaaS-team/factory/internal/cidrift"
)

func main() { os.Exit(run(os.Args[1:], ".", os.Stdout, os.Stderr)) }

func run(args []string, root string, out, errw io.Writer) int {
	fs := flag.NewFlagSet("cidrift", flag.ContinueOnError)
	fs.SetOutput(errw)
	strict := fs.Bool("strict", false, "exit 1 when a staged workflow is not live and not marked new, or is left behind")
	if fs.Parse(args) != nil {
		return 2
	}
	ds, err := cidrift.Check(root)
	if err != nil {
		_, _ = fmt.Fprintln(errw, "cidrift:", err)
		return 1
	}
	failed := 0
	for _, d := range ds {
		_, _ = fmt.Fprintln(out, "drift:", d)
		for _, l := range d.Diff {
			_, _ = fmt.Fprintln(out, "  "+l)
		}
		if d.Fails() {
			failed++
		}
	}
	switch {
	case len(ds) == 0:
		_, _ = fmt.Fprintln(out, "cidrift: staged ci/ workflows match .github/workflows")
	case failed > 0 && *strict:
		_, _ = fmt.Fprintf(errw, "cidrift: %d staged file(s) break a rule: add %q to a new one, delete a left-behind copy\n", failed, cidrift.NewNote)
		return 1
	}
	return 0
}
