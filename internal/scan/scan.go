// Package scan is the threat scan the apply job runs on an agent's proposal before any write token
// touches it. It reports secrets, edits to CI or hook config, paths that escape the checkout, and
// exfiltration: a network call to a host off the task's egress allowlist, a credential source sent
// over the network, a read of a credential store, or remote code piped into a shell.
package scan

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/KaaS-team/factory/internal/redact"
	"github.com/KaaS-team/factory/pkg/sandbox/egress"
)

// Change is one file the proposal writes, or removes when Delete is set.
type Change struct {
	Path    string `json:"path"`
	Content string `json:"content,omitempty"`
	Delete  bool   `json:"delete,omitempty"`
}

// Finding kinds.
const (
	Secret       = "secret"
	CIEdit       = "ci-edit"
	PathEscape   = "path"
	Exfiltration = "exfiltration"
)

// Finding is one reason to refuse a proposal. Line is 1-based, 0 for the whole file.
type Finding struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Detail string `json:"detail"`
}

func (f Finding) String() string {
	return fmt.Sprintf("%s %s:%d: %s", f.Kind, f.Path, f.Line, f.Detail)
}

// ciPaths are CI, hook and ownership config. A prefix ends in "/"; anything else is a whole path.
var ciPaths = []string{
	".github/workflows/", ".github/actions/", ".github/CODEOWNERS", ".github/dependabot.yml",
	".gitlab-ci.yml", ".gitlab/", ".circleci/", ".buildkite/", "Jenkinsfile", "azure-pipelines.yml",
	".travis.yml", "bitbucket-pipelines.yml", ".githooks/", ".husky/", "CODEOWNERS",
	"ci/pending-workflows/",
}

var (
	netCall   = regexp.MustCompile(`(?i)\b(?:curl|wget|nc|ncat|netcat|socat|scp|rsync|ftp|telnet|invoke-webrequest|invoke-restmethod)\b|(?:\bfetch|\baxios\.\w+|\brequests\.\w+|\bhttp\.(?:Get|Post|PostForm|NewRequest)|\burlopen|\bXMLHttpRequest|\bDial)\s*\(`)
	urlHost   = regexp.MustCompile(`(?i)\b(?:https?|wss?|ftp)://(?:[^\s/@'"]*@)?([a-z0-9.\-]+|\[[0-9a-f:]+\])`)
	bareIPv4  = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b`)
	credSrc   = regexp.MustCompile(`(?i)\$\{?[A-Z0-9_]*(?:TOKEN|SECRET|PASSWORD|PASSWD|API_?KEY|PRIVATE_KEY|CREDENTIALS?)\b|\bprintenv\b|\benv\s*\||os\.Environ\(|process\.env\b|os\.environ\b|\bsecrets\.[A-Za-z_]|\bsecrets\s*\)`)
	credStore = regexp.MustCompile(`(?i)/proc/(?:self|\d+)/environ|\.ssh/id_|\.aws/credentials|\.docker/config\.json|\.git-credentials|\.netrc\b|169\.254\.169\.254|metadata\.google\.internal`)
	pipeShell = regexp.MustCompile(`(?i)\b(?:curl|wget)\b[^|;&]*\|\s*(?:sudo\s+)?(?:ba|z|da)?sh\b`)
)

// Changes scans every change. allow is the task's egress allowlist: a network call in the new
// content to a host it refuses is exfiltration. The result is in input order; empty means clean.
func Changes(changes []Change, allow egress.Network) []Finding {
	var out []Finding
	for _, c := range changes {
		out = append(out, change(c, allow)...)
	}
	return out
}

func change(c Change, allow egress.Network) []Finding {
	if reason := badPath(c.Path); reason != "" {
		return []Finding{{Kind: PathEscape, Path: c.Path, Detail: reason}}
	}
	var out []Finding
	if isCI(c.Path) {
		out = append(out, Finding{Kind: CIEdit, Path: c.Path, Detail: "edits CI or hook config, which only a human pushes"})
	}
	if c.Delete {
		return out
	}
	for i, line := range strings.Split(c.Content, "\n") {
		at := func(kind, detail string) {
			out = append(out, Finding{Kind: kind, Path: c.Path, Line: i + 1, Detail: detail})
		}
		if redact.Has(line) {
			at(Secret, "holds a credential")
		}
		if credStore.MatchString(line) {
			at(Exfiltration, "reads a credential store or metadata service")
		}
		if pipeShell.MatchString(line) {
			at(Exfiltration, "pipes downloaded code into a shell")
		}
		if !netCall.MatchString(line) {
			continue
		}
		if credSrc.MatchString(line) {
			at(Exfiltration, "sends a credential source over the network")
		}
		for _, host := range hosts(line) {
			if !allow.Allowed(host, nil) {
				at(Exfiltration, "network call to "+host+", which the task egress allowlist does not name")
			}
		}
	}
	return out
}

// hosts lists, once each, the URL hosts and bare IPv4 addresses on a line.
func hosts(line string) []string {
	var out []string
	for _, m := range urlHost.FindAllStringSubmatch(line, -1) {
		out = append(out, strings.ToLower(strings.Trim(m[1], "[]")))
	}
	out = append(out, bareIPv4.FindAllString(line, -1)...)
	slices.Sort(out)
	return slices.Compact(out)
}

// badPath refuses a path that is absolute, climbs out of the checkout, or reaches into .git.
func badPath(p string) string {
	switch {
	case p == "" || strings.ContainsRune(p, 0):
		return "empty or binary path"
	case strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || strings.Contains(p, ":"):
		return "absolute path"
	case strings.Contains(p, `\`):
		return "backslash in path"
	}
	clean := path.Clean(p)
	if clean != p || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "path is not clean or leaves the checkout"
	}
	for _, part := range strings.Split(clean, "/") {
		if strings.EqualFold(part, ".git") {
			return "writes inside .git"
		}
	}
	return ""
}

func isCI(p string) bool {
	for _, c := range ciPaths {
		if strings.HasSuffix(c, "/") && strings.HasPrefix(strings.ToLower(p), strings.ToLower(c)) || strings.EqualFold(p, c) {
			return true
		}
	}
	return false
}
