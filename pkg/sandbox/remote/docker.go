package remote

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

// Docker runs boxes as containers through the docker CLI on this host. It has the same methods
// as Client, plus Snapshot and HasImage, so a warm setup can be committed to an image and reused.
type Docker struct {
	// Bin is the docker binary; empty means "docker" on PATH.
	Bin string
}

func (d Docker) bin() string {
	if d.Bin == "" {
		return "docker"
	}
	return d.Bin
}

// run executes one docker command. stdin, stdout and stderr may be nil; a failure carries
// docker's stderr when the caller did not take it.
func (d Docker) run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, d.bin(), args...)
	cmd.Stdin = stdin
	var msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if stderr == nil {
		cmd.Stderr = &msg
	}
	err := cmd.Run()
	var xe *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &xe) && stderr != nil:
		return &ExitError{Code: xe.ExitCode()}
	default:
		return fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(msg.String()))
	}
}

// Create starts a container from spec.Image that idles until Destroy. Without AllowNet it has no
// network. A Workdir is the host worktree: it is bind-mounted at the same path and is the working dir.
func (d Docker) Create(ctx context.Context, spec CreateSpec) (string, error) {
	if spec.Image == "" {
		return "", errors.New("docker: create needs an image")
	}
	args := []string{"run", "-d", "--init", "--label", "factory.box=1"}
	if !spec.AllowNet {
		args = append(args, "--network", "none")
	}
	if spec.Workdir != "" {
		mount, err := bindMount(spec.Workdir)
		if err != nil {
			return "", err
		}
		args = append(args, "--mount", mount, "-w", spec.Workdir)
	}
	for _, e := range spec.Env {
		args = append(args, "-e", e)
	}
	args = append(args, spec.Image, "sleep", "infinity")
	var out bytes.Buffer
	if err := d.run(ctx, nil, &out, nil, args...); err != nil {
		return "", err
	}
	id := strings.TrimSpace(out.String())
	if id == "" {
		return "", errors.New("docker: create returned no id")
	}
	return id, nil
}

// bindMount is the --mount value that binds the host dir dir at the same path in the box, so an
// agent there reads and writes the worktree. Docker parses the value as one CSV record, so a path
// with a comma or quote is quoted rather than split.
func bindMount(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("docker: workdir %q is not an absolute path", dir)
	}
	var b strings.Builder
	w := csv.NewWriter(&b)
	if err := w.Write([]string{"type=bind", "source=" + dir, "target=" + dir}); err != nil {
		return "", err
	}
	w.Flush()
	return strings.TrimSuffix(b.String(), "\n"), w.Error()
}

// Exec runs argv in the container. A non-zero exit status comes back as *ExitError.
func (d Docker) Exec(ctx context.Context, id string, argv []string, stdout, stderr io.Writer) error {
	return d.run(ctx, nil, stdout, stderr, append([]string{"exec", id}, argv...)...)
}

// CopyIn writes r to path inside the container.
func (d Docker) CopyIn(ctx context.Context, id, path string, r io.Reader) error {
	return d.run(ctx, r, io.Discard, nil, "exec", "-i", id, "sh", "-c", `cat > "$1"`, "sh", path)
}

// CopyOut streams the file at path inside the container to w.
func (d Docker) CopyOut(ctx context.Context, id, path string, w io.Writer) error {
	return d.run(ctx, nil, w, nil, "exec", id, "cat", "--", path)
}

// Destroy removes the container. One that is already gone is not an error.
func (d Docker) Destroy(ctx context.Context, id string) error {
	err := d.run(ctx, nil, io.Discard, nil, "rm", "-f", id)
	if err != nil && strings.Contains(err.Error(), "No such container") {
		return nil
	}
	return err
}

// Snapshot commits the container's filesystem to the image ref.
func (d Docker) Snapshot(ctx context.Context, id, ref string) error {
	return d.run(ctx, nil, io.Discard, nil, "commit", id, ref)
}

// HasImage reports whether the image ref exists on this host.
func (d Docker) HasImage(ctx context.Context, ref string) (bool, error) {
	err := d.run(ctx, nil, io.Discard, nil, "image", "inspect", ref)
	switch {
	case err == nil:
		return true, nil
	case strings.Contains(strings.ToLower(err.Error()), "no such image"):
		return false, nil
	}
	return false, err
}
