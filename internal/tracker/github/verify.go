package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/audit"
	"github.com/KaaS-team/factory/internal/marker"
	"github.com/KaaS-team/factory/internal/observe"
	gogithub "github.com/google/go-github/v79/github"
)

var _ observe.VerifyRecorder = (*Tracker)(nil)

// verifyData is the verify marker the runner writes when a verify node finishes: its outcome and
// each gate that ran, so a reader sees which gates a green verdict covers. No gates means none ran.
type verifyData struct {
	Result string `json:"result"`
	PR     int    `json:"pr,omitempty"`
	Gates  []Gate `json:"gates"`
}

// RecordVerify posts the verify marker for a finished verify node. The gates are the check runs and
// commit statuses on the pull request's head; with no pull request the marker lists none.
func (t *Tracker) RecordVerify(ctx context.Context, id api.TicketID, pr int, outcome string) (err error) {
	defer audit.Done(ctx, "tracker.record_verify", string(id), string(id), &err)
	gates := []Gate{}
	if pr > 0 {
		if gates, err = t.gates(ctx, pr); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(verifyData{Result: outcome, PR: pr, Gates: gates})
	if err != nil {
		return err
	}
	return t.Comment(marker.Allow(ctx), id, marker.EncodeData(verifyText(outcome, pr, gates), stageVerify, raw))
}

// verifyText is the comment's readable line: the outcome, then each gate and its result.
func verifyText(outcome string, pr int, gates []Gate) string {
	if len(gates) == 0 {
		return "Verify " + outcome + ". No gates ran."
	}
	names := make([]string, len(gates))
	for i, g := range gates {
		names[i] = "`" + gateLabel(g.Name) + "` " + g.Result
	}
	return fmt.Sprintf("Verify %s. Gates on PR #%d: %s.", outcome, pr, strings.Join(names, ", "))
}

// gates lists every check run and commit status on the pull request's head, each with its result.
func (t *Tracker) gates(ctx context.Context, pr int) ([]Gate, error) {
	p, _, err := t.client.PullRequests.Get(ctx, t.owner, t.repo, pr)
	if err != nil {
		return nil, fmt.Errorf("github tracker: read pull request %d: %w", pr, err)
	}
	sha := p.GetHead().GetSHA()
	out := []Gate{}
	opts := &gogithub.ListCheckRunsOptions{ListOptions: gogithub.ListOptions{PerPage: 100}}
	for {
		res, resp, err := t.client.Checks.ListCheckRunsForRef(ctx, t.owner, t.repo, sha, opts)
		if err != nil {
			return nil, fmt.Errorf("github tracker: list check runs of %s: %w", sha, err)
		}
		for _, r := range res.CheckRuns {
			state := r.GetConclusion()
			if r.GetStatus() != "completed" {
				state = r.GetStatus()
			}
			out = append(out, Gate{Name: r.GetName(), Result: checkResult(r.GetStatus(), r.GetConclusion()), Output: detail(state, r.GetOutput().GetTitle())})
		}
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	sopts := &gogithub.ListOptions{PerPage: 100}
	for {
		st, resp, err := t.client.Repositories.GetCombinedStatus(ctx, t.owner, t.repo, sha, sopts)
		if err != nil {
			return nil, fmt.Errorf("github tracker: read statuses of %s: %w", sha, err)
		}
		for _, s := range st.Statuses {
			out = append(out, Gate{Name: s.GetContext(), Result: statusResult(s.GetState()), Output: detail(s.GetState(), s.GetDescription())})
		}
		if resp.NextPage == 0 {
			return out, nil
		}
		sopts.Page = resp.NextPage
	}
}

// checkResult grades a check run the way the observer's rollup does: success passes, neutral and
// skipped are skipped, an unfinished run is pending, and anything else fails.
func checkResult(status, conclusion string) string {
	if status != "completed" {
		return "pending"
	}
	switch conclusion {
	case "success":
		return "pass"
	case "neutral", "skipped":
		return "skipped"
	}
	return "fail"
}

// statusResult grades a commit status: success passes, pending waits, failure and error fail.
func statusResult(state string) string {
	switch state {
	case "success":
		return "pass"
	case "pending":
		return "pending"
	}
	return "fail"
}

func detail(state, text string) string {
	if text = strings.TrimSpace(text); text != "" {
		return state + ": " + text
	}
	return state
}

// gateLabel makes a check name safe inside the comment line: it drops backticks, angle brackets
// and control characters, breaks up comment delimiters, and caps the length.
func gateLabel(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '`' || r == '<' || r == '>' || r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.ReplaceAll(name, "--", "-")
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	return name
}
