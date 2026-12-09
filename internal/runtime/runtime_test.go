package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/runtime"
	"github.com/KaaS-team/factory/pkg/sandbox/remote"
)

var (
	_ runtime.Runtime = (*remote.Client)(nil)
	_ runtime.Runtime = remote.Docker{}
)

// conformance is what every runtime must do: run commands with split output and exit codes, move
// files, destroy idempotently, and turn a box into an image a later box starts from.
func conformance(t *testing.T, rt runtime.Runtime, base string) {
	t.Run("exec", func(t *testing.T) {
		id := create(t, rt, base)
		var out, errOut bytes.Buffer
		err := rt.Exec(t.Context(), id, []string{"sh", "-c", "echo out; echo err >&2; exit 3"}, &out, &errOut)
		var ee *remote.ExitError
		if !errors.As(err, &ee) || ee.Code != 3 {
			t.Fatalf("want exit 3, got %v", err)
		}
		if out.String() != "out\n" || errOut.String() != "err\n" {
			t.Fatalf("stdout %q stderr %q", out.String(), errOut.String())
		}
		if err := rt.Exec(t.Context(), id, []string{"sh", "-c", "exit 0"}, &out, &errOut); err != nil {
			t.Fatalf("exit 0: %v", err)
		}
	})
	t.Run("copy", func(t *testing.T) {
		id := create(t, rt, base)
		if err := rt.CopyIn(t.Context(), id, "/tmp/in.txt", strings.NewReader("payload")); err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if err := rt.CopyOut(t.Context(), id, "/tmp/in.txt", &got); err != nil {
			t.Fatal(err)
		}
		if got.String() != "payload" {
			t.Fatalf("copy out %q", got.String())
		}
	})
	t.Run("destroy twice", func(t *testing.T) {
		id := create(t, rt, base)
		for i := range 2 {
			if err := rt.Destroy(t.Context(), id); err != nil {
				t.Fatalf("destroy %d: %v", i, err)
			}
		}
	})
	t.Run("warm", func(t *testing.T) {
		nonce := fmt.Sprintf("n%d", time.Now().UnixNano())
		s := runtime.Setup{Image: base, Run: []string{"echo " + nonce + " > /tmp/warm.txt", "echo built"}}
		if ok, err := rt.HasImage(t.Context(), s.Ref()); err != nil || ok {
			t.Fatalf("fresh ref: has=%v err=%v", ok, err)
		}
		var log bytes.Buffer
		ref, reused, err := runtime.Warm(t.Context(), rt, s, &log)
		if err != nil || reused || ref != s.Ref() {
			t.Fatalf("first warm: ref=%q reused=%v err=%v", ref, reused, err)
		}
		t.Cleanup(func() { removeImage(rt, ref) })
		if log.String() != "built\n" {
			t.Fatalf("first warm log %q, want the step output", log.String())
		}
		log.Reset()
		if _, reused, err := runtime.Warm(t.Context(), rt, s, &log); err != nil || !reused || log.Len() != 0 {
			t.Fatalf("second warm: reused=%v err=%v log=%q, want reuse with no steps run", reused, err, log.String())
		}
		dir := t.TempDir()
		if err := runtime.WriteSetup(dir, s); err != nil {
			t.Fatal(err)
		}
		id, err := runtime.Start(t.Context(), rt, dir, remote.CreateSpec{}, &log)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = rt.Destroy(context.Background(), id) })
		var got bytes.Buffer
		if err := rt.CopyOut(t.Context(), id, "/tmp/warm.txt", &got); err != nil || got.String() != nonce+"\n" {
			t.Fatalf("started box lacks the setup output: %q %v", got.String(), err)
		}
	})
	t.Run("failed setup saves no image", func(t *testing.T) {
		s := runtime.Setup{Image: base, Run: []string{fmt.Sprintf("echo n%d; exit 4", time.Now().UnixNano())}}
		_, _, err := runtime.Warm(t.Context(), rt, s, &bytes.Buffer{})
		var ee *remote.ExitError
		if !errors.As(err, &ee) || ee.Code != 4 {
			t.Fatalf("want exit 4, got %v", err)
		}
		if ok, _ := rt.HasImage(t.Context(), s.Ref()); ok {
			t.Fatal("a failed setup saved an image")
		}
	})
}

func create(t *testing.T, rt runtime.Runtime, image string) string {
	t.Helper()
	id, err := rt.Create(t.Context(), remote.CreateSpec{Image: image})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rt.Destroy(context.Background(), id) })
	return id
}

func removeImage(rt runtime.Runtime, ref string) {
	if d, ok := rt.(remote.Docker); ok {
		_ = exec.Command(d.Bin, "rmi", "-f", ref).Run()
	}
}

func TestConformanceFake(t *testing.T) {
	f := newFakeRuntime()
	conformance(t, f, "base")
	if f.creates != 6 {
		t.Fatalf("creates = %d, want 6 (three plain boxes, two builds, one warm start)", f.creates)
	}
}

func TestConformanceRemoteClient(t *testing.T) {
	srv := httptest.NewServer(newFakeRuntime())
	t.Cleanup(srv.Close)
	c, err := remote.New(srv.URL, "tok", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	conformance(t, c, "base")
}

// dockerImage is a small image the Docker test pulls once.
const dockerImage = "busybox:1.36"

func TestConformanceDocker(t *testing.T) {
	if testing.Short() {
		t.Skip("docker test skipped in -short")
	}
	bin, err := exec.LookPath("docker")
	if err != nil || exec.Command(bin, "info").Run() != nil {
		t.Skip("no docker daemon")
	}
	if exec.Command(bin, "image", "inspect", dockerImage).Run() != nil && exec.Command(bin, "pull", dockerImage).Run() != nil {
		t.Skip("cannot pull " + dockerImage)
	}
	conformance(t, remote.Docker{Bin: bin}, dockerImage)
}

func TestSetupFile(t *testing.T) {
	dir := t.TempDir()
	if _, ok, err := runtime.LoadSetup(dir); ok || err != nil {
		t.Fatalf("no file: ok=%v err=%v", ok, err)
	}
	s := runtime.Setup{Image: "img", Run: []string{"make deps"}}
	if err := runtime.WriteSetup(dir, s); err != nil {
		t.Fatal(err)
	}
	if err := runtime.WriteSetup(dir, runtime.Setup{Image: "other"}); !errors.Is(err, runtime.ErrSetupExists) {
		t.Fatalf("second write: %v, want ErrSetupExists", err)
	}
	got, ok, err := runtime.LoadSetup(dir)
	if err != nil || !ok || got.Ref() != s.Ref() {
		t.Fatalf("load: %+v ok=%v err=%v", got, ok, err)
	}
	if (runtime.Setup{Image: "img", Run: []string{"make deps", "x"}}).Ref() == s.Ref() {
		t.Fatal("a new step kept the same ref")
	}
	for _, bad := range []string{`{"run":["x"]}`, `{"image":"i","run":[" "]}`, `{`} {
		if err := os.WriteFile(filepath.Join(dir, runtime.SetupFile), []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := runtime.LoadSetup(dir); err == nil {
			t.Fatalf("%s: want error", bad)
		}
	}
}

func TestOpen(t *testing.T) {
	if rt, err := runtime.Open(runtime.Docker); err != nil || rt == nil {
		t.Fatalf("docker: %v", err)
	}
	t.Setenv(remote.EnvURL, "")
	if _, err := runtime.Open(runtime.E2B); err == nil {
		t.Fatal("e2b without a service url: want error")
	}
	t.Setenv(remote.EnvURL, "http://sandbox.test")
	t.Setenv(remote.EnvToken, "t")
	for _, n := range []string{runtime.Microsandbox, runtime.E2B} {
		if _, err := runtime.Open(n); err != nil {
			t.Fatalf("%s: %v", n, err)
		}
	}
	if _, err := runtime.Open("podman"); err == nil {
		t.Fatal("unknown runtime: want error")
	}
}

func TestAdoptDraft(t *testing.T) {
	work, repo := t.TempDir(), t.TempDir()
	if ok, err := runtime.AdoptDraft(work, repo); ok || err != nil {
		t.Fatalf("no draft: %v %v", ok, err)
	}
	if runtime.Ask(repo) == "" {
		t.Fatal("a repo with no setup is not asked")
	}
	write := func(s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(work, ".factory"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, runtime.DraftFile), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{`{"image": ""}`, `{"image": "x", "extra": 1}`, `not json`} {
		write(bad)
		if ok, err := runtime.AdoptDraft(work, repo); ok || err == nil {
			t.Fatalf("%s adopted: %v", bad, err)
		}
	}
	write(`{"image": "alpine", "run": ["apk add go"]}`)
	if ok, err := runtime.AdoptDraft(work, repo); !ok || err != nil {
		t.Fatalf("adopt: %v %v", ok, err)
	}
	if runtime.Ask(repo) != "" {
		t.Fatal("asked again after adopting")
	}
	write(`{"image": "debian"}`)
	if ok, err := runtime.AdoptDraft(work, repo); ok || err != nil {
		t.Fatalf("second draft: %v %v", ok, err)
	}
	if s, _, _ := runtime.LoadSetup(repo); s.Image != "alpine" {
		t.Fatalf("setup rewritten: %+v", s)
	}
}
