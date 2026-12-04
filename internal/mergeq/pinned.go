package mergeq

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/KaaS-team/factory/internal/api"
)

// HostState is what a code host says about one merge or pull request now.
type HostState struct {
	Open, Merged bool
	Head         string // the head commit SHA
}

// Host is the narrow view of a code host (GitLab merge requests, Azure DevOps pull requests) the
// pinned queue needs. Merge must pass sha to the host so the host itself refuses a moved head, and
// return ErrHeadMoved when it does; merged is false when the host accepted the request but has not
// merged yet.
type Host interface {
	State(ctx context.Context, n int) (HostState, error)
	Merge(ctx context.Context, n int, sha string) (merged bool, err error)
}

// ErrHeadMoved is what a Host's Merge returns when the head is no longer the SHA it was given.
var ErrHeadMoved = errors.New("head moved after approval")

// Phaser moves a ticket to a phase; api.Tracker satisfies it.
type Phaser interface {
	SetPhase(ctx context.Context, id api.TicketID, p api.Phase) error
}

// Pinned is a merge queue for hosts that merge server side. Enqueue pins the request's head SHA at
// the time it is queued (the approved head); Run merges each queued request in order through the
// host, pinned to that SHA, so a request whose head moved after approval is refused, never merged.
// Entries live in memory: a restarted process starts with an empty queue.
type Pinned struct {
	host    Host
	phases  Phaser
	prefix  string
	mu      sync.Mutex
	entries []pinnedEntry
}

type pinnedEntry struct {
	id       api.TicketID
	n        int
	approved string
}

// NewPinned returns an empty queue; prefix is how the host writes a request number ("!" or "#").
func NewPinned(host Host, phases Phaser, prefix string) *Pinned {
	return &Pinned{host: host, phases: phases, prefix: prefix}
}

// Enqueue records request n for ticket id with its current head SHA and moves the ticket to the
// queued phase. Queueing a ticket twice keeps the first entry.
func (q *Pinned) Enqueue(ctx context.Context, id api.TicketID, n int) error {
	q.mu.Lock()
	for _, e := range q.entries {
		if e.id == id {
			q.mu.Unlock()
			return nil
		}
	}
	q.mu.Unlock()
	st, err := q.host.State(ctx, n)
	if err != nil {
		return err
	}
	if st.Head == "" {
		return fmt.Errorf("request %s%d has no head sha", q.prefix, n)
	}
	q.mu.Lock()
	q.entries = append(q.entries, pinnedEntry{id: id, n: n, approved: st.Head})
	q.mu.Unlock()
	return q.phases.SetPhase(ctx, id, api.PhaseQueued)
}

// Queued lists the queued tickets in enqueue order.
func (q *Pinned) Queued(context.Context) ([]Entry, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]Entry, 0, len(q.entries))
	for _, e := range q.entries {
		out = append(out, Entry{ID: string(e.id), Head: q.prefix + strconv.Itoa(e.n), Single: true, Approved: e.approved})
	}
	return out, nil
}

// Run merges every queued request in order. A merged request is Landed, a closed one Dropped, and
// one whose head is no longer the approved SHA is Refused; each leaves the queue. A request the host
// accepted but has not merged yet, or one whose call failed, stays queued for the next Run.
func (q *Pinned) Run(ctx context.Context) (Report, error) {
	q.mu.Lock()
	todo := append([]pinnedEntry(nil), q.entries...)
	q.mu.Unlock()
	var rep Report
	done := map[api.TicketID]bool{}
	var errs []error
	for _, e := range todo {
		st, err := q.host.State(ctx, e.n)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		id := string(e.id)
		switch {
		case st.Merged:
			rep.Landed = append(rep.Landed, id)
		case !st.Open:
			rep.Dropped = append(rep.Dropped, id)
		case st.Head != e.approved:
			rep.Refused = append(rep.Refused, id)
		default:
			merged, err := q.host.Merge(ctx, e.n, e.approved)
			switch {
			case errors.Is(err, ErrHeadMoved):
				rep.Refused = append(rep.Refused, id)
			case err != nil:
				errs = append(errs, fmt.Errorf("merge %s%d: %w", q.prefix, e.n, err))
				continue
			case merged:
				rep.Landed = append(rep.Landed, id)
			default:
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
