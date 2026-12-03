package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/KaaS-team/factory/pkg/sandbox/remote"
)

// fake is an in-memory runtime. Each box is a map of files; images are saved copies of one.
// Exec understands `sh -c` with "; "-separated `echo X`, `echo X >&2`, `echo X > path`, `cat path` and `exit N`.
type fake struct {
	mu      sync.Mutex
	next    int
	boxes   map[string]map[string]string
	images  map[string]map[string]string
	creates int
}

func newFakeRuntime() *fake {
	return &fake{boxes: map[string]map[string]string{}, images: map[string]map[string]string{"base": {}}}
}

func (f *fake) Create(_ context.Context, spec remote.CreateSpec) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	img, ok := f.images[spec.Image]
	if !ok {
		return "", fmt.Errorf("no such image %q", spec.Image)
	}
	f.next++
	f.creates++
	id := "box" + strconv.Itoa(f.next)
	files := map[string]string{}
	for k, v := range img {
		files[k] = v
	}
	f.boxes[id] = files
	return id, nil
}

func (f *fake) box(id string) (map[string]string, error) {
	b, ok := f.boxes[id]
	if !ok {
		return nil, fmt.Errorf("no such box %q", id)
	}
	return b, nil
}

func (f *fake) Exec(_ context.Context, id string, argv []string, stdout, stderr io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.box(id)
	if err != nil {
		return err
	}
	if len(argv) != 3 || argv[0] != "sh" || argv[1] != "-c" {
		return fmt.Errorf("fake runs only sh -c, got %q", argv)
	}
	for _, c := range strings.Split(argv[2], "; ") {
		word, rest, _ := strings.Cut(c, " ")
		switch {
		case word == "exit":
			n, _ := strconv.Atoi(rest)
			if n != 0 {
				return &remote.ExitError{Code: n}
			}
			return nil
		case word == "cat":
			v, ok := b[rest]
			if !ok {
				return &remote.ExitError{Code: 1}
			}
			_, _ = io.WriteString(stdout, v)
		case word == "echo" && strings.HasSuffix(rest, " >&2"):
			_, _ = io.WriteString(stderr, strings.TrimSuffix(rest, " >&2")+"\n")
		case word == "echo" && strings.Contains(rest, " > "):
			text, path, _ := strings.Cut(rest, " > ")
			b[path] = text + "\n"
		case word == "echo":
			_, _ = io.WriteString(stdout, rest+"\n")
		default:
			return &remote.ExitError{Code: 127}
		}
	}
	return nil
}

func (f *fake) CopyIn(_ context.Context, id, path string, r io.Reader) error {
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.box(id)
	if err != nil {
		return err
	}
	b[path] = string(data)
	return nil
}

func (f *fake) CopyOut(_ context.Context, id, path string, w io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.box(id)
	if err != nil {
		return err
	}
	v, ok := b[path]
	if !ok {
		return fmt.Errorf("no such file %q", path)
	}
	_, err = io.WriteString(w, v)
	return err
}

func (f *fake) Destroy(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.boxes, id)
	return nil
}

func (f *fake) Snapshot(_ context.Context, id, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.box(id)
	if err != nil {
		return err
	}
	img := map[string]string{}
	for k, v := range b {
		img[k] = v
	}
	f.images[ref] = img
	return nil
}

func (f *fake) HasImage(_ context.Context, ref string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.images[ref]
	return ok, nil
}

// ServeHTTP serves the fake as the remote sandbox API that remote.Client speaks.
func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	fail := func(err error) { http.Error(w, err.Error(), http.StatusNotFound) }
	switch {
	case r.Method == "GET" && parts[0] == "images":
		if ok, _ := f.HasImage(ctx, r.URL.Query().Get("ref")); !ok {
			http.NotFound(w, r)
		}
	case r.Method == "POST" && len(parts) == 1:
		var spec remote.CreateSpec
		_ = json.NewDecoder(r.Body).Decode(&spec)
		id, err := f.Create(ctx, spec)
		if err != nil {
			fail(err)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	case r.Method == "POST" && len(parts) == 3 && parts[2] == "exec":
		var req struct{ Argv []string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		var out, errOut strings.Builder
		err := f.Exec(ctx, parts[1], req.Argv, &out, &errOut)
		code := 0
		var ee *remote.ExitError
		if errors.As(err, &ee) {
			code = ee.Code
		} else if err != nil {
			fail(err)
			return
		}
		enc := json.NewEncoder(w)
		_ = enc.Encode(map[string]string{"stream": "stdout", "data": out.String()})
		_ = enc.Encode(map[string]string{"stream": "stderr", "data": errOut.String()})
		_ = enc.Encode(map[string]int{"exit": code})
	case r.Method == "POST" && len(parts) == 3 && parts[2] == "snapshot":
		var req struct{ Ref string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := f.Snapshot(ctx, parts[1], req.Ref); err != nil {
			fail(err)
		}
	case r.Method == "PUT" && len(parts) == 3:
		if err := f.CopyIn(ctx, parts[1], r.URL.Query().Get("path"), r.Body); err != nil {
			fail(err)
		}
	case r.Method == "GET" && len(parts) == 3:
		if err := f.CopyOut(ctx, parts[1], r.URL.Query().Get("path"), w); err != nil {
			fail(err)
		}
	case r.Method == "DELETE" && len(parts) == 2:
		f.mu.Lock()
		_, ok := f.boxes[parts[1]]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = f.Destroy(ctx, parts[1])
	default:
		http.Error(w, "bad route", http.StatusBadRequest)
	}
}
