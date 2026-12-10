package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/dispatch/local"
	"github.com/KaaS-team/factory/internal/packs/checkmd"
	"github.com/KaaS-team/factory/internal/review"
)

func init() {
	register("review", reviewCmd, noTool("gap: no review tool yet; F11 owns internal/review"))
}

// checksDir holds the markdown check packs `factory review` runs, one file per check.
const checksDir = ".factory/checks"

// reviewAgent is the agent each check runs under; tests replace it.
var reviewAgent review.Agent = claudeAgent{bin: "claude"}

// builderAgent is the agent that builds a change: the first configured agent, else claude. The
// local dispatcher runs its stages on it, and a --second reviewer must come from another family.
func builderAgent(agents []string) string {
	if len(agents) > 0 && agents[0] != "" {
		return agents[0]
	}
	return "claude"
}

// secondReviewer picks the --second reviewer: a fresh, read-only session of an installed agent
// outside the builder's model family, claude first for a non-Claude builder. Tests replace it.
var secondReviewer = func(builder string) (review.Agent, error) {
	var installed []string
	for _, f := range agent.Detect(exec.LookPath) {
		installed = append(installed, f.Name)
	}
	return review.OtherFamily(builder, installed)
}

// claudeAgent runs one check as a build-stage turn of the operator's own agent binary in the
// check's worktree, so it can edit there. Nothing leaves the worktree: the edits come back as a patch.
type claudeAgent struct {
	bin    string
	budget float64
}

func (a claudeAgent) Run(ctx context.Context, dir, prompt string) (string, error) {
	argv, err := local.ClaudeArgv(local.ClaudeInput{Stage: "build", Issue: "review", MaxBudgetUSD: a.budget, Prompt: prompt})
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, a.bin, argv[1:]...)
	cmd.Dir = dir
	cmd.Env = local.ChildEnv(os.Environ(), local.ClaudePreset.Env)
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return string(out), fmt.Errorf("running %s: %w: %s", a.bin, err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// packSource lists the check packs under repo whose globs and regexes match the working tree's
// changes against HEAD, uncommitted and untracked files included.
type packSource struct{ repo string }

func (s packSource) Checks(ctx context.Context) ([]review.Check, error) {
	files, err := filepath.Glob(filepath.Join(s.repo, checksDir, "*.md"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var packs []checkmd.Pack
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		p, err := checkmd.Parse("", b)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		packs = append(packs, p)
	}
	changed, err := s.changed(ctx)
	if err != nil {
		return nil, err
	}
	contents := map[string]string{}
	for _, f := range changed {
		if b, err := os.ReadFile(filepath.Join(s.repo, f)); err == nil {
			contents[f] = string(b)
		}
	}
	var out []review.Check
	for _, p := range checkmd.Select(packs, changed, contents) {
		out = append(out, review.Check{Name: p.Name, Instructions: p.Body})
	}
	return out, nil
}

func (s packSource) changed(ctx context.Context) ([]string, error) {
	var all []string
	for _, args := range [][]string{{"diff", "-z", "--name-only", "HEAD"}, {"ls-files", "-z", "--others", "--exclude-standard"}} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = s.repo
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("git %s: %w", args[0], err)
		}
		all = append(all, strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 })...)
	}
	return all, nil
}

// reviewCmd is `factory review`: every check pack that covers the working tree's changes runs once
// in its own disposable worktree. It fails when a check leaves a patch or cannot finish.
func reviewCmd() *cobra.Command {
	var base string
	var timeout time.Duration
	var second bool
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Run the check packs in " + checksDir + " against the uncommitted changes, edits returned as patches",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			var budget float64
			var agents []string
			l, cfgErr := loadConfig(nil)
			if cfgErr == nil {
				budget = l.Config.Budgets.Node
				agents = l.Config.Agents
			}
			first := reviewAgent
			if c, ok := first.(claudeAgent); ok {
				c.budget = budget
				first = c
			}
			run := review.Runner{Repo: ".", Source: packSource{repo: "."}, Agent: first, Base: base, Timeout: timeout, RulesPath: os.Getenv("FACTORY_REVIEW_RULES")}
			if second {
				if cfgErr != nil { // without the config the builder is unknown, and guessing claude is the bug
					return fmt.Errorf("review --second: reading the agents config: %w", cfgErr)
				}
				var err error
				if run.Second, err = secondReviewer(builderAgent(agents)); err != nil {
					return err
				}
			}
			res, err := run.Run(cmd.Context())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			bad := 0
			for _, r := range res {
				_, _ = fmt.Fprintf(out, "%s\t%s\n", r.Status, r.Name)
				if r.Status != review.StatusPass {
					bad++
				}
				for _, f := range r.Findings {
					_, _ = fmt.Fprintf(out, "finding\t%s:%d\t%s\t%s\n", f.File, f.Line, f.Source, f.Message)
				}
				if r.Patch != "" {
					_, _ = fmt.Fprintln(out, r.Patch)
				}
			}
			if bad > 0 {
				return errors.New("review: " + fmt.Sprint(bad) + " of " + fmt.Sprint(len(res)) + " checks did not pass")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&base, "base", "", "ref the prompt's diff starts from (empty: only the uncommitted changes)")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "limit per check")
	cmd.Flags().BoolVar(&second, "second", false, "also review each check with a fresh session of an installed agent from another model family")
	return cmd
}
