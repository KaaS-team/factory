package intake

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/KaaS-team/factory/internal/api"
)

// LabelSpecApproved is the label a person puts on a ticket to approve its spec. With the
// spec_approval config key on, `factory run` starts no ticket that lacks it.
const LabelSpecApproved = "spec-approved"

// ErrSpecNotApproved is the error a dispatch returns for a ticket whose spec has no approval.
type ErrSpecNotApproved struct{ Ticket api.TicketID }

func (e ErrSpecNotApproved) Error() string {
	return fmt.Sprintf("spec approval: ticket %s is not started because its spec is not approved; "+
		"a person approves it by adding the %q label (config key spec_approval is on)", e.Ticket, LabelSpecApproved)
}

// ErrSpecChanged is the error a dispatch returns for a ticket whose title or body changed after
// Approver approved it. The label alone no longer counts; the approval is for the old text.
type ErrSpecChanged struct {
	Ticket   api.TicketID
	Approver string
}

func (e ErrSpecChanged) Error() string {
	return fmt.Sprintf("spec approval: ticket %s is not started because its title or body changed after %s approved it; "+
		"a person re-approves it by removing and re-adding the %q label", e.Ticket, e.Approver, LabelSpecApproved)
}

// SpecApproval is what the gate records when it first sees the approval label on a ticket.
type SpecApproval struct {
	Hash     string    `json:"hash"`     // SpecHash of the ticket at approval
	Approver string    `json:"approver"` // who added the label, or "unknown" when the tracker cannot say
	At       time.Time `json:"at"`
}

// SpecHash is the content hash an approval binds to: the ticket's title and body.
func SpecHash(t api.Ticket) string {
	h := sha256.New()
	h.Write([]byte(t.Title))
	h.Write([]byte{0})
	h.Write([]byte(t.Body))
	return hex.EncodeToString(h.Sum(nil))
}

// Approvals keeps one SpecApproval per ticket.
type Approvals interface {
	Get(id api.TicketID) (SpecApproval, bool, error)
	Put(id api.TicketID, a SpecApproval) error
	Drop(id api.TicketID) error
}

// LabelActor is the optional Tracker read for who last added label to a ticket.
type LabelActor interface {
	LabeledBy(ctx context.Context, id api.TicketID, label string) (string, error)
}

// RequireSpecApproval returns d unchanged when on is false. Otherwise every Dispatch first reads
// the ticket from tickets and refuses with ErrSpecNotApproved unless a person labelled it
// LabelSpecApproved, so both the loop and a manual dispatch stop before a session starts. The first
// time the gate sees the label it records the SpecHash and the approver in approvals; a later
// dispatch whose hash differs is refused with ErrSpecChanged. Removing the label drops the record,
// so re-adding it approves the current text.
func RequireSpecApproval(d api.Dispatcher, tickets api.Tracker, approvals Approvals, on bool) api.Dispatcher {
	if !on {
		return d
	}
	return specGate{Dispatcher: d, tickets: tickets, approvals: approvals, now: time.Now}
}

type specGate struct {
	api.Dispatcher
	tickets   api.Tracker
	approvals Approvals
	now       func() time.Time
}

func (g specGate) Dispatch(ctx context.Context, b api.Brief) (api.Session, error) {
	t, err := g.tickets.Get(ctx, b.Ticket)
	if err != nil {
		return api.Session{}, fmt.Errorf("spec approval: read ticket %s: %w", b.Ticket, err)
	}
	if !slices.Contains(t.Labels, LabelSpecApproved) {
		if err := g.approvals.Drop(b.Ticket); err != nil {
			return api.Session{}, fmt.Errorf("spec approval: %w", err)
		}
		return api.Session{}, ErrSpecNotApproved{Ticket: b.Ticket}
	}
	if err := g.check(ctx, t); err != nil {
		return api.Session{}, err
	}
	return g.Dispatcher.Dispatch(ctx, b)
}

// check records the approval on first sight and refuses a ticket whose text changed since.
func (g specGate) check(ctx context.Context, t api.Ticket) error {
	a, ok, err := g.approvals.Get(t.ID)
	if err != nil {
		return fmt.Errorf("spec approval: %w", err)
	}
	if ok {
		if a.Hash != SpecHash(t) {
			return ErrSpecChanged{Ticket: t.ID, Approver: a.Approver}
		}
		return nil
	}
	who := "unknown"
	if la, can := g.tickets.(LabelActor); can {
		if who, err = la.LabeledBy(ctx, t.ID, LabelSpecApproved); err != nil {
			return fmt.Errorf("spec approval: who approved %s: %w", t.ID, err)
		}
	}
	if err := g.approvals.Put(t.ID, SpecApproval{Hash: SpecHash(t), Approver: who, At: g.now().UTC()}); err != nil {
		return fmt.Errorf("spec approval: %w", err)
	}
	return nil
}

// FileApprovals is Approvals kept as one JSON object in a file, rewritten on each change.
type FileApprovals struct {
	mu   sync.Mutex
	path string
	m    map[api.TicketID]SpecApproval
}

// OpenFileApprovals reads path, which may not exist yet.
func OpenFileApprovals(path string) (*FileApprovals, error) {
	f := &FileApprovals{path: path, m: map[api.TicketID]SpecApproval{}}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, fmt.Errorf("spec approvals: %w", err)
	}
	if err := json.Unmarshal(raw, &f.m); err != nil {
		return nil, fmt.Errorf("spec approvals: %s: %w", path, err)
	}
	return f, nil
}

func (f *FileApprovals) Get(id api.TicketID) (SpecApproval, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.m[id]
	return a, ok, nil
}

func (f *FileApprovals) Put(id api.TicketID, a SpecApproval) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[id] = a
	return f.save()
}

func (f *FileApprovals) Drop(id api.TicketID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.m[id]; !ok {
		return nil
	}
	delete(f.m, id)
	return f.save()
}

func (f *FileApprovals) save() error {
	raw, err := json.MarshalIndent(f.m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}
