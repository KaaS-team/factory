//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KaaS-team/factory/ee/sso"
	"github.com/KaaS-team/factory/internal/admin"
	"github.com/KaaS-team/factory/internal/serve"
)

const (
	siteOrg   = "acme"
	siteKey   = "0123456789abcdef0123456789abcdef"
	siteSCIM  = "scim-secret"
	siteOwner = "ana@acme.example"
)

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// fakeIdP is an OIDC provider with discovery, JWKS, an authorize leg that signs in whoever the
// test names, and a token endpoint that checks PKCE.
type fakeIdP struct {
	srv *httptest.Server
	key *rsa.PrivateKey

	mu     sync.Mutex
	who    string // the email the next authorize signs in
	groups []string
	codes  map[string][2]string // code -> nonce, PKCE challenge
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIdP{key: key, codes: map[string][2]string{}}
	mux := http.NewServeMux()
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": p.srv.URL, "authorization_endpoint": p.srv.URL + "/authorize",
			"token_endpoint": p.srv.URL + "/token", "jwks_uri": p.srv.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]any{{"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": b64u(key.N.Bytes()), "e": b64u(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code := "code-" + b64u([]byte(q.Get("state")))
		p.mu.Lock()
		p.codes[code] = [2]string{q.Get("nonce"), q.Get("code_challenge")}
		p.mu.Unlock()
		cb, _ := url.Parse(q.Get("redirect_uri"))
		cb.RawQuery = url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
		http.Redirect(w, r, cb.String(), http.StatusFound)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		g, ok := p.codes[r.PostForm.Get("code")]
		delete(p.codes, r.PostForm.Get("code"))
		who, groups := p.who, p.groups
		p.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || b64u(sum[:]) != g[1] {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": p.sign(t, who, g[0], groups)})
	})
	return p
}

func (p *fakeIdP) sign(t *testing.T, email, nonce string, groups []string) string {
	h, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "k1"})
	c, _ := json.Marshal(map[string]any{"iss": p.srv.URL, "aud": "factory", "sub": "idp-" + email, "email": email, "email_verified": true,
		"nonce": nonce, "groups": groups, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})
	in := b64u(h) + "." + b64u(c)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, p.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + b64u(sig)
}

// testSite is `factory serve`'s handler chain with the enterprise site mounted: the site's paths
// in front of a stand-in for the serve routes.
type testSite struct {
	idp  *fakeIdP
	site *eeSite
	srv  *httptest.Server
}

func newTestSite(t *testing.T) *testSite {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("FACTORY_AUDIT_CHAIN", filepath.Join(tmp, "chain.jsonl"))
	s := &testSite{idp: newFakeIdP(t)}
	var h http.Handler = http.NotFoundHandler()
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(s.srv.Close)
	env := map[string]string{
		envSessionKey: siteKey, envOrg: siteOrg, envPublicURL: s.srv.URL,
		serve.EnvOIDCIssuer: s.idp.srv.URL, envOIDCSecret: "client-secret",
		envSSOGroups: "factory-owners=owner, engineering=member", envAdminUsers: filepath.Join(tmp, "users.json"),
		"FACTORY_SCIM_TOKEN": siteSCIM,
	}
	site, err := newEESite(t.Context(), func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	s.site = site
	h = site.handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "serve routes") }))
	return s
}

// provision creates a SCIM user through the mounted SCIM endpoint.
func (s *testSite) provision(t *testing.T, email string) {
	t.Helper()
	body := `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"` + email + `"}`
	req, _ := http.NewRequestWithContext(t.Context(), "POST", s.srv.URL+"/scim/v2/Users", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+siteSCIM)
	req.Header.Set("Content-Type", "application/scim+json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("provision %s: %d", email, res.StatusCode)
	}
}

// signIn runs the browser through /auth/oidc/login, the IdP and the callback, and returns the
// client with its cookie jar and the callback's final response.
func (s *testSite) signIn(t *testing.T, email string, groups ...string) (*http.Client, *http.Response) {
	t.Helper()
	s.idp.mu.Lock()
	s.idp.who, s.idp.groups = email, groups
	s.idp.mu.Unlock()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	req, _ := http.NewRequestWithContext(t.Context(), "GET", s.srv.URL+oidcLogin, nil)
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return c, res
}

func sessionOf(c *http.Client, base string) string {
	u, _ := url.Parse(base)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == admin.CookieName {
			return ck.Value
		}
	}
	return ""
}

// TestOIDCSignInReachesTheConsole: a SCIM-provisioned owner signs in at the fake IdP, the callback
// sets the session cookie and lands on the console, and the console serves them with it. A person
// SCIM never provisioned gets no cookie.
func TestOIDCSignInReachesTheConsole(t *testing.T) {
	s := newTestSite(t)
	s.provision(t, siteOwner)
	c, res := s.signIn(t, siteOwner, "factory-owners")
	if res.StatusCode != http.StatusOK || res.Request.URL.Path != "/admin/users" {
		t.Fatalf("sign-in ended at %s with %d", res.Request.URL, res.StatusCode)
	}
	if sessionOf(c, s.srv.URL) == "" {
		t.Fatal("the sign-in set no session cookie")
	}
	req, _ := http.NewRequestWithContext(t.Context(), "GET", s.srv.URL+"/admin/workers", nil)
	got, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = got.Body.Close()
	if got.StatusCode != http.StatusOK {
		t.Fatalf("console with the session: %d", got.StatusCode)
	}

	c2, res2 := s.signIn(t, "mallory@acme.example", "factory-owners")
	if res2.StatusCode != http.StatusForbidden || sessionOf(c2, s.srv.URL) != "" {
		t.Fatalf("an unprovisioned sign-in: %d, cookie %q", res2.StatusCode, sessionOf(c2, s.srv.URL))
	}
}

// TestEveryAdminRouteNeedsASession walks the console's route table through the mounted site: with
// no session, a forged one or one signed with another key every guarded route is 401; a member's
// session is 403; the owner's session gets through. Open routes answer without one.
func TestEveryAdminRouteNeedsASession(t *testing.T) {
	s := newTestSite(t)
	s.provision(t, siteOwner)
	s.provision(t, "mia@acme.example")
	owner, _ := s.signIn(t, siteOwner, "factory-owners")
	member, _ := s.signIn(t, "mia@acme.example", "engineering")
	ownerTok, memberTok := sessionOf(owner, s.srv.URL), sessionOf(member, s.srv.URL)
	if ownerTok == "" || memberTok == "" {
		t.Fatal("sign-in set no session")
	}
	other, _ := sso.NewSessions(admin.CookieName, []byte(strings.Repeat("x", 32)), time.Hour, nil)
	forged := other.Value(sso.Session{Email: siteOwner, Groups: []string{"factory-owners"}})
	do := func(method, path, cookie string) int {
		t.Helper()
		var body io.Reader
		if method == http.MethodPost {
			body = strings.NewReader("")
		}
		req, _ := http.NewRequestWithContext(t.Context(), method, s.srv.URL+path, body)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: admin.CookieName, Value: cookie})
		}
		cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := cl.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	guarded := 0
	for _, rt := range s.site.console.Routes() {
		path := strings.TrimSuffix(rt.Pattern, "{$}")
		if rt.Open != "" {
			if got := do(rt.Method, path, ""); got != http.StatusOK {
				t.Errorf("%s %s: open route answered %d", rt.Method, path, got)
			}
			continue
		}
		guarded++
		for name, ck := range map[string]string{"none": "", "garbage": "s1.e30.x", "other key": forged} {
			if got := do(rt.Method, path, ck); got != http.StatusUnauthorized {
				t.Errorf("%s %s with %s session: %d, want 401", rt.Method, path, name, got)
			}
		}
		if got := do(rt.Method, path, memberTok); got != http.StatusForbidden {
			t.Errorf("%s %s as a member: %d, want 403", rt.Method, path, got)
		}
		if got := do(rt.Method, path, ownerTok); got == http.StatusUnauthorized || got == http.StatusForbidden {
			t.Errorf("%s %s as the owner: %d", rt.Method, path, got)
		}
	}
	if guarded < 13 {
		t.Fatalf("walked %d guarded routes, the table has shrunk", guarded)
	}
	if got := do("GET", "/", ""); got != http.StatusOK {
		t.Errorf("the serve routes behind the site: %d", got)
	}
}

// TestEEServeGuardsTheServeRoutes: turning the site on with no password or OIDC guard in front of
// the serve routes puts the site's identity there, so they never stay open.
func TestEEServeGuardsTheServeRoutes(t *testing.T) {
	p := newFakeIdP(t)
	tmp := t.TempDir()
	t.Setenv("FACTORY_AUDIT_CHAIN", filepath.Join(tmp, "chain.jsonl"))
	t.Setenv(envSessionKey, siteKey)
	t.Setenv(envOrg, siteOrg)
	t.Setenv(envPublicURL, "https://factory.example")
	t.Setenv(serve.EnvOIDCIssuer, p.srv.URL)
	t.Setenv(envAdminUsers, filepath.Join(tmp, "users.json"))
	var o serve.Options
	if err := eeServe(t.Context(), &o); err != nil {
		t.Fatal(err)
	}
	if o.Access == nil || o.Wrap == nil {
		t.Fatalf("access %v, wrap set %v", o.Access, o.Wrap != nil)
	}
	t.Setenv(envSessionKey, "")
	var off serve.Options
	if err := eeServe(t.Context(), &off); err != nil || off.Access != nil || off.Wrap != nil {
		t.Fatalf("site off still changed the options: %v", err)
	}
}
