package k8s

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/dispatch/local"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func filesOf(m map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if v, ok := m[p]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("no such file " + p)
	}
}

// TestFromEnvRunsAgainstFakeCluster: a Config built by FromEnv, as `dispatcher: k8s` builds it,
// creates, runs and deletes a sandbox on a fake API server and runtime. The bearer tokens come
// from files and only allowed secrets reach the env file.
func TestFromEnvRunsAgainstFakeCluster(t *testing.T) {
	f := &fake{crd: true, bodies: map[string]string{}, files: map[string][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	env := map[string]string{
		EnvAPI: srv.URL, EnvTokenFile: "/k/token", EnvRuntimeURL: srv.URL + "/rt/{name}", EnvRuntimeTokenFile: "/k/rt",
		EnvImage: "base:1", EnvNamespace: "runs", EnvSecrets: "NPM_TOKEN", "NPM_TOKEN": secretValue, "OTHER": "nope",
		EnvProxyURL: "http://proxy.factory:3128", EnvProxyCIDR: "10.0.0.5/32",
	}
	cfg, err := FromEnv(envOf(env), filesOf(map[string]string{"/k/token": "kube-token\n", "/k/rt": "rt"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "kube-token" || cfg.RuntimeToken != "rt" || cfg.ProxyPort != 3128 || cfg.Namespace != "runs" {
		t.Fatalf("config: %+v", cfg)
	}
	if got := cfg.RuntimeURL("sb-1"); got != srv.URL+"/rt/sb-1" {
		t.Fatalf("runtime url %q", got)
	}
	if _, ok := cfg.Secrets("OTHER"); ok {
		t.Fatal("a secret the operator did not allow reached the sandbox")
	}
	dir := repoDir(t, "version = 1\nimage = \"base:2\"\nsecrets = [\"NPM_TOKEN\"]\n")
	cfg.Source = func(context.Context, api.Brief) (string, error) { return dir, nil }
	cfg.Presets = map[string]local.Preset{"claude": {Argv: func(local.Run) ([]string, error) { return []string{"agent"}, nil }}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d, err := New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.Dispatch(ctx, brief1())
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Wait(ctx, s); err != nil {
		t.Fatal(err)
	}
	col := "/apis/agents.x-k8s.io/v1alpha1/namespaces/runs/sandboxes"
	if f.count("POST "+col) != 1 || f.count("DELETE "+col+"/factory-t1-a1") != 1 || f.runExecs() != 1 || f.count("POST /rt/factory-t1-a1/sandboxes/factory-t1-a1/exec") < 1 {
		t.Fatalf("calls: %v", f.calls)
	}
	if !strings.Contains(string(f.files[envFile]), secretValue) {
		t.Fatalf("env file lacks the allowed secret: %q", f.files[envFile])
	}
}

func TestFromEnvInClusterDefaultsAndErrors(t *testing.T) {
	in := map[string]string{"KUBERNETES_SERVICE_HOST": "10.0.0.1", "KUBERNETES_SERVICE_PORT": "443", EnvRuntimeURL: "http://{name}.runs:8080"}
	_, err := FromEnv(envOf(in), filesOf(map[string]string{serviceAccount + "token": "sa", serviceAccount + "ca.crt": "not a cert"}))
	if err == nil || !strings.Contains(err.Error(), "holds no certificate") {
		t.Fatalf("in-cluster CA: got %v", err)
	}
	cfg, err := FromEnv(envOf(in), func(p string) ([]byte, error) {
		if p == serviceAccount+"token" {
			return []byte("sa"), nil
		}
		return nil, errors.New("absent")
	})
	if err == nil || cfg.APIURL != "https://10.0.0.1:443" || cfg.Token != "sa" {
		t.Fatalf("in-cluster defaults: %+v, %v", cfg, err)
	}
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{}, EnvAPI},
		{map[string]string{EnvAPI: "https://k", EnvRuntimeURL: "http://r", EnvTokenFile: "/missing"}, "token file"},
		{map[string]string{EnvAPI: "https://k", EnvRuntimeURL: "http://r", EnvProxyURL: "http://p:1"}, EnvProxyCIDR},
		{map[string]string{EnvAPI: "https://k", EnvRuntimeURL: "http://r", EnvProxyURL: "http://p", EnvProxyCIDR: "1.2.3.4/32"}, "must name a port"},
	} {
		if _, err := FromEnv(envOf(tc.env), filesOf(nil)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: got %v, want %q", tc.env, err, tc.want)
		}
	}
}
