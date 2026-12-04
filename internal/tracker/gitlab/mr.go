package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/observe"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

// Source is the observe.Source for one GitLab project: branches, merge requests, their pipelines
// and the files a branch changes. A merge request's iid stands where GitHub has a PR number.
type Source struct {
	t    *Tracker
	base string
}

var _ observe.Source = (*Source)(nil)

// NewSource reads the tracker's project; base is the target branch DiffFiles compares against.
func NewSource(t *Tracker, base string) *Source {
	if base == "" {
		base = "main"
	}
	return &Source{t: t, base: base}
}

type mergeRequest struct {
	IID    int    `json:"iid"`
	State  string `json:"state"` // opened, closed, locked or merged
	SHA    string `json:"sha"`
	Source string `json:"source_branch"`
}

func notFound(err error) bool {
	var se *vendorkit.StatusError
	return errors.As(err, &se) && se.Status == http.StatusNotFound
}

// Branch reports whether the branch exists and when its head commit was made.
func (s *Source) Branch(ctx context.Context, name string) (time.Time, bool, error) {
	var b struct {
		Commit struct {
			CommittedDate time.Time `json:"committed_date"`
		} `json:"commit"`
	}
	err := s.t.call(ctx, http.MethodGet, "/repository/branches/"+url.PathEscape(name), nil, nil, &b)
	if notFound(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return b.Commit.CommittedDate, true, nil
}

// PullRequest finds the newest merge request whose source branch is head.
func (s *Source) PullRequest(ctx context.Context, head string) (observe.PR, bool, error) {
	var mrs []mergeRequest
	q := url.Values{"source_branch": {head}, "order_by": {"created_at"}, "sort": {"desc"}, "per_page": {"1"}}
	if err := s.t.call(ctx, http.MethodGet, "/merge_requests", q, nil, &mrs); err != nil {
		return observe.PR{}, false, err
	}
	if len(mrs) == 0 {
		return observe.PR{}, false, nil
	}
	return observe.PR{Number: mrs[0].IID, Open: mrs[0].State == "opened"}, true, nil
}

// Checks rolls up the newest pipeline of merge request mr.
func (s *Source) Checks(ctx context.Context, mr int) (observe.Checks, error) {
	var ps []struct {
		Status string `json:"status"`
	}
	q := url.Values{"per_page": {"1"}}
	if err := s.t.call(ctx, http.MethodGet, fmt.Sprintf("/merge_requests/%d/pipelines", mr), q, nil, &ps); err != nil {
		return observe.ChecksNone, err
	}
	if len(ps) == 0 {
		return observe.ChecksNone, nil
	}
	switch ps[0].Status {
	case "success":
		return observe.ChecksGreen, nil
	case "failed", "canceled":
		return observe.ChecksRed, nil
	case "skipped":
		return observe.ChecksNone, nil
	default:
		return observe.ChecksPending, nil
	}
}

// DiffFiles lists the files branch changes against the base branch.
func (s *Source) DiffFiles(ctx context.Context, branch string) ([]string, error) {
	var c struct {
		Diffs []struct {
			OldPath string `json:"old_path"`
			NewPath string `json:"new_path"`
			Deleted bool   `json:"deleted_file"`
		} `json:"diffs"`
	}
	q := url.Values{"from": {s.base}, "to": {branch}, "straight": {"false"}}
	if err := s.t.call(ctx, http.MethodGet, "/repository/compare", q, nil, &c); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(c.Diffs))
	for _, d := range c.Diffs {
		if d.Deleted {
			out = append(out, d.OldPath)
		} else {
			out = append(out, d.NewPath)
		}
	}
	return out, nil
}

// Host is the mergeq.Host for the project's merge requests.
type Host struct{ t *Tracker }

var _ mergeq.Host = Host{}

// NewQueue returns an empty merge queue over the tracker's project, merging pinned to the
// approved head SHA.
func NewQueue(t *Tracker) *mergeq.Pinned { return mergeq.NewPinned(Host{t}, t, "!") }

// State reads merge request n.
func (h Host) State(ctx context.Context, n int) (mergeq.HostState, error) {
	var mr mergeRequest
	if err := h.t.call(ctx, http.MethodGet, fmt.Sprintf("/merge_requests/%d", n), nil, nil, &mr); err != nil {
		return mergeq.HostState{}, err
	}
	return mergeq.HostState{Open: mr.State == "opened", Merged: mr.State == "merged", Head: mr.SHA}, nil
}

// Merge merges request n only if its head is still sha: GitLab answers 409 otherwise.
func (h Host) Merge(ctx context.Context, n int, sha string) (bool, error) {
	var mr mergeRequest
	err := h.t.call(ctx, http.MethodPut, fmt.Sprintf("/merge_requests/%d/merge", n), nil,
		map[string]any{"sha": sha, "should_remove_source_branch": true}, &mr)
	var se *vendorkit.StatusError
	if errors.As(err, &se) && se.Status == http.StatusConflict {
		return false, mergeq.ErrHeadMoved
	}
	if err != nil {
		return false, err
	}
	return mr.State == "merged", nil
}
