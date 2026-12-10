package local

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/internal/runtime"
	"github.com/KaaS-team/factory/pkg/sandbox"
)

// TestMain lets this test binary act as the jail helper the sandbox re-executes, and as a fake ACP agent.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_ACP") != "" {
		os.Exit(fakeACPServer(os.Args[1:], os.Stdin, os.Stdout))
	}
	if err := sandbox.MaybeEnter(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := runtime.MaybeEnter(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func sandboxed(t *testing.T, body string, environ []string) (*Dispatcher, string) {
	t.Helper()
	wt := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d, err := New(ctx, Config{Worktrees: dirWorktrees{wt}, Binary: script(t, body), Environ: environ, Sandbox: true, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	return d, wt
}

// Acceptance: with sandbox on, the built command is the jail helper carrying the argv and an
// environment with no provider key; the parent environment never reaches the process directly.
func TestSandboxCommandWrapsArgvAndDropsProviderKeys(t *testing.T) {
	parent := []string{"PATH=" + os.Getenv("PATH"), "ANTHROPIC_API_KEY=k1", "OPENAI_API_KEY=k2"}
	d, wt := sandboxed(t, "true\n", parent)
	bin := d.cfg.Binary
	cmd, err := d.command(context.Background(), []string{bin, "-p"}, wt, "factory/7-a1", childEnv(parent, nil), "")
	if err != nil {
		t.Fatal(err)
	}
	self, _ := os.Executable()
	if cmd.Path != self || cmd.Dir != wt {
		t.Fatalf("path %q dir %q, want the helper %q in %q", cmd.Path, cmd.Dir, self, wt)
	}
	if len(cmd.Env) != 1 || !strings.HasPrefix(cmd.Env[0], "KAAS_SANDBOX_HELPER=") {
		t.Fatalf("env is not only the helper request: %v", cmd.Env)
	}
	req := cmd.Env[0]
	if !strings.Contains(req, bin) || strings.Contains(req, "ANTHROPIC_") || strings.Contains(req, "OPENAI_") {
		t.Fatalf("request lacks the argv or leaks a key: %s", req)
	}
}

func TestSandboxOffRunsTheAgentDirectly(t *testing.T) {
	d, wt := newLocal(t, "true\n", nil)
	cmd, err := d.command(context.Background(), []string{d.cfg.Binary}, wt, "factory/7-a1", []string{"A=1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != d.cfg.Binary || len(cmd.Env) != 1 || cmd.Env[0] != "A=1" {
		t.Fatalf("path %q env %v", cmd.Path, cmd.Env)
	}
}

// Dispatch through the helper end to end: the agent runs in its worktree and sees no provider key.
func TestSandboxDispatchRunsAgent(t *testing.T) {
	parent := []string{"PATH=" + os.Getenv("PATH"), "ANTHROPIC_API_KEY=k1"}
	d, wt := sandboxed(t, "env > env.txt\n", parent)
	s, err := d.Dispatch(context.Background(), bf)
	if err != nil {
		t.Fatal(err)
	}
	wait(t, d, s)
	got := read(t, wt+"/env.txt")
	if strings.Contains(got, "ANTHROPIC_") || !strings.Contains(got, "PATH=") {
		t.Fatalf("env:\n%s", got)
	}
}

// Runtime "remote" sends the agent to the sandbox service instead of running it here, even with
// Sandbox off: the output comes from the fake service, and the local binary is never run.
func TestRemoteRuntimeRunsTheAgentOnTheService(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sandboxes", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"id":"b1"}`)) })
	mux.HandleFunc("POST /sandboxes/b1/exec", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"stream":"stdout","data":"from the box\n"}` + "\n" + `{"exit":0}` + "\n"))
	})
	mux.HandleFunc("DELETE /sandboxes/b1", func(http.ResponseWriter, *http.Request) {})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("FACTORY_SANDBOX_URL", srv.URL)
	t.Setenv("FACTORY_SANDBOX_TOKEN", "tok")
	d, err := New(t.Context(), Config{Worktrees: dirWorktrees{t.TempDir()}, Runtime: "remote", Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := d.command(t.Context(), []string{"/nonexistent/agent", "--go"}, t.TempDir(), "factory/7-a1", []string{"A=1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.Output()
	if err != nil || string(out) != "from the box\n" {
		t.Fatalf("out %q err %v", out, err)
	}
}

// Runtime "microsandbox" runs the agent in a box on that runtime, started from the warm image the
// worktree's .factory/setup.json describes: the image is built once, then the agent runs in a box
// made from it, and the local binary is never run.
func TestBoxRuntimeRunsTheAgentFromTheWarmImage(t *testing.T) {
	var mu sync.Mutex
	var images []string
	var creates []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /images", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if slices.Contains(images, r.URL.Query().Get("ref")) {
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /sandboxes", func(w http.ResponseWriter, r *http.Request) {
		var spec struct{ Image string }
		_ = json.NewDecoder(r.Body).Decode(&spec)
		mu.Lock()
		creates = append(creates, spec.Image)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"id":"b1"}`))
	})
	mux.HandleFunc("POST /sandboxes/b1/snapshot", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Ref string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		images = append(images, body.Ref)
		mu.Unlock()
	})
	mux.HandleFunc("POST /sandboxes/b1/exec", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"stream":"stdout","data":"from the box\n"}` + "\n" + `{"exit":0}` + "\n"))
	})
	mux.HandleFunc("DELETE /sandboxes/b1", func(http.ResponseWriter, *http.Request) {})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Setenv("FACTORY_SANDBOX_URL", srv.URL)
	t.Setenv("FACTORY_SANDBOX_TOKEN", "tok")
	wt := t.TempDir()
	setup := runtime.Setup{Image: "base:1", Run: []string{"make deps"}}
	if err := runtime.WriteSetup(wt, setup); err != nil {
		t.Fatal(err)
	}
	d, err := New(t.Context(), Config{Worktrees: dirWorktrees{t.TempDir()}, Runtime: runtime.Microsandbox, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := d.command(t.Context(), []string{"/nonexistent/agent", "--go"}, wt, "factory/7-a1", []string{"A=1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.Output()
	if err != nil || string(out) != "from the box\n" {
		t.Fatalf("out %q err %v", out, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"base:1", setup.Ref()}; !slices.Equal(creates, want) {
		t.Fatalf("boxes created from %q, want the base then the warm image %q", creates, want)
	}
}

// recordingService is a fake remote sandbox service that records each call. It holds no images, so
// the first HasImage misses and runtime.Warm builds one; Snapshot then saves it.
type recordingService struct {
	mu      sync.Mutex
	next    int
	calls   []string
	creates []string // the image each Create asked for
	images  map[string]bool
}

func (s *recordingService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == "GET" && parts[0] == "images":
		s.calls = append(s.calls, "HasImage")
		if !s.images[r.URL.Query().Get("ref")] {
			http.NotFound(w, r)
		}
	case r.Method == "POST" && len(parts) == 1:
		var spec struct{ Image string }
		_ = json.NewDecoder(r.Body).Decode(&spec)
		s.calls = append(s.calls, "Create")
		s.creates = append(s.creates, spec.Image)
		s.next++
		_, _ = fmt.Fprintf(w, `{"id":"b%d"}`, s.next)
	case r.Method == "POST" && len(parts) == 3 && parts[2] == "exec":
		s.calls = append(s.calls, "Exec")
		_, _ = w.Write([]byte(`{"exit":0}` + "\n"))
	case r.Method == "POST" && len(parts) == 3 && parts[2] == "snapshot":
		var req struct{ Ref string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		s.calls = append(s.calls, "Snapshot")
		s.images[req.Ref] = true
	case r.Method == "DELETE" && len(parts) == 2:
		s.calls = append(s.calls, "Destroy")
	default:
		http.Error(w, "bad route", http.StatusBadRequest)
	}
}

// #771: a remote run goes through runtime.Start, which calls runtime.Warm because the worktree has
// a setup file. Each is called exactly once: one HasImage (Warm's probe), one warm build that ends
// in Snapshot, and one agent box created from the warm image (Start's Create).
func TestRemoteRuntimeStartsFromTheWarmImage(t *testing.T) {
	svc := &recordingService{images: map[string]bool{}}
	srv := httptest.NewServer(svc)
	t.Cleanup(srv.Close)
	t.Setenv("FACTORY_SANDBOX_URL", srv.URL)
	t.Setenv("FACTORY_SANDBOX_TOKEN", "tok")
	wt := t.TempDir()
	setup := runtime.Setup{Image: "base", Run: []string{"echo ready"}}
	if err := runtime.WriteSetup(wt, setup); err != nil {
		t.Fatal(err)
	}
	d, err := New(t.Context(), Config{Worktrees: dirWorktrees{t.TempDir()}, Runtime: runtime.Remote, Now: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := d.command(t.Context(), []string{"/nonexistent/agent", "--go"}, wt, "factory/7-a1", []string{"A=1"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run: %v\n%s", err, out)
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	want := []string{"HasImage", "Create", "Exec", "Snapshot", "Destroy", "Create", "Exec", "Destroy"}
	if !slices.Equal(svc.calls, want) {
		t.Fatalf("calls %v, want %v (Warm once, then Start once)", svc.calls, want)
	}
	if wantImg := []string{"base", setup.Ref()}; !slices.Equal(svc.creates, wantImg) {
		t.Fatalf("create images %v, want %v: the agent box must start from the warm image", svc.creates, wantImg)
	}
}
