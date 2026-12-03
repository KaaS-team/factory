//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package sso_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/KaaS-team/factory/ee/sso"
)

var sessionKey = []byte(strings.Repeat("k", 32))

func sessions(t *testing.T, now func() time.Time) *sso.Sessions {
	t.Helper()
	s, err := sso.NewSessions("factory_token", sessionKey, time.Hour, now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func sessionCookie(t *testing.T, res *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range res.Cookies() {
		if c.Name == "factory_token" && c.MaxAge > 0 {
			if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("session cookie flags %+v", c)
			}
			return c
		}
	}
	return nil
}

// TestOIDCSignInSetsSessionCookie: with Sessions and no OnSession, the callback writes a signed
// cookie that verifies to the IdP's session and sends the browser to Landing.
func TestOIDCSignInSetsSessionCookie(t *testing.T) {
	p := newIDP(t)
	p.claims = func(n string) map[string]any { return good(p, nil)(n) }
	ss := sessions(t, nil)
	o, err := sso.NewOIDC(context.Background(), sso.OIDCConfig{Issuer: p.srv.URL, ClientID: clientID, ClientSecret: "s3cret",
		RedirectURL: redirect, Sessions: ss, Landing: "/admin/"})
	if err != nil {
		t.Fatal(err)
	}
	c, state := login(t, o, p)
	w := callback(o, c, state, "good-code")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/admin/" {
		t.Fatalf("status %d location %q: %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	ck := sessionCookie(t, w.Result())
	if ck == nil {
		t.Fatal("the callback set no session cookie")
	}
	s, err := ss.Verify(ck.Value)
	if err != nil || s.Email != "bo@acme.example" || s.Subject != "u1" || strings.Join(s.Groups, ",") != "eng,release" {
		t.Fatalf("session %+v, %v", s, err)
	}
}

// TestOIDCAdmitRefusesWithoutCookie: a sign-in Admit refuses gets a 403 and no session cookie.
func TestOIDCAdmitRefusesWithoutCookie(t *testing.T) {
	p := newIDP(t)
	p.claims = func(n string) map[string]any { return good(p, nil)(n) }
	o, err := sso.NewOIDC(context.Background(), sso.OIDCConfig{Issuer: p.srv.URL, ClientID: clientID, ClientSecret: "s3cret",
		RedirectURL: redirect, Sessions: sessions(t, nil), Admit: func(sso.Session) error { return errors.New("not provisioned") }})
	if err != nil {
		t.Fatal(err)
	}
	c, state := login(t, o, p)
	w := callback(o, c, state, "good-code")
	if w.Code != http.StatusForbidden || sessionCookie(t, w.Result()) != nil || strings.Contains(w.Body.String(), "provisioned") {
		t.Fatalf("status %d, body %q", w.Code, w.Body)
	}
}

// TestSAMLSignInSetsSessionCookie: the ACS leg writes the same cookie.
func TestSAMLSignInSetsSessionCookie(t *testing.T) {
	ss := sessions(t, nil)
	r := newRig(t, func(c *sso.SAMLConfig) { c.OnSession, c.Sessions = nil, ss })
	resp, cookie := r.login(t)
	w := r.acs(t, resp, cookie, relayOf(cookie))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	ck := sessionCookie(t, w.Result())
	if ck == nil {
		t.Fatal("ACS set no session cookie")
	}
	if s, err := ss.Verify(ck.Value); err != nil || s.Email != "ada@example.com" {
		t.Fatalf("session %+v, %v", s, err)
	}
}

// TestSessionRefusesTamperedAndExpired: a changed payload, another key and a passed expiry fail.
func TestSessionRefusesTamperedAndExpired(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ss := sessions(t, func() time.Time { return now })
	v := ss.Value(sso.Session{Email: "bo@acme.example", Groups: []string{"factory-admins"}})
	if _, err := ss.Verify(v); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(v, ".")
	forged := sessions(t, func() time.Time { return now })
	other, _ := sso.NewSessions("factory_token", []byte(strings.Repeat("x", 32)), time.Hour, func() time.Time { return now })
	for name, raw := range map[string]string{
		"payload": parts[0] + "." + b64([]byte(`{"email":"eve@acme.example","exp":9999999999}`)) + "." + parts[2],
		"key":     other.Value(sso.Session{Email: "bo@acme.example"}),
		"empty":   "",
		"version": "s0." + parts[1] + "." + parts[2],
	} {
		if _, err := forged.Verify(raw); err == nil {
			t.Errorf("%s: a bad session verified", name)
		}
	}
	now = now.Add(time.Hour)
	if _, err := ss.Verify(v); err == nil {
		t.Fatal("an expired session verified")
	}
	if _, err := sso.NewSessions("factory_token", []byte("short"), 0, nil); err == nil {
		t.Fatal("a short key was accepted")
	}
}
