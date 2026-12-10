package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/pkg/sandbox/egress"
)

// TestEgress_StartedProxyRefusesHostsOffTheAllowlist starts `factory egress` with egress.allow from
// config and sends two requests through it: the allowed host reaches the local server, the other is
// refused with 403 and never dialled.
func TestEgress_StartedProxyRefusesHostsOffTheAllowlist(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FACTORY_EGRESS_ALLOW", "allowed.example")
	hits := make(chan string, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits <- r.Host
		_, _ = io.WriteString(w, "upstream ok")
	}))
	t.Cleanup(upstream.Close)
	// Every name resolves to a public documentation address and every dial lands on the local
	// server, so only the allowlist decides.
	tuneEgress = func(p *egress.Proxy) {
		p.Lookup = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("203.0.113.7")}, nil }
		p.Dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
		}
	}
	t.Cleanup(func() { tuneEgress = nil })

	ctx, cancel := context.WithCancel(context.Background())
	pr, pw := io.Pipe()
	root := newRoot()
	root.SetOut(pw)
	root.SetArgs([]string{"egress", "--listen", "127.0.0.1:0"})
	done := make(chan error, 1)
	go func() { done <- root.ExecuteContext(ctx) }()
	line, err := bufio.NewReader(pr).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(strings.TrimSpace(line), "allow allowed.example") {
		t.Fatalf("banner = %q, want the allowlist from config", line)
	}
	addr := strings.Fields(strings.TrimPrefix(line, "egress proxy on "))[0]
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	pu, _ := url.Parse("http://" + addr)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	t.Cleanup(client.CloseIdleConnections)

	get := func(target string) (int, string) {
		t.Helper()
		resp, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get("http://allowed.example/"); code != http.StatusOK || body != "upstream ok" {
		t.Fatalf("allowed host: %d %q, want 200 from the upstream", code, body)
	}
	if h := <-hits; h != "allowed.example" {
		t.Fatalf("upstream saw Host %q, want allowed.example", h)
	}
	if code, body := get("http://denied.example/"); code != http.StatusForbidden || !strings.Contains(body, "denied") {
		t.Fatalf("host off the allowlist: %d %q, want 403 denied", code, body)
	}
	select {
	case h := <-hits:
		t.Fatalf("a refused request reached the upstream as %q", h)
	default:
	}
}

// TestEgress_RejectsANetworkInTheAllowlist: egress.allow names hosts, so a CIDR fails before the
// proxy starts.
func TestEgress_RejectsANetworkInTheAllowlist(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("FACTORY_EGRESS_ALLOW", "10.0.0.0/8")
	if _, _, err := runCLI(t, "egress", "--listen", "127.0.0.1:0"); err == nil || !strings.Contains(err.Error(), "egress.allow") {
		t.Fatalf("err = %v, want an egress.allow error", err)
	}
}
