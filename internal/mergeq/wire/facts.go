package wire

import (
	"context"
	"fmt"

	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/proof"
	"github.com/KaaS-team/factory/internal/risk"
	gogithub "github.com/google/go-github/v79/github"
)

// Facts reads what the landing guard needs about one queued PR from GitHub: the changed files and
// their line counts, whether the head's commit statuses and check runs are all green, the goal and
// build report the proof check verifies, and the PR's web URL. protected is the charter's protected
// paths.
type Facts struct {
	Client      *gogithub.Client
	Owner, Repo string
	Protected   []string
}

// Read is mergeq.Guard's Facts source.
func (f Facts) Read(ctx context.Context, e mergeq.Entry) (mergeq.Facts, error) {
	if e.PR <= 0 {
		return mergeq.Facts{}, fmt.Errorf("wire: ticket %s has no pull request number", e.ID)
	}
	pr, _, err := f.Client.PullRequests.Get(ctx, f.Owner, f.Repo, e.PR)
	if err != nil {
		return mergeq.Facts{}, fmt.Errorf("wire: read pull request %d: %w", e.PR, err)
	}
	files, err := f.files(ctx, e.PR)
	if err != nil {
		return mergeq.Facts{}, err
	}
	known, green, err := f.gate(ctx, e.Head)
	if err != nil {
		return mergeq.Facts{}, err
	}
	ev := proof.Evidence{GateKnown: known, GateGreen: green}
	g, report, has, _, err := f.goal(ctx, e.ID)
	if err != nil {
		return mergeq.Facts{}, err
	}
	if has {
		ev.Goal, ev.Report = &g, report
	}
	return mergeq.Facts{
		Proof:     ev,
		Change:    risk.Change{Files: files},
		Protected: f.Protected,
		Link:      pr.GetHTMLURL(),
	}, nil
}

func (f Facts) files(ctx context.Context, n int) ([]risk.File, error) {
	var out []risk.File
	opt := &gogithub.ListOptions{PerPage: 100}
	for {
		fs, resp, err := f.Client.PullRequests.ListFiles(ctx, f.Owner, f.Repo, n, opt)
		if err != nil {
			return nil, fmt.Errorf("wire: list files of pull request %d: %w", n, err)
		}
		for _, x := range fs {
			out = append(out, risk.File{Path: x.GetFilename(), Added: x.GetAdditions(), Removed: x.GetDeletions()})
		}
		if resp == nil || resp.NextPage == 0 {
			return out, nil
		}
		opt.Page = resp.NextPage
	}
}

// gate reads the head's commit statuses and check runs. Any failure is a known red gate. Otherwise
// anything still running, or nothing reported at all, leaves the gate unknown.
func (f Facts) gate(ctx context.Context, sha string) (known, green bool, err error) {
	seen, pending, failed := false, false, false
	sopt := &gogithub.ListOptions{PerPage: 100}
	for {
		st, resp, err := f.Client.Repositories.GetCombinedStatus(ctx, f.Owner, f.Repo, sha, sopt)
		if err != nil {
			return false, false, fmt.Errorf("wire: read statuses of %s: %w", sha, err)
		}
		for _, s := range st.Statuses {
			seen = true
			switch s.GetState() {
			case "success":
			case "pending":
				pending = true
			default:
				failed = true
			}
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		sopt.Page = resp.NextPage
	}
	copt := &gogithub.ListCheckRunsOptions{ListOptions: gogithub.ListOptions{PerPage: 100}}
	for {
		cr, resp, err := f.Client.Checks.ListCheckRunsForRef(ctx, f.Owner, f.Repo, sha, copt)
		if err != nil {
			return false, false, fmt.Errorf("wire: read check runs of %s: %w", sha, err)
		}
		for _, c := range cr.CheckRuns {
			seen = true
			if c.GetStatus() != "completed" {
				pending = true
				continue
			}
			switch c.GetConclusion() {
			case "success", "neutral", "skipped":
			default:
				failed = true
			}
		}
		if resp == nil || resp.NextPage == 0 {
			break
		}
		copt.Page = resp.NextPage
	}
	switch {
	case failed:
		return true, false, nil
	case pending || !seen:
		return false, false, nil
	}
	return true, true, nil
}
