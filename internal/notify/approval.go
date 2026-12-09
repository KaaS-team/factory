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
	"slices"
	"strings"

	"github.com/KaaS-team/factory/internal/attention"
)

// Approval asks a person to answer one attention item about one PR at one head SHA. A chat answer
// applies to that SHA only: a push after the request makes it stale.
type Approval struct {
	Item string `json:"item"` // the attention item id the web inbox shows
	Repo string `json:"repo"`
	PR   int    `json:"pr"`
	SHA  string `json:"sha"`
	// Actions are the buttons the message offers, from the item's allowed actions. Empty means
	// Approve and Reject, the merge approval buttons. The token signs them, so a click on an action the
	// message did not offer fails Resolve.
	Actions []attention.Action `json:"actions,omitempty"`
}

// Offered returns the actions a's buttons carry.
func (a Approval) Offered() []attention.Action {
	if len(a.Actions) == 0 {
		return []attention.Action{attention.Approve, attention.Reject}
	}
	return a.Actions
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
	if json.Unmarshal(raw, &a) != nil || a.Item == "" || a.Repo == "" || a.PR <= 0 || a.SHA == "" {
		return Approval{}, ErrBadToken
	}
	return a, nil
}

// Items is the write the web inbox makes to close an attention item; *attention.Store has it.
type Items interface {
	Resolve(id string, a attention.Action, by string) error
}

// Heads reads a PR's current head SHA from the forge.
type Heads interface {
	Head(ctx context.Context, repo string, pr int) (string, error)
}

// Errors Resolve returns without closing the item.
var (
	ErrNotAllowed = errors.New("approver is not allowed")
	ErrStale      = errors.New("the PR head moved since the approval was requested")
	ErrNotOffered = errors.New("the message did not offer that action")
)

// Resolver closes an approval from chat. It writes the same attention item the web inbox closes, so
// the merge queue guard (attention.Approved) lands the PR whichever place the answer came from.
type Resolver struct {
	Items Items
	Heads Heads
	// Allowed says whether an approver id (such as "slack:U123") may answer. Nil allows no one.
	Allowed func(approver string) bool
}

// Resolve applies d from approver to a. d must be one of a.Offered(), else ErrNotOffered. Reject,
// Retry and Dismiss close the item with that action. Approve first checks that the PR head still is
// a.SHA and returns ErrStale when it moved, leaving the item open.
func (r Resolver) Resolve(ctx context.Context, a Approval, d attention.Action, approver string) error {
	if r.Allowed == nil || !r.Allowed(approver) {
		return ErrNotAllowed
	}
	if !slices.Contains(a.Offered(), d) {
		return ErrNotOffered
	}
	switch d {
	case attention.Reject, attention.Retry, attention.Dismiss:
	case attention.Approve:
		head, err := r.Heads.Head(ctx, a.Repo, a.PR)
		if err != nil {
			return err
		}
		if head != a.SHA {
			return ErrStale
		}
	default:
		return fmt.Errorf("unknown decision %q", d)
	}
	return r.Items.Resolve(a.Item, d, approver)
}
