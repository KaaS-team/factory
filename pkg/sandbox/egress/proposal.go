package egress

import (
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Kind is what a secret may do once the proxy injects it.
type Kind string

const (
	// KindFull is the default: the proxy injects the secret into any request to its hosts.
	KindFull Kind = ""
	// KindProposal is an agent session's token. It reads, opens a pull request and comments,
	// and nothing else: the proxy refuses a git push, a merge and every other write before
	// the value leaves it, whatever the token itself is scoped to upstream. Applying the
	// change is the apply job's work, with its own write token.
	KindProposal Kind = "proposal"
)

// seg is one path segment: no slash, no percent escape, so an encoded "/" cannot hide a
// second route inside a name.
const seg = `[A-Za-z0-9_.-]+`

// proposalWrites are the only non-read routes a proposal token may reach, after an optional
// GitHub Enterprise "/api/v3" prefix.
var proposalWrites = []*regexp.Regexp{
	regexp.MustCompile(`^/repos/` + seg + `/` + seg + `/pulls$`),                  // open a pull request
	regexp.MustCompile(`^/repos/` + seg + `/` + seg + `/issues/[0-9]+/comments$`), // comment on an issue or pull request
	regexp.MustCompile(`^/repos/` + seg + `/` + seg + `/pulls/[0-9]+/comments$`),  // review comment on a pull request
	regexp.MustCompile(`^/` + seg + `/` + seg + `/git-upload-pack$`),              // git fetch (the POST half)
}

// ProposalAllows reports whether a proposal token may ride on a request with this method
// and URL. Reads pass except the ref advertisement a git push starts with; writes pass only
// on proposalWrites. A path that is not already clean (".." or "//") is refused, so the
// server cannot resolve it to a route the check never saw.
func ProposalAllows(method string, u *url.URL) bool {
	p := u.EscapedPath()
	if p == "" || p != path.Clean(p) {
		return false
	}
	switch method {
	case http.MethodGet, http.MethodHead:
		q, err := url.ParseQuery(u.RawQuery)
		return err == nil && !strings.HasSuffix(p, "/git-receive-pack") && !strings.Contains(q.Get("service"), "receive-pack")
	case http.MethodPost:
		p = strings.TrimPrefix(p, "/api/v3")
		for _, re := range proposalWrites {
			if re.MatchString(p) {
				return true
			}
		}
	}
	return false
}

// ExpandRequest resolves every placeholder in req's headers for host, in place. A proposal
// secret resolves only when ProposalAllows the request; otherwise, and for any placeholder
// Expand would refuse, it returns ErrSecretNotPermitted and leaves req untouched.
func (s *Secrets) ExpandRequest(host string, req *http.Request) error {
	proposal := ProposalAllows(req.Method, req.URL)
	out := make(http.Header, len(req.Header))
	for k, vs := range req.Header {
		out[k] = make([]string, len(vs))
		for i, v := range vs {
			x, err := s.expand(host, proposal, v)
			if err != nil {
				return err
			}
			out[k][i] = x
		}
	}
	req.Header = out
	return nil
}
