package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/dispatch/local"
	"github.com/KaaS-team/factory/internal/store"
)

// t3Names are the commands t3code installs, tried in order: the desktop launcher, then the npm CLI.
var t3Names = []string{"t3code", "t3"}

// startT3 runs t3code in dir in the foreground, so its server stops with the command.
func startT3(ctx context.Context, bin, dir string) error {
	c := exec.CommandContext(ctx, bin)
	c.Dir = dir
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

// worktrees is where the local and k8s dispatchers put a run's checkout under repo.
func worktrees(repo string) local.GitWorktrees {
	return local.GitWorktrees{Repo: repo, Root: filepath.Join(repo, ".factory", "worktrees")}
}

func init() {
	register("open", func() *cobra.Command {
		var t3 bool
		c := &cobra.Command{
			Use:   "open <ticket>",
			Short: "Print the worktree of a ticket's latest run, or open it in t3code with --t3",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				dir, err := runWorktree(cmd.Context(), api.TicketID(args[0]))
				if err != nil {
					return err
				}
				if !t3 {
					_, _ = fmt.Fprintln(cmd.OutOrStdout(), dir)
					return nil
				}
				bin, err := findT3()
				if err != nil {
					return fmt.Errorf("open: %w; the worktree is %s", err, dir)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "opening %s in %s\n", dir, filepath.Base(bin))
				return startT3(cmd.Context(), bin, dir)
			},
		}
		c.Flags().BoolVar(&t3, "t3", false, "open the worktree in t3code (needs t3code or t3 on PATH)")
		return c
	}, noTool("it opens a desktop app on this machine"))
}

// runWorktree returns the worktree of the ticket's latest recorded attempt. Only runs that check out
// here (the local and k8s dispatchers) have one.
func runWorktree(ctx context.Context, id api.TicketID) (string, error) {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("open: no run recorded for %s in this checkout", id)
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = st.Close() }()
	s, err := st.LatestSession(ctx, id)
	if err != nil {
		return "", fmt.Errorf("open: %s: %w", id, err)
	}
	if s.Dispatcher != "local" && s.Dispatcher != "k8s" {
		return "", fmt.Errorf("open: %s ran on the %s dispatcher, which has no local worktree", id, s.Dispatcher)
	}
	repo, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := worktrees(repo).Dir(id, s.Attempt)
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("open: worktree %s is gone: %w", dir, err)
	}
	return dir, nil
}

func findT3() (string, error) {
	for _, n := range t3Names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("t3code is not installed (no t3code or t3 on PATH)")
}
