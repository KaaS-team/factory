package notify

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/KaaS-team/factory/internal/attention"
)

type head string

func (h head) Head(context.Context, string, int) (string, error) { return string(h), nil }

func TestTokenRoundTripAndTamper(t *testing.T) {
	a := Approval{Item: "a1", Repo: "o/r", PR: 3, SHA: "deadbeef"}
	tok := a.Token([]byte("k"))
	if got, err := ParseToken([]byte("k"), tok); err != nil || !reflect.DeepEqual(got, a) {
		t.Fatalf("got %+v %v", got, err)
	}
	r := Approval{Item: "a2", Repo: "o/r", PR: 3, SHA: "deadbeef", Actions: []attention.Action{attention.Retry, attention.Dismiss}}
	if got, err := ParseToken([]byte("k"), r.Token([]byte("k"))); err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("retry token: got %+v %v", got, err)
	}
	other := Approval{Item: "a1", Repo: "o/r", PR: 3, SHA: "cafe"}.Token([]byte("k"))
	forged := strings.SplitN(other, ".", 2)[0] + "." + strings.SplitN(tok, ".", 2)[1]
	noItem := Approval{Repo: "o/r", PR: 3, SHA: "x"}.Token([]byte("k"))
	for _, bad := range []string{forged, tok + "0", "x", "", a.Token([]byte("other")), noItem} {
		if _, err := ParseToken([]byte("k"), bad); !errors.Is(err, ErrBadToken) {
			t.Fatalf("%q parsed: %v", bad, err)
		}
	}
	if _, err := ParseToken(nil, tok); !errors.Is(err, ErrBadToken) {
		t.Fatal("empty key accepted a token")
	}
}

// TestResolveClosesTheInboxItem resolves through the real attention store, the one the web inbox
// writes, so an approval from chat and from the web are the same record.
func TestResolveClosesTheInboxItem(t *testing.T) {
	ctx := context.Background()
	open := func() (*attention.Store, Approval) {
		s, _ := attention.Open("")
		it, _ := s.Raise(attention.MergeApproval, "T1", "needs a person")
		return s, Approval{Item: it.ID, Repo: "o/r", PR: 3, SHA: "new"}
	}
	allow := func(who string) bool { return who == "slack:U1" }

	s, a := open()
	if err := (Resolver{Items: s, Heads: head("new")}).Resolve(ctx, a, attention.Approve, "slack:U1"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("nil Allowed: %v", err)
	}
	if err := (Resolver{Items: s, Heads: head("new"), Allowed: allow}).Resolve(ctx, a, attention.Approve, "slack:U2"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("stranger: %v", err)
	}
	if err := (Resolver{Items: s, Heads: head("newer"), Allowed: allow}).Resolve(ctx, a, attention.Approve, "slack:U1"); !errors.Is(err, ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if s.Approved(attention.MergeApproval, "T1") {
		t.Fatal("a refused answer approved the item")
	}
	if err := (Resolver{Items: s, Heads: head("new"), Allowed: allow}).Resolve(ctx, a, attention.Approve, "slack:U1"); err != nil || !s.Approved(attention.MergeApproval, "T1") {
		t.Fatalf("approve: %v", err)
	}

	s, a = open()
	if err := (Resolver{Items: s, Heads: head("moved"), Allowed: allow}).Resolve(ctx, a, attention.Reject, "slack:U1"); err != nil || s.Approved(attention.MergeApproval, "T1") {
		t.Fatalf("reject: %v", err)
	}
	if o, _ := s.Open(ctx); len(o) != 0 {
		t.Fatalf("reject left %+v open", o)
	}
}

// TestResolverRetryAndDismiss closes an external failure item from chat with the same allowlist
// check an approval gets, and refuses an action the message did not offer.
func TestResolverRetryAndDismiss(t *testing.T) {
	ctx := context.Background()
	for _, d := range []attention.Action{attention.Retry, attention.Dismiss} {
		s, _ := attention.Open("")
		it, _ := s.Raise(attention.ExternalFailure, "T1", "CI provider is down")
		a := Approval{Item: it.ID, Repo: "o/r", PR: 4, SHA: "old", Actions: it.Actions}
		allow := func(who string) bool { return who == "slack:U1" }
		if err := (Resolver{Items: s, Heads: head("new"), Allowed: allow}).Resolve(ctx, a, d, "slack:U2"); !errors.Is(err, ErrNotAllowed) {
			t.Fatalf("%s by a stranger: %v", d, err)
		}
		if err := (Resolver{Items: s, Heads: head("new"), Allowed: allow}).Resolve(ctx, a, attention.Approve, "slack:U1"); !errors.Is(err, ErrNotOffered) {
			t.Fatalf("approve on a retry/dismiss message: %v", err)
		}
		if err := (Resolver{Items: s, Heads: head("new"), Allowed: allow}).Resolve(ctx, a, d, "slack:U1"); err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		if o, _ := s.Open(ctx); len(o) != 0 {
			t.Fatalf("%s left %+v open", d, o)
		}
	}
	// A merge approval message offers Approve and Reject only.
	s, _ := attention.Open("")
	it, _ := s.Raise(attention.MergeApproval, "T2", "risky")
	if err := (Resolver{Items: s, Heads: head("x"), Allowed: func(string) bool { return true }}).Resolve(ctx, Approval{Item: it.ID, Repo: "o/r", PR: 5, SHA: "x"}, attention.Dismiss, "slack:U1"); !errors.Is(err, ErrNotOffered) {
		t.Fatalf("dismiss on a merge approval: %v", err)
	}
}
