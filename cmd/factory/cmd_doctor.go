package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/cidrift"
	"github.com/KaaS-team/factory/internal/dispatch/k8s"
	"github.com/KaaS-team/factory/internal/firstrun"
	"github.com/KaaS-team/factory/internal/graph"
)

func init() {
	register("doctor", doctorCmd)
}

// checkStatus is the outcome of one doctor check.
type checkStatus string

const (
	statusPass checkStatus = "pass"
	statusWarn checkStatus = "warn"
	statusFail checkStatus = "fail"
)

// checkRow is one doctor result: what was checked, how it went and how to fix it.
type checkRow struct {
	Name   string
	Status checkStatus
	Detail string
	Fix    string
}

// runChecks runs every doctor check against the current PATH and environment.
func runChecks() []checkRow {
	rows := []checkRow{
		onPath("git", statusFail, "install git: https://git-scm.com/downloads"),
		ghCheck(),
		onPath("claude", statusFail, "install Claude Code and put `claude` on PATH"),
		onPath("go", statusWarn, "install Go 1.26 or newer to build from source"),
		auditorCheck(),
	}
	if _, err := loadConfig(nil); err != nil {
		rows = append(rows, checkRow{"config", statusFail, err.Error(), "fix .factory/factory.yaml or the FACTORY_* variables"})
	} else {
		rows = append(rows, checkRow{Name: "config", Status: statusPass, Detail: "loads"})
	}
	if l, err := loadConfig(nil); err == nil {
		if r, ok := dispatcherCheck(l.Config.Dispatcher); ok {
			rows = append(rows, r)
		}
		rows = append(rows, agentsCheck(l.Config.Agents, exec.LookPath), notifyCheck(l.Config.Notify, os.Getenv))
	}
	if r, ok := workflowsCheck("."); ok {
		rows = append(rows, r)
	}
	rows = append(rows, ciDriftCheck("."))
	return append(rows, envCheck(os.Environ()))
}

// workflowsCheck fails when a file in the repo's .factory/workflows does not load, so a typo shows up
// here and not when a ticket reaches it. A repo with no such directory has no row.
func workflowsCheck(root string) (checkRow, bool) {
	dir := filepath.Join(root, ".factory", "workflows")
	if _, err := os.Stat(dir); err != nil {
		return checkRow{}, false
	}
	gs, err := graph.LoadDir(dir)
	if err != nil {
		return checkRow{"workflows", statusFail, err.Error(), "fix the named file under .factory/workflows"}, true
	}
	return checkRow{Name: "workflows", Status: statusPass, Detail: fmt.Sprintf("%d load", len(gs))}, true
}

// ciDriftCheck warns when a workflow staged in ci/ differs from its live copy in .github/workflows, the
// state a cloud session leaves because it cannot push there, or when a moved ci/ copy was left behind.
func ciDriftCheck(root string) checkRow {
	ds, err := cidrift.Check(root)
	if err != nil {
		return checkRow{"ci-drift", statusFail, err.Error(), "make ci/ a readable directory of workflow files"}
	}
	var names, cp, rm, note []string
	for _, d := range ds {
		switch d.Kind {
		case cidrift.New:
			continue
		case cidrift.Leftover:
			rm = append(rm, "ci/"+d.Name)
		case cidrift.NotLive:
			note = append(note, "ci/"+d.Name)
			cp = append(cp, "ci/"+d.Name)
		default:
			cp = append(cp, "ci/"+d.Name)
		}
		names = append(names, d.Name+" ("+string(d.Kind)+")")
	}
	if len(names) == 0 {
		return checkRow{Name: "ci-drift", Status: statusPass, Detail: "staged ci/ files match the live ones"}
	}
	var fix []string
	if len(cp) > 0 {
		fix = append(fix, "copy "+strings.Join(cp, " ")+" into .github/workflows and commit it locally")
	}
	if len(note) > 0 {
		fix = append(fix, "or add a \""+cidrift.NewNote+"\" line to "+strings.Join(note, " "))
	}
	if len(rm) > 0 {
		fix = append(fix, "delete "+strings.Join(rm, " "))
	}
	return checkRow{"ci-drift", statusWarn, strings.Join(names, ", "), strings.Join(fix, "; ")}
}

// dispatcherCheck fails when the configured dispatcher's prerequisite is missing: `claude` on PATH
// for local, a routine id for fire, a FACTORY_K8S_* set that k8s.FromEnv accepts for k8s. Other
// dispatchers have no row here.
func dispatcherCheck(name string) (checkRow, bool) {
	switch name {
	case "local":
		r := onPath("claude", statusFail, "install Claude Code and put `claude` on PATH, or set dispatcher to another value")
		r.Name = "dispatcher"
		return r, true
	case "fire":
		if os.Getenv(envRoutine) == "" {
			return checkRow{"dispatcher", statusFail, envRoutine + " is not set", "set " + envRoutine + " to the routine id to fire"}, true
		}
		return checkRow{Name: "dispatcher", Status: statusPass, Detail: "routine id set"}, true
	case "k8s":
		c, err := k8s.FromEnv(os.Getenv, os.ReadFile)
		if err != nil {
			return checkRow{"dispatcher", statusFail, err.Error(), "set the FACTORY_K8S_* variables; see docs/k8s.md"}, true
		}
		return checkRow{Name: "dispatcher", Status: statusPass, Detail: "k8s API " + c.APIURL}, true
	}
	return checkRow{}, false
}

// agentsCheck lists the coding agents installed on PATH and fails when the `agents` config names one
// that is unknown or not installed.
func agentsCheck(configured []string, lookPath func(string) (string, error)) checkRow {
	found := agent.Detect(lookPath)
	var installed []string
	for _, f := range found {
		installed = append(installed, f.Name)
	}
	detail := "installed: none"
	if len(installed) > 0 {
		detail = "installed: " + strings.Join(installed, ", ")
	}
	var unknown, missing []string
	for _, n := range configured {
		a, ok := agent.Lookup(n)
		switch {
		case !ok:
			unknown = append(unknown, n)
		case !slices.Contains(installed, n):
			missing = append(missing, n+" ("+a.Binary()+")")
		}
	}
	if len(unknown) > 0 {
		return checkRow{"agents", statusFail, detail + "; unknown: " + strings.Join(unknown, ", "),
			"set agents to names from: " + strings.Join(agent.Names(), ", ")}
	}
	if len(missing) > 0 {
		return checkRow{"agents", statusFail, detail + "; configured but not on PATH: " + strings.Join(missing, ", "),
			"install the named binary or remove the agent from agents"}
	}
	return checkRow{Name: "agents", Status: statusPass, Detail: detail}
}

func onPath(bin string, missing checkStatus, fix string) checkRow {
	p, err := exec.LookPath(bin)
	if err != nil {
		return checkRow{bin, missing, bin + " not found on PATH", fix}
	}
	return checkRow{Name: bin, Status: statusPass, Detail: p}
}

// auditorCheck warns when the binary `first-run --dry-run` audits with is missing.
func auditorCheck() checkRow {
	c, err := firstrun.LoadCatalogue()
	if err != nil {
		return checkRow{"auditor", statusWarn, err.Error(), "report this: the built-in catalogue does not load"}
	}
	row := onPath(c.Auditor.Binary, statusWarn, "first-run --dry-run needs it; install it with: "+c.Auditor.Install)
	row.Name = "auditor"
	return row
}

func ghCheck() checkRow {
	row := onPath("gh", statusFail, "install the GitHub CLI: https://cli.github.com")
	if row.Status != statusPass {
		return row
	}
	if exec.Command("gh", "auth", "status").Run() != nil && (os.Getenv("GH_TOKEN")+os.Getenv("GITHUB_TOKEN") == "" || exec.Command("gh", "api", "rate_limit").Run() != nil) {
		return checkRow{"gh", statusFail, "gh is not logged in", "run `gh auth login`"}
	}
	row.Detail += " (logged in)"
	return row
}

// envCheck fails when any ANTHROPIC_* variable is set: sessions run under the operator's login.
func envCheck(environ []string) checkRow {
	var set []string
	for _, kv := range environ {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "ANTHROPIC_") {
			set = append(set, k)
		}
	}
	if len(set) == 0 {
		return checkRow{Name: "env", Status: statusPass, Detail: "no ANTHROPIC_* variable set"}
	}
	sort.Strings(set)
	return checkRow{"env", statusFail, strings.Join(set, ", ") + " set", "unset " + strings.Join(set, " ") + "; sessions use your login"}
}

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check the tools and settings the factory needs",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			failed := 0
			for _, r := range runChecks() {
				_, _ = fmt.Fprintf(out, "%s\t%s\t%s\n", r.Status, r.Name, r.Detail)
				if r.Status != statusPass {
					_, _ = fmt.Fprintf(out, "\tfix: %s\n", r.Fix)
				}
				if r.Status == statusFail {
					failed++
				}
			}
			if failed > 0 {
				return fmt.Errorf("doctor: %d check(s) failed", failed)
			}
			return nil
		},
	}
}
