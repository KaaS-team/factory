package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/KaaS-team/factory/pkg/sandbox"
	"github.com/KaaS-team/factory/pkg/sandbox/remote"
)

// helperEnv carries the box request from Command to MaybeEnter in the re-executed binary.
const helperEnv = "FACTORY_RUNTIME_HELPER"

// Known reports whether name is a runtime Open accepts.
func Known(name string) bool {
	return name == Docker || name == Microsandbox || name == E2B || name == Remote
}

type boxRequest struct {
	Runtime string            `json:"runtime"`
	Spec    remote.CreateSpec `json:"spec"`
	Argv    []string          `json:"argv"`
}

// Command returns a command that runs argv in a box on the runtime called name. The box starts
// from the repo's warm image when spec.Workdir holds a setup file (built on first use), otherwise
// from spec as given. The command re-executes this binary, whose main must call MaybeEnter, so
// callers still get an *exec.Cmd with stdout, stderr and the box's exit status. The service URL
// and token travel in the helper's environment only.
func Command(ctx context.Context, name string, spec remote.CreateSpec, argv []string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		return nil, errors.New("runtime: no command")
	}
	if _, err := Open(name); err != nil {
		return nil, err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("runtime: %w", err)
	}
	payload, err := json.Marshal(boxRequest{Runtime: name, Spec: spec, Argv: argv})
	if err != nil {
		return nil, fmt.Errorf("runtime: %w", err)
	}
	cmd := exec.CommandContext(ctx, self)
	sandbox.OwnGroup(cmd)
	cmd.Cancel = func() error { return sandbox.KillGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = []string{helperEnv + "=" + string(payload)}
	// The docker CLI needs PATH and finds its daemon and config through these; the remote
	// runtimes need the service URL and token.
	for _, k := range []string{"PATH", "HOME", "DOCKER_HOST", "DOCKER_CONFIG", remote.EnvURL, remote.EnvToken} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	return cmd, nil
}

// MaybeEnter must run early in main. In a process Command started it runs the box, exits with the
// box's status, and returns only on an error before the box ran. Anywhere else it returns nil.
func MaybeEnter() error {
	raw, ok := os.LookupEnv(helperEnv)
	if !ok {
		return nil
	}
	var req boxRequest
	if err := json.Unmarshal([]byte(raw), &req); err != nil || len(req.Argv) == 0 {
		return errors.New("runtime: bad helper request")
	}
	rt, err := Open(req.Runtime)
	if err != nil {
		return err
	}
	ctx := context.Background()
	create := func(ctx context.Context) (string, error) {
		return Start(ctx, rt, req.Spec.Workdir, req.Spec, os.Stderr)
	}
	err = sandbox.RunRemote(ctx, create, rt, func(id string) error {
		return rt.Exec(ctx, id, req.Argv, os.Stdout, os.Stderr)
	})
	var ee *remote.ExitError
	if errors.As(err, &ee) {
		os.Exit(ee.Code)
	}
	if err != nil {
		return err
	}
	os.Exit(0)
	return nil
}
