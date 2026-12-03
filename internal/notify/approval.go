package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Approval asks a person to merge one PR at one head SHA. An answer applies to that SHA only: a push
// after the request makes the approval stale.
type Approval struct {
	Repo string `json:"repo"`
	PR   int    `json:"pr"`
	SHA  string `json:"sha"`
}

// Token is the approval signed with key: base64url(JSON) "." hex(HMAC-SHA256). A chat button carries
// it, so a forged or edited button value fails ParseToken.
func (a Approval) Token(key []byte) string {
	raw, _ := json.Marshal(a)
	p := base64.RawURLEncoding.EncodeToString(raw)
	return p + "." + sign(key, p)
}

func sign(key []byte, s string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(s))
	return hex.EncodeToString(mac.Sum(nil))
}

// ErrBadToken is a token that is malformed or not signed with the key.
var ErrBadToken = errors.New("approval token is not valid")

// ParseToken checks tok's signature and returns its approval.
func ParseToken(key []byte, tok string) (Approval, error) {
	p, mac, ok := strings.Cut(tok, ".")
	if !ok || len(key) == 0 || !hmac.Equal([]byte(mac), []byte(sign(key, p))) {
		return Approval{}, ErrBadToken
	}
	raw, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return Approval{}, ErrBadToken
	}
	var a Approval
	if json.Unmarshal(raw, &a) != nil || a.Repo == "" || a.PR <= 0 || a.SHA == "" {
		return Approval{}, ErrBadToken
	}
	return a, nil
}

// PRs is the forge port the resolver needs. Merge must merge only when the head is still sha
// (GitHub's merge endpoint takes sha for exactly this) and treat an already-merged PR at sha as done.
type PRs interface {
	Head(ctx context.Context, repo string, pr int) (string, error)
	Merge(ctx context.Context, repo string, pr int, sha string) error
}

// Decision is a person's answer.
type Decision string

// Decisions.
const (
	Approve Decision = "approve"
	Reject  Decision = "reject"
)

// Errors Resolve returns without merging.
var (
	ErrNotAllowed = errors.New("approver is not allowed")
	ErrStale      = errors.New("the PR head moved since the approval was requested")
)

// Resolver settles approvals. Every channel (a chat button, a web inbox, a CLI) calls Resolve, so
// they resolve the same SHA-pinned approval the same way.
type Resolver struct {
	PRs PRs
	// Allowed says whether an approver id (such as "slack:U123") may answer. Nil allows no one.
	Allowed func(approver string) bool
}

// Resolve applies d from approver to a. Reject merges nothing. Approve merges a.PR at a.SHA when the
// PR head still is a.SHA, and returns ErrStale otherwise.
func (r Resolver) Resolve(ctx context.Context, a Approval, d Decision, approver string) error {
	if r.Allowed == nil || !r.Allowed(approver) {
		return ErrNotAllowed
	}
	switch d {
	case Reject:
		return nil
	case Approve:
	default:
		return fmt.Errorf("unknown decision %q", d)
	}
	head, err := r.PRs.Head(ctx, a.Repo, a.PR)
	if err != nil {
		return err
	}
	if head != a.SHA {
		return ErrStale
	}
	return r.PRs.Merge(ctx, a.Repo, a.PR, a.SHA)
}
