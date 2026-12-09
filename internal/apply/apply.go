// Package apply is the write half of the propose and apply split. The agent's session holds
// read-only tokens and ends by writing a Proposal. The apply job, the only holder of a write
// token, loads that proposal, runs the threat scan, and writes the files into its checkout only
// when the scan is clean. A refused proposal writes nothing.
package apply

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/KaaS-team/factory/internal/scan"
	"github.com/KaaS-team/factory/pkg/sandbox/egress"
)

// MaxProposal caps the bytes Load reads, so a session cannot exhaust the apply job.
const MaxProposal = 16 << 20

// Proposal is what an agent session hands the apply job: the task it worked on, the hosts that
// task may reach, and the files it changed.
type Proposal struct {
	Task    string        `json:"task"`
	Egress  []string      `json:"egress,omitempty"`
	Changes []scan.Change `json:"changes"`
}

// Refused is the error for a proposal the scan flagged. Findings lists every reason.
type Refused struct{ Findings []scan.Finding }

func (r *Refused) Error() string {
	parts := make([]string, len(r.Findings))
	for i, f := range r.Findings {
		parts[i] = f.String()
	}
	return "apply: proposal refused: " + strings.Join(parts, "; ")
}

// Load reads one proposal strictly: an unknown field, trailing data or more than MaxProposal
// bytes is an error, so a session cannot smuggle a field a later reader might trust.
func Load(r io.Reader) (Proposal, error) {
	var p Proposal
	dec := json.NewDecoder(io.LimitReader(r, MaxProposal+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Proposal{}, fmt.Errorf("apply: read proposal: %w", err)
	}
	if dec.InputOffset() > MaxProposal {
		return Proposal{}, fmt.Errorf("apply: proposal is over %d bytes", MaxProposal)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Proposal{}, errors.New("apply: trailing data after the proposal")
	}
	if p.Task == "" || len(p.Changes) == 0 {
		return Proposal{}, errors.New("apply: a proposal needs a task and at least one change")
	}
	return p, nil
}

// Check runs the threat scan against the proposal's own egress allowlist. It returns *Refused
// when the scan finds anything, or an error when the allowlist itself is invalid.
func Check(p Proposal) error {
	allow, err := egress.TaskAllowlist(p.Egress)
	if err != nil {
		return fmt.Errorf("apply: task %s: %w", p.Task, err)
	}
	if f := scan.Changes(p.Changes, allow); len(f) > 0 {
		return &Refused{Findings: f}
	}
	return nil
}

// Apply checks p and, only when it is clean, writes each change under dir. Writes go through
// os.Root, so a symlink already in the checkout cannot carry one outside it.
func Apply(dir string, p Proposal) error {
	if err := Check(p); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	defer func() { _ = root.Close() }()
	for _, c := range p.Changes {
		if c.Delete {
			err = root.Remove(c.Path)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		} else if err = root.MkdirAll(path.Dir(c.Path), 0o755); err == nil {
			err = root.WriteFile(c.Path, []byte(c.Content), 0o644)
		}
		if err != nil {
			return fmt.Errorf("apply: %s: %w", c.Path, err)
		}
	}
	return nil
}
