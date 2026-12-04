package azure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/observe"
	"github.com/KaaS-team/factory/internal/tracker/vendorkit"
)

// Source is the observe.Source for the project's git repository: branches, pull requests, their
// statuses and the files a branch changes. A pull request id stands where GitHub has a PR number.
type Source struct {
	t    *Tracker
	base string
}

var _ observe.Source = (*Source)(nil)

// NewSource reads the tracker's repository; base is the target branch DiffFiles compares against.
func NewSource(t *Tracker, base string) *Source {
	if base == "" {
		base = "main"
	}
	return &Source{t: t, base: base}
}

type pullRequest struct {
	ID     int    `json:"pullRequestId"`
	Status string `json:"status"` // active, abandoned or completed
	Head   struct {
		CommitID string `json:"commitId"`
	} `json:"lastMergeSourceCommit"`
}

// git sends one request to the repository's git API.
func (t *Tracker) git(ctx context.Context, method, path string, query url.Values, in, out any) error {
	if query == nil {
		query = url.Values{}
	}
	return t.callArea(ctx, method, "git", "/repositories/"+url.PathEscape(t.cfg.Repository)+path, query, "application/json", in, out)
}

// Branch reports whether the branch exists and when its head commit was pushed.
func (s *Source) Branch(ctx context.Context, name string) (time.Time, bool, error) {
	var refs struct {
		Value []struct {
			Name     string `json:"name"`
			ObjectID string `json:"objectId"`
		} `json:"value"`
	}
	if err := s.t.git(ctx, http.MethodGet, "/refs", url.Values{"filter": {"heads/" + name}}, nil, &refs); err != nil {
		return time.Time{}, false, err
	}
	// filter is a prefix match; only the exact ref counts.
	for _, r := range refs.Value {
		if r.Name != "refs/heads/"+name {
			continue
		}
		var c struct {
			Committer struct {
				Date time.Time `json:"date"`
			} `json:"committer"`
		}
		if err := s.t.git(ctx, http.MethodGet, "/commits/"+url.PathEscape(r.ObjectID), nil, nil, &c); err != nil {
			return time.Time{}, false, err
		}
		return c.Committer.Date, true, nil
	}
	return time.Time{}, false, nil
}

// PullRequest finds the newest pull request whose source branch is head.
func (s *Source) PullRequest(ctx context.Context, head string) (observe.PR, bool, error) {
	var prs struct {
		Value []pullRequest `json:"value"`
	}
	q := url.Values{"searchCriteria.sourceRefName": {"refs/heads/" + head}, "searchCriteria.status": {"all"}, "$top": {"1"}}
	if err := s.t.git(ctx, http.MethodGet, "/pullrequests", q, nil, &prs); err != nil {
		return observe.PR{}, false, err
	}
	if len(prs.Value) == 0 {
		return observe.PR{}, false, nil
	}
	return observe.PR{Number: prs.Value[0].ID, Open: prs.Value[0].Status == "active"}, true, nil
}

// Checks rolls up the newest status of each context posted on pull request pr.
func (s *Source) Checks(ctx context.Context, pr int) (observe.Checks, error) {
	var st struct {
		Value []struct {
			ID      int    `json:"id"`
			State   string `json:"state"`
			Context struct {
				Genre string `json:"genre"`
				Name  string `json:"name"`
			} `json:"context"`
		} `json:"value"`
	}
	if err := s.t.git(ctx, http.MethodGet, fmt.Sprintf("/pullRequests/%d/statuses", pr), nil, nil, &st); err != nil {
		return observe.ChecksNone, err
	}
	newest := map[string]int{} // context to index of its highest id
	for i, v := range st.Value {
		k := v.Context.Genre + "/" + v.Context.Name
		if j, ok := newest[k]; !ok || v.ID > st.Value[j].ID {
			newest[k] = i
		}
	}
	out := observe.ChecksNone
	pending := false
	for _, i := range newest {
		switch st.Value[i].State {
		case "failed", "error":
			return observe.ChecksRed, nil
		case "succeeded":
			out = observe.ChecksGreen
		case "pending", "notSet":
			pending = true
		}
	}
	if pending {
		return observe.ChecksPending, nil
	}
	return out, nil
}

// DiffFiles lists the files branch changes against the base branch.
func (s *Source) DiffFiles(ctx context.Context, branch string) ([]string, error) {
	var d struct {
		Changes []struct {
			Item struct {
				Path     string `json:"path"`
				IsFolder bool   `json:"isFolder"`
			} `json:"item"`
		} `json:"changes"`
	}
	q := url.Values{"baseVersion": {s.base}, "baseVersionType": {"branch"}, "targetVersion": {branch}, "targetVersionType": {"branch"}}
	if err := s.t.git(ctx, http.MethodGet, "/diffs/commits", q, nil, &d); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(d.Changes))
	for _, c := range d.Changes {
		if !c.Item.IsFolder {
			out = append(out, strings.TrimPrefix(c.Item.Path, "/"))
		}
	}
	return out, nil
}

// Host is the mergeq.Host for the repository's pull requests.
type Host struct{ t *Tracker }

var _ mergeq.Host = Host{}

// NewQueue returns an empty merge queue over the tracker's repository, merging pinned to the
// approved head SHA.
func NewQueue(t *Tracker) *mergeq.Pinned { return mergeq.NewPinned(Host{t}, t, "#") }

// State reads pull request n.
func (h Host) State(ctx context.Context, n int) (mergeq.HostState, error) {
	var pr pullRequest
	if err := h.t.git(ctx, http.MethodGet, fmt.Sprintf("/pullrequests/%d", n), nil, nil, &pr); err != nil {
		return mergeq.HostState{}, err
	}
	return mergeq.HostState{Open: pr.Status == "active", Merged: pr.Status == "completed", Head: pr.Head.CommitID}, nil
}

// Merge completes pull request n only if its source head is still sha: Azure DevOps rejects a
// completion whose lastMergeSourceCommit is not the current head, with 409.
func (h Host) Merge(ctx context.Context, n int, sha string) (bool, error) {
	in := map[string]any{
		"status":                "completed",
		"lastMergeSourceCommit": map[string]string{"commitId": sha},
		"completionOptions":     map[string]any{"deleteSourceBranch": true},
	}
	var pr pullRequest
	err := h.t.git(ctx, http.MethodPatch, fmt.Sprintf("/pullrequests/%d", n), nil, in, &pr)
	var se *vendorkit.StatusError
	if errors.As(err, &se) && se.Status == http.StatusConflict {
		return false, mergeq.ErrHeadMoved
	}
	if err != nil {
		return false, err
	}
	return pr.Status == "completed", nil
}
