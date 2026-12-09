package egress

import (
	"net/url"
	"strings"
	"testing"
)

func TestProposalAllows(t *testing.T) {
	cases := []struct {
		method, target string
		ok             bool
	}{
		{"GET", "/repos/o/r/pulls/1", true},
		{"HEAD", "/repos/o/r", true},
		{"GET", "/o/r.git/info/refs?service=git-upload-pack", true},
		{"POST", "/o/r.git/git-upload-pack", true},
		{"POST", "/repos/o/r/pulls", true},
		{"POST", "/api/v3/repos/o/r/pulls", true},
		{"POST", "/repos/o/r/issues/7/comments", true},
		{"POST", "/repos/o/r/pulls/7/comments", true},
		// push
		{"GET", "/o/r.git/info/refs?service=git-receive-pack", false},
		{"GET", "/o/r.git/git-receive-pack", false},
		{"POST", "/o/r.git/git-receive-pack", false},
		{"PUT", "/repos/o/r/contents/a.go", false},
		{"POST", "/repos/o/r/git/refs", false},
		{"PATCH", "/repos/o/r/git/refs/heads/main", false},
		{"POST", "/repos/o/r/git/commits", false},
		// merge
		{"PUT", "/repos/o/r/pulls/7/merge", false},
		{"POST", "/repos/o/r/merges", false},
		{"POST", "/graphql", false},
		{"PUT", "/repos/o/r/pulls/7/update-branch", false},
		// a path that resolves somewhere else on the server
		{"POST", "/repos/o/r/pulls/7/merge/../../pulls", false},
		{"POST", "/repos/o/r%2Fpulls%2F7%2Fmerge/x/pulls", false},
		{"POST", "/repos//o/r/pulls", false},
		{"DELETE", "/repos/o/r", false},
	}
	for _, c := range cases {
		u, err := url.Parse(c.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := ProposalAllows(c.method, u); got != c.ok {
			t.Errorf("%s %s = %v, want %v", c.method, c.target, got, c.ok)
		}
	}
}

func TestNewSecretsRefusesAnUnknownKind(t *testing.T) {
	if _, err := NewSecrets(0, Secret{Name: "A", Value: "v", Hosts: []string{"a.com"}, Kind: "admin"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestExpandWithoutARequestRefusesAProposalToken(t *testing.T) {
	s, err := NewSecrets(0, Secret{Name: "A", Value: "v", Hosts: []string{"a.com"}, Kind: KindProposal})
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Expand("a.com", "${kaas.secret.A}"); err == nil || out != "" {
		t.Fatalf("Expand = %q, %v; want a refusal", out, err)
	}
}

// The proof for #770: through the proxy, a proposal token can open a pull request but its
// value never reaches the server on a push or a merge.
func TestProxyProposalTokenCannotPushOrMerge(t *testing.T) {
	refused := []struct{ method, url string }{
		{"GET", "https://github.com/o/r.git/info/refs?service=git-receive-pack"},
		{"POST", "https://github.com/o/r.git/git-receive-pack"},
		{"PUT", "https://api.github.com/repos/o/r/contents/main.go"},
		{"PATCH", "https://api.github.com/repos/o/r/git/refs/heads/main"},
		{"PUT", "https://api.github.com/repos/o/r/pulls/7/merge"},
		{"POST", "https://api.github.com/repos/o/r/merges"},
		{"POST", "https://api.github.com/graphql"},
	}
	for _, c := range refused {
		t.Run(c.method+" "+c.url, func(t *testing.T) {
			r := newRig(t, Network{}, "140.82.112.5")
			code, body, err := r.do(t, c.method, c.url, "Bearer ${kaas.secret.AGENT_TOKEN}")
			if err != nil || code != 403 {
				t.Fatalf("code %d err %v, want 403", code, err)
			}
			if strings.Contains(body, agentValue) {
				t.Fatalf("value in refusal: %q", body)
			}
			select {
			case h := <-r.seen:
				t.Fatalf("upstream reached with %q", h.Get("Authorization"))
			default:
			}
		})
	}
	r := newRig(t, Network{}, "140.82.112.5")
	if code, _, err := r.do(t, "POST", "https://api.github.com/repos/o/r/pulls", "Bearer ${kaas.secret.AGENT_TOKEN}"); err != nil || code != 200 {
		t.Fatalf("open pull request: code %d err %v", code, err)
	}
	if got := r.lastHeader(t).Get("Authorization"); got != "Bearer "+agentValue {
		t.Fatalf("upstream got %q", got)
	}
}
