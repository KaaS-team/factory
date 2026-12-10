// Package runtime picks where an agent's box runs (docker on this host, or a microsandbox or E2B
// style service) and keeps a warm image per repo. The agent writes .factory/setup.json once; the
// first run builds an image from it and every later run with the same setup starts from that image.
package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/KaaS-team/factory/pkg/sandbox"
	"github.com/KaaS-team/factory/pkg/sandbox/remote"
)

// Runtime is a box backend that can also save a box as an image and find it again.
type Runtime interface {
	sandbox.Session
	Create(ctx context.Context, spec remote.CreateSpec) (string, error)
	Snapshot(ctx context.Context, id, ref string) error
	HasImage(ctx context.Context, ref string) (bool, error)
}

// Runtime names Open accepts.
const (
	Docker       = "docker"
	Microsandbox = "microsandbox"
	E2B          = "e2b"
	// Remote is the generic sandbox service, sandbox_runtime "remote". It runs through Start like
	// the others, so a repo's setup file gives it a warm image too.
	Remote = sandbox.BackendRemote
)

// Open returns the runtime called name. Microsandbox, E2B and Remote all use the remote client,
// which reads FACTORY_SANDBOX_URL and FACTORY_SANDBOX_TOKEN.
func Open(name string) (Runtime, error) {
	switch name {
	case Docker:
		return remote.Docker{}, nil
	case Microsandbox, E2B, Remote:
		return remote.FromEnv()
	}
	return nil, fmt.Errorf("runtime %q: want %s, %s, %s or %s", name, Docker, Microsandbox, E2B, Remote)
}

// SetupFile is where the agent records how to prepare a box, relative to the repo root.
const SetupFile = ".factory/setup.json"

// ErrSetupExists is returned by WriteSetup when the repo already has a setup file.
var ErrSetupExists = errors.New("runtime: " + SetupFile + " already exists")

// Setup is the content of SetupFile: a base image and shell steps that prepare it.
type Setup struct {
	Image string   `json:"image"`
	Run   []string `json:"run"`
}

// Validate rejects a setup with no image or an empty step.
func (s Setup) Validate() error {
	if strings.TrimSpace(s.Image) == "" {
		return errors.New("runtime: setup needs an image")
	}
	for i, r := range s.Run {
		if strings.TrimSpace(r) == "" {
			return fmt.Errorf("runtime: setup step %d is empty", i)
		}
	}
	return nil
}

// Ref is the warm image name for this setup. Any change to the image or a step changes it.
func (s Setup) Ref() string {
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return "factory-warm:" + hex.EncodeToString(sum[:])[:16]
}

// LoadSetup reads SetupFile under repo. ok is false when the repo has none.
func LoadSetup(repo string) (s Setup, ok bool, err error) {
	b, err := os.ReadFile(filepath.Join(repo, SetupFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Setup{}, false, nil
	}
	if err != nil {
		return Setup{}, false, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return Setup{}, false, fmt.Errorf("runtime: %s: %w", SetupFile, err)
	}
	if err := s.Validate(); err != nil {
		return Setup{}, false, fmt.Errorf("%w (%s)", err, SetupFile)
	}
	return s, true, nil
}

// WriteSetup writes SetupFile under repo. It writes once: an existing file is ErrSetupExists.
func WriteSetup(repo string, s Setup) error {
	if err := s.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(repo, SetupFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return ErrSetupExists
	}
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	return errors.Join(werr, f.Close())
}

// DraftFile is where a run's agent writes the setup it proposes, relative to its worktree. The
// agent never writes SetupFile itself: AdoptDraft validates the draft and writes SetupFile through
// WriteSetup.
const DraftFile = ".factory/setup.draft.json"

// Ask is the prompt text that asks a run's agent for a setup draft. It is empty when repo already
// has a setup file, valid or not, so the agent is asked until one is adopted and then never again.
func Ask(repo string) string {
	if _, err := os.Stat(filepath.Join(repo, SetupFile)); !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	return "\n\nThis repo has no box setup yet. Before you finish, write " + DraftFile +
		` as JSON {"image": "<base container image>", "run": ["<shell step>", ...]} with the steps that install this repo's toolchain and dependencies. Do not commit it; the factory reads it after the run.`
}

// AdoptDraft reads DraftFile under work, removes it, and writes it as SetupFile under repo through
// WriteSetup, which validates it and writes once. adopted is false when work has no draft or repo
// already has a setup. A draft that is not valid JSON of Setup's fields, or fails Validate, is an error
// and is not written.
func AdoptDraft(work, repo string) (adopted bool, err error) {
	path := filepath.Join(work, DraftFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	var s Setup
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return false, fmt.Errorf("runtime: %s: %w", DraftFile, err)
	}
	switch err := WriteSetup(repo, s); {
	case errors.Is(err, ErrSetupExists):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%w (%s)", err, DraftFile)
	}
	return true, nil
}

// warming serialises builds of one ref in this process, so parallel runs build it once.
var warming sync.Map

// Warm returns the warm image for s, building it on rt when rt does not have it yet. reused says
// whether an existing image was used. Steps run with network on, and their output goes to log. A
// failed build saves no image.
func Warm(ctx context.Context, rt Runtime, s Setup, log io.Writer) (ref string, reused bool, err error) {
	if err := s.Validate(); err != nil {
		return "", false, err
	}
	ref = s.Ref()
	mu, _ := warming.LoadOrStore(ref, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if ok, err := rt.HasImage(ctx, ref); err != nil || ok {
		return ref, ok, err
	}
	create := func(ctx context.Context) (string, error) {
		return rt.Create(ctx, remote.CreateSpec{Image: s.Image, AllowNet: true})
	}
	err = sandbox.RunRemote(ctx, create, rt, func(id string) error {
		for i, step := range s.Run {
			if err := rt.Exec(ctx, id, []string{"sh", "-c", step}, log, log); err != nil {
				return fmt.Errorf("runtime: setup step %d: %w", i, err)
			}
		}
		return rt.Snapshot(ctx, id, ref)
	})
	if err != nil {
		return "", false, err
	}
	return ref, false, nil
}

// Start creates a box for the repo at dir. When the repo has a setup file the box starts from its
// warm image, built on first use; otherwise spec is used as given.
func Start(ctx context.Context, rt Runtime, dir string, spec remote.CreateSpec, log io.Writer) (string, error) {
	s, ok, err := LoadSetup(dir)
	if err != nil {
		return "", err
	}
	if ok {
		if spec.Image, _, err = Warm(ctx, rt, s, log); err != nil {
			return "", err
		}
	}
	return rt.Create(ctx, spec)
}
