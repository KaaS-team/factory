package remote_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/KaaS-team/factory/pkg/sandbox"
	"github.com/KaaS-team/factory/pkg/sandbox/remote"
)

var _ sandbox.Session = (*remote.Client)(nil)

// fake is an in-memory remote sandbox API.
type fake struct {
	mu        sync.Mutex
	files     map[string][]byte
	live      map[string]bool
	destroyed int
	exit      int
}

func (f *fake) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.Method == "POST" && len(parts) == 1:
			f.live["box1"] = true
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "box1"})
		case r.Method == "POST" && len(parts) == 3 && parts[2] == "exec":
			_, _ = io.WriteString(w, `{"stream":"stdout","data":"hello "}`+"\n"+`{"stream":"stderr","data":"warn"}`+"\n"+`{"stream":"stdout","data":"world"}`+"\n")
			_ = json.NewEncoder(w).Encode(map[string]int{"exit": f.exit})
		case r.Method == "PUT" && len(parts) == 3:
			b, _ := io.ReadAll(r.Body)
			f.files[r.URL.Query().Get("path")] = b
		case r.Method == "GET" && len(parts) == 3:
			b, ok := f.files[r.URL.Query().Get("path")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(b)
		case r.Method == "DELETE" && len(parts) == 2:
			delete(f.live, parts[1])
			f.destroyed++
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	})
}

func newFake(t *testing.T) (*fake, *remote.Client) {
	f := &fake{files: map[string][]byte{}, live: map[string]bool{}}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	c, err := remote.New(srv.URL, "tok", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return f, c
}

func create(c *remote.Client) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) { return c.Create(ctx, remote.CreateSpec{Workdir: "/work"}) }
}

func TestFullCycle(t *testing.T) {
	f, c := newFake(t)
	var out, errOut bytes.Buffer
	var got bytes.Buffer
	err := sandbox.RunRemote(t.Context(), create(c), c, func(id string) error {
		if err := c.CopyIn(t.Context(), id, "/work/in.txt", strings.NewReader("payload")); err != nil {
			return err
		}
		if err := c.Exec(t.Context(), id, []string{"echo"}, &out, &errOut); err != nil {
			return err
		}
		return c.CopyOut(t.Context(), id, "/work/in.txt", &got)
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != "hello world" || errOut.String() != "warn" {
		t.Fatalf("stdout %q stderr %q", out.String(), errOut.String())
	}
	if got.String() != "payload" {
		t.Fatalf("copy out %q", got.String())
	}
	if f.destroyed != 1 || len(f.live) != 0 {
		t.Fatalf("destroyed=%d live=%v", f.destroyed, f.live)
	}
}

func TestDestroyWhenExecFails(t *testing.T) {
	f, c := newFake(t)
	f.exit = 3
	err := sandbox.RunRemote(t.Context(), create(c), c, func(id string) error {
		return c.Exec(t.Context(), id, []string{"false"}, io.Discard, io.Discard)
	})
	var ee *remote.ExitError
	if !asExit(err, &ee) || ee.Code != 3 {
		t.Fatalf("want exit 3, got %v", err)
	}
	if f.destroyed != 1 {
		t.Fatalf("destroy calls = %d, want 1", f.destroyed)
	}
}

func TestDestroyWhenContextCancelled(t *testing.T) {
	f, c := newFake(t)
	ctx, cancel := context.WithCancel(t.Context())
	_ = sandbox.RunRemote(ctx, create(c), c, func(id string) error {
		cancel()
		return c.Exec(ctx, id, []string{"x"}, io.Discard, io.Discard)
	})
	if f.destroyed != 1 {
		t.Fatalf("destroy calls = %d, want 1", f.destroyed)
	}
}

func TestBadTokenAndEnv(t *testing.T) {
	f, _ := newFake(t)
	_ = f
	c := wrongToken(t)
	if _, err := c.Create(t.Context(), remote.CreateSpec{}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want 401, got %v", err)
	}
	t.Setenv(remote.EnvURL, "")
	if _, err := remote.FromEnv(); err == nil {
		t.Fatal("want error for missing url")
	}
	t.Setenv(remote.EnvURL, "http://x")
	t.Setenv(remote.EnvToken, "")
	if _, err := remote.FromEnv(); err == nil {
		t.Fatal("want error for missing token")
	}
	t.Setenv(remote.EnvToken, "t")
	if _, err := remote.FromEnv(); err != nil {
		t.Fatal(err)
	}
}

func TestStreamWithoutExitIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"stream":"stdout","data":"x"}`+"\n")
	}))
	defer srv.Close()
	c, _ := remote.New(srv.URL, "t", nil)
	if err := c.Exec(t.Context(), "b", []string{"x"}, io.Discard, io.Discard); err == nil {
		t.Fatal("want error")
	}
}

func asExit(err error, target **remote.ExitError) bool { return errors.As(err, target) }

// wrongToken is a client for a fake server that wants the token "tok", holding another one.
func wrongToken(t *testing.T) *remote.Client {
	t.Helper()
	srv := httptest.NewServer((&fake{files: map[string][]byte{}, live: map[string]bool{}}).handler(t))
	t.Cleanup(srv.Close)
	c, err := remote.New(srv.URL, "wrong", srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestDockerCreateMountsWorkdir runs Create against a stand-in docker binary that records its
// arguments, so the gate checks the worktree bind mount without a docker daemon.
func TestDockerCreateMountsWorkdir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in docker is a shell script")
	}
	tmp := t.TempDir()
	bin, argsFile := filepath.Join(tmp, "docker"), filepath.Join(tmp, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\necho box1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	d := remote.Docker{Bin: bin}
	dir := filepath.Join(tmp, "work,tree")
	id, err := d.Create(t.Context(), remote.CreateSpec{Image: "img", Workdir: dir})
	if err != nil || id != "box1" {
		t.Fatalf("create: %q, %v", id, err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	mount := `type=bind,"source=` + dir + `","target=` + dir + `"`
	if i := slices.Index(args, "--mount"); i < 0 || i+1 >= len(args) || args[i+1] != mount {
		t.Fatalf("docker args %q lack --mount %s", args, mount)
	}
	if _, err := d.Create(t.Context(), remote.CreateSpec{Image: "img", Workdir: "rel/dir"}); err == nil {
		t.Fatal("a relative workdir was accepted")
	}
}
