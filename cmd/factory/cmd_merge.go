package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/merge"
	"github.com/KaaS-team/factory/internal/queue"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func init() {
	register("merge", mergeCmd, noTool("runs the operator's landing hooks; an agent enqueues work instead"))
}

// landingKeys are the config keys `factory merge` also takes as flags.
var landingKeys = []string{
	"landing.mode", "landing.autopilot", "landing.threshold", "landing.max_files", "landing.max_lines",
	"landing.denied", "landing.max_batch", "landing.test_cmd", "landing.land_cmd", "landing.revert_watch",
	"landing.watch_window", "landing.ci_cmd", "landing.revert_cmd",
}

// mergeChange is one line of the --changes file.
type mergeChange struct {
	ID         string   `json:"id"`
	Branch     string   `json:"branch"`
	Files      []string `json:"files"`
	Lines      int      `json:"lines"`
	Confidence float64  `json:"confidence"`
	CI         string   `json:"ci"`
	Approved   bool     `json:"approved"`
}

func mergeCmd() *cobra.Command {
	var changes string
	cmd := &cobra.Command{
		Use:   "merge",
		Short: "Run one merge queue round under the landing policy (mode off by default: lands nothing)",
		Long: `Reads the queued changes from --changes (a JSON list, - for stdin) and runs one round:
every change is decided under landing.mode, landing.autopilot and the hard limits, the eligible ones
are tested as stacked prefixes with landing.test_cmd, and in confident mode the longest green prefix
lands with landing.land_cmd. Mode off runs no hook. Mode trial runs the tests and lands nothing.
After a landing, the revert watch runs only when landing.revert_watch is true.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fs := pflag.NewFlagSet("merge", pflag.ContinueOnError)
			config.RegisterFlags(fs)
			for _, k := range landingKeys {
				if !cmd.Flags().Changed(k) {
					continue
				}
				v := cmd.Flags().Lookup(k).Value.String()
				if k == "landing.denied" {
					list, _ := cmd.Flags().GetStringSlice(k)
					v = strings.Join(list, ",")
				}
				if err := fs.Set(k, v); err != nil {
					return err
				}
			}
			l, err := loadConfig(fs)
			if err != nil {
				return err
			}
			items, err := readChanges(cmd.InOrStdin(), changes)
			if err != nil {
				return err
			}
			return runMerge(cmd.Context(), cmd.OutOrStdout(), l.Config.Landing, items)
		},
	}
	cmd.Flags().StringVar(&changes, "changes", "", "JSON list of queued changes: id, branch, files, lines, confidence, ci, approved (- for stdin)")
	for _, k := range landingKeys {
		if k == "landing.denied" {
			cmd.Flags().StringSlice(k, nil, "paths no landed change may touch (glob, or dir/**)")
			continue
		}
		cmd.Flags().String(k, "", "overrides config key "+k)
	}
	return cmd
}

func readChanges(stdin io.Reader, path string) ([]queue.Item, error) {
	if path == "" {
		return nil, errors.New("--changes is required (a JSON list, - for stdin)")
	}
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var cs []mergeChange
	if err := json.Unmarshal(data, &cs); err != nil {
		return nil, fmt.Errorf("--changes: %w", err)
	}
	items := make([]queue.Item, 0, len(cs))
	for _, c := range cs {
		ci := merge.CI(strings.ToLower(c.CI))
		switch ci {
		case "":
			ci = merge.CIPending
		case merge.CIPending, merge.CIGreen, merge.CIRed:
		default:
			return nil, fmt.Errorf("change %s: ci %q: want pending, green or red", c.ID, c.CI)
		}
		items = append(items, queue.Item{Branch: c.Branch, Change: merge.Change{
			ID: c.ID, Files: c.Files, Lines: c.Lines, Confidence: c.Confidence, CI: ci, Approved: c.Approved,
		}})
	}
	return items, nil
}

func landingPolicy(c config.Landing) (merge.Policy, error) {
	mode, err := merge.ParseMode(c.Mode)
	if err != nil {
		return merge.Policy{}, err
	}
	ap, err := merge.ParseAutopilot(c.Autopilot)
	if err != nil {
		return merge.Policy{}, err
	}
	return merge.Policy{Mode: mode, Autopilot: ap, Threshold: c.Threshold,
		Limits: merge.Limits{MaxFiles: c.MaxFiles, MaxLines: c.MaxLines, Denied: c.Denied}}, nil
}

func runMerge(ctx context.Context, out io.Writer, c config.Landing, items []queue.Item) error {
	p, err := landingPolicy(c)
	if err != nil {
		return err
	}
	switch {
	case p.Mode != merge.ModeOff && c.TestCmd == "":
		return fmt.Errorf("landing.mode %s needs landing.test_cmd", p.Mode)
	case p.Mode == merge.ModeConfident && c.LandCmd == "":
		return errors.New("landing.mode confident needs landing.land_cmd")
	case p.Mode == merge.ModeConfident && c.RevertWatch && (c.CICmd == "" || c.RevertCmd == ""):
		return errors.New("landing.revert_watch needs landing.ci_cmd and landing.revert_cmd")
	}
	q := &queue.Queue{Policy: p, Test: hookTester{c.TestCmd, items}, Land: hookLander{c.LandCmd, items}, MaxBatch: c.MaxBatch}
	r, err := q.Run(ctx, items)
	for _, it := range items {
		d, ok := r.Decisions[it.Change.ID]
		if !ok {
			continue
		}
		_, _ = fmt.Fprintf(out, "%s\t%s\t%s\n", d.Action, it.Change.ID, strings.Join(d.Reasons, "; "))
	}
	for _, t := range r.Tested {
		_, _ = fmt.Fprintf(out, "tested\t%s\n", strings.Join(t, ","))
	}
	if len(r.WouldLand) > 0 {
		_, _ = fmt.Fprintf(out, "would-land\t%s\n", strings.Join(r.WouldLand, ","))
	}
	if len(r.Landed) > 0 {
		_, _ = fmt.Fprintf(out, "landed\t%s\t%s\n", strings.Join(r.Landed, ","), r.LandedSHA)
	}
	for _, id := range r.Ejected {
		_, _ = fmt.Fprintf(out, "ejected\t%s\n", id)
	}
	if err != nil {
		return err
	}
	if len(r.Landed) == 0 {
		return nil
	}
	if !c.RevertWatch {
		_, _ = fmt.Fprintln(out, "watch\toff")
		return nil
	}
	w := &queue.Watcher{CI: hookCI{c.CICmd}, Revert: hookReverter{c.RevertCmd}, Window: c.WatchWindow, Every: watchPoll}
	res, err := w.Watch(ctx, r.LandedSHA, landedItems(items, r.Landed))
	_, _ = fmt.Fprintf(out, "watch\t%s\t%s\t%s\n", res.Outcome, res.LastCI, res.RevertSHA)
	return err
}

func landedItems(items []queue.Item, ids []string) []queue.Item {
	var out []queue.Item
	for _, id := range ids {
		for _, it := range items {
			if it.Change.ID == id {
				out = append(out, it)
			}
		}
	}
	return out
}

// hook runs a landing command with sh -c. FACTORY_MERGE_IDS and FACTORY_MERGE_BRANCHES list the
// stacked changes in order, space separated; FACTORY_MERGE_SHA names the landed commit.
func hook(ctx context.Context, command string, env ...string) (string, error) {
	c := exec.CommandContext(ctx, "sh", "-c", command)
	c.Env = append(os.Environ(), env...)
	var stderr strings.Builder
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func stackEnv(items []queue.Item, ids []string) []string {
	return []string{"FACTORY_MERGE_IDS=" + strings.Join(ids, " "), "FACTORY_MERGE_BRANCHES=" + strings.Join(branches(items, ids), " ")}
}

func branches(items []queue.Item, ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, it := range landedItems(items, ids) {
		out = append(out, it.Branch)
	}
	return out
}

// hookTester treats exit 0 as green and any other exit status as red.
type hookTester struct {
	cmd   string
	items []queue.Item
}

func (h hookTester) Test(ctx context.Context, ids []string) (bool, error) {
	_, err := hook(ctx, h.cmd, stackEnv(h.items, ids)...)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, nil
	}
	return err == nil, err
}

// hookLander prints the merge commit on stdout.
type hookLander struct {
	cmd   string
	items []queue.Item
}

func (h hookLander) Land(ctx context.Context, ids []string) (string, error) {
	sha, err := hook(ctx, h.cmd, stackEnv(h.items, ids)...)
	if err == nil && sha == "" {
		err = errors.New("landing.land_cmd printed no commit")
	}
	return sha, err
}

// hookCI prints green, red or pending for FACTORY_MERGE_SHA.
type hookCI struct{ cmd string }

func (h hookCI) Status(ctx context.Context, sha string) (merge.CI, error) {
	s, err := hook(ctx, h.cmd, "FACTORY_MERGE_SHA="+sha)
	if err != nil {
		return "", err
	}
	switch ci := merge.CI(strings.ToLower(s)); ci {
	case merge.CIGreen, merge.CIRed, merge.CIPending:
		return ci, nil
	}
	return "", fmt.Errorf("landing.ci_cmd printed %q: want green, red or pending", s)
}

// hookReverter reverts FACTORY_MERGE_SHA and prints the revert commit.
type hookReverter struct{ cmd string }

func (h hookReverter) Revert(ctx context.Context, sha string) (string, error) {
	return hook(ctx, h.cmd, "FACTORY_MERGE_SHA="+sha)
}

// watchPoll is the revert watch's poll interval; tests shorten it.
var watchPoll = time.Minute
