package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/KaaS-team/factory/internal/api"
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

// Queue is the merge queue for a GitLab project. Enqueue pins the merge request's head SHA at the
// time it is queued (the approved head); Run merges each queued request in order, passing that SHA
// to GitLab's merge endpoint, so a request whose head moved after approval is refused, never merged.
// Entries live in memory: a restarted process starts with an empty queue.
type Queue struct {
	t       *Tracker
	mu      sync.Mutex
	entries []queued
}

type queued struct {
	id       api.TicketID
	mr       int
	approved string
}

// NewQueue returns an empty queue over the tracker's project.
func NewQueue(t *Tracker) *Queue { return &Queue{t: t} }

func (q *Queue) mergeRequest(ctx context.Context, n int) (mergeRequest, error) {
	var mr mergeRequest
	err := q.t.call(ctx, http.MethodGet, fmt.Sprintf("/merge_requests/%d", n), nil, nil, &mr)
	return mr, err
}

// Enqueue records merge request mr for ticket id with its current head SHA and moves the ticket to
// the queued phase. Queueing a ticket twice keeps the first entry.
func (q *Queue) Enqueue(ctx context.Context, id api.TicketID, mr int) error {
	q.mu.Lock()
	for _, e := range q.entries {
		if e.id == id {
			q.mu.Unlock()
			return nil
		}
	}
	q.mu.Unlock()
	m, err := q.mergeRequest(ctx, mr)
	if err != nil {
		return err
	}
	if m.SHA == "" {
		return fmt.Errorf("gitlab: merge request !%d has no head sha", mr)
	}
	q.mu.Lock()
	q.entries = append(q.entries, queued{id: id, mr: mr, approved: m.SHA})
	q.mu.Unlock()
	return q.t.SetPhase(ctx, id, api.PhaseQueued)
}

// Queued lists the queued tickets in enqueue order.
func (q *Queue) Queued(context.Context) ([]mergeq.Entry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]mergeq.Entry, 0, len(q.entries))
	for _, e := range q.entries {
		out = append(out, mergeq.Entry{ID: string(e.id), Head: "!" + strconv.Itoa(e.mr), Single: true, Approved: e.approved})
	}
	return out, nil
}

// Run merges every queued request in order. A merged request is Landed, a closed one Dropped, and
// one whose head is no longer the approved SHA is Refused; each leaves the queue. GitLab runs the
// project's own merge checks; a request it will not merge yet stays queued for the next Run.
func (q *Queue) Run(ctx context.Context) (mergeq.Report, error) {
	q.mu.Lock()
	todo := append([]queued(nil), q.entries...)
	q.mu.Unlock()
	var rep mergeq.Report
	done := map[api.TicketID]bool{}
	var errs []error
	for _, e := range todo {
		m, err := q.mergeRequest(ctx, e.mr)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		switch {
		case m.State == "merged":
			rep.Landed = append(rep.Landed, string(e.id))
		case m.State != "opened":
			rep.Dropped = append(rep.Dropped, string(e.id))
		case m.SHA != e.approved:
			rep.Refused = append(rep.Refused, string(e.id))
		default:
			err := q.t.call(ctx, http.MethodPut, fmt.Sprintf("/merge_requests/%d/merge", e.mr), nil,
				map[string]any{"sha": e.approved, "should_remove_source_branch": true}, nil)
			var se *vendorkit.StatusError
			switch {
			case err == nil:
				rep.Landed = append(rep.Landed, string(e.id))
			case errors.As(err, &se) && se.Status == http.StatusConflict:
				// GitLab answers 409 when the sha no longer matches the head.
				rep.Refused = append(rep.Refused, string(e.id))
			default:
				errs = append(errs, fmt.Errorf("merge !%d: %w", e.mr, err))
				continue
			}
		}
		done[e.id] = true
	}
	q.mu.Lock()
	kept := q.entries[:0]
	for _, e := range q.entries {
		if !done[e.id] {
			kept = append(kept, e)
		}
	}
	q.entries = kept
	q.mu.Unlock()
	return rep, errors.Join(errs...)
}
