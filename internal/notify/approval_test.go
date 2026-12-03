package notify

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

// fakePRs is a forge with one open PR per key; Merge refuses a moved head as GitHub does.
type fakePRs struct {
	heads  map[string]string
	merged map[string]string
}

func key(repo string, pr int) string { return repo + "#" + strconv.Itoa(pr) }

func (f *fakePRs) Head(_ context.Context, repo string, pr int) (string, error) {
	h, ok := f.heads[key(repo, pr)]
	if !ok {
		return "", errors.New("no such PR")
	}
	return h, nil
}

func (f *fakePRs) Merge(_ context.Context, repo string, pr int, sha string) error {
	if f.heads[key(repo, pr)] != sha {
		return errors.New("head moved")
	}
	f.merged[key(repo, pr)] = sha
	return nil
}

func TestTokenRoundTripAndTamper(t *testing.T) {
	a := Approval{Repo: "o/r", PR: 3, SHA: "deadbeef"}
	tok := a.Token([]byte("k"))
	if got, err := ParseToken([]byte("k"), tok); err != nil || got != a {
		t.Fatalf("got %+v %v", got, err)
	}
	other := Approval{Repo: "o/r", PR: 3, SHA: "cafe"}.Token([]byte("k"))
	forged := strings.SplitN(other, ".", 2)[0] + "." + strings.SplitN(tok, ".", 2)[1]
	for _, bad := range []string{forged, tok + "0", "x", "", a.Token([]byte("other"))} {
		if _, err := ParseToken([]byte("k"), bad); !errors.Is(err, ErrBadToken) {
			t.Fatalf("%q parsed: %v", bad, err)
		}
	}
	if _, err := ParseToken(nil, tok); !errors.Is(err, ErrBadToken) {
		t.Fatal("empty key accepted a token")
	}
}

func TestResolveIsShaPinnedAndDefaultDeny(t *testing.T) {
	ctx := context.Background()
	prs := &fakePRs{heads: map[string]string{key("o/r", 3): "new"}, merged: map[string]string{}}
	r := Resolver{PRs: prs, Allowed: func(who string) bool { return who == "slack:U1" }}
	if err := (Resolver{PRs: prs}).Resolve(ctx, Approval{"o/r", 3, "new"}, Approve, "slack:U1"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("nil Allowed: %v", err)
	}
	if err := r.Resolve(ctx, Approval{"o/r", 3, "new"}, Approve, "slack:U2"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("stranger: %v", err)
	}
	if err := r.Resolve(ctx, Approval{"o/r", 3, "old"}, Approve, "slack:U1"); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if err := r.Resolve(ctx, Approval{"o/r", 3, "new"}, Reject, "slack:U1"); err != nil || len(prs.merged) != 0 {
		t.Fatalf("reject merged: %v %v", err, prs.merged)
	}
	if err := r.Resolve(ctx, Approval{"o/r", 3, "new"}, Approve, "slack:U1"); err != nil || prs.merged[key("o/r", 3)] != "new" {
		t.Fatalf("approve: %v %v", err, prs.merged)
	}
}
