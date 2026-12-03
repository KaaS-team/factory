//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package sso

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// sessionVersion prefixes every session value, so a later format can be told apart.
const sessionVersion = "s1"

// Sessions keeps a finished sign-in in an HMAC-signed, HttpOnly cookie. The cookie states who the
// IdP said signed in and when that stops counting; it carries no roles. A caller turns it into a
// Principal on every request, so a deprovisioned user is refused on the next one.
type Sessions struct {
	name string
	key  []byte
	ttl  time.Duration
	now  func() time.Time
}

type sessionWire struct {
	Sub    string   `json:"sub,omitempty"`
	Email  string   `json:"email"`
	Groups []string `json:"groups,omitempty"`
	Exp    int64    `json:"exp"`
}

// NewSessions returns the cookie signer. key must be at least 32 bytes; a zero ttl means 8 hours;
// a nil now means the wall clock.
func NewSessions(name string, key []byte, ttl time.Duration, now func() time.Time) (*Sessions, error) {
	if name == "" {
		return nil, errors.New("sso: a session cookie name is required")
	}
	if len(key) < 32 {
		return nil, errors.New("sso: the session key must be at least 32 bytes")
	}
	if ttl <= 0 {
		ttl = 8 * time.Hour
	}
	if now == nil {
		now = time.Now
	}
	return &Sessions{name: name, key: append([]byte(nil), key...), ttl: ttl, now: now}, nil
}

// Name is the cookie name.
func (s *Sessions) Name() string { return s.name }

func (s *Sessions) mac(payload string) string {
	m := hmac.New(sha256.New, s.key)
	_, _ = m.Write([]byte(sessionVersion + "." + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// Value returns the signed cookie value for sess, valid for the ttl from now.
func (s *Sessions) Value(sess Session) string {
	b, _ := json.Marshal(sessionWire{Sub: sess.Subject, Email: sess.Email, Groups: sess.Groups, Exp: s.now().Add(s.ttl).Unix()})
	p := base64.RawURLEncoding.EncodeToString(b)
	return sessionVersion + "." + p + "." + s.mac(p)
}

// Verify checks the signature and expiry of a cookie value and returns the session it states.
func (s *Sessions) Verify(raw string) (Session, error) {
	bad := errors.New("the session is not valid")
	v, rest, ok := strings.Cut(raw, ".")
	if !ok || v != sessionVersion {
		return Session{}, bad
	}
	p, sig, ok := strings.Cut(rest, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.mac(p))) {
		return Session{}, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(p)
	var w sessionWire
	if err != nil || json.Unmarshal(b, &w) != nil || w.Email == "" {
		return Session{}, bad
	}
	if !s.now().Before(time.Unix(w.Exp, 0)) {
		return Session{}, errors.New("the session has expired")
	}
	return Session{Subject: w.Sub, Email: w.Email, Groups: w.Groups}, nil
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// Set writes the session cookie. SameSite=Lax lets the top-level redirect after sign-in carry it.
func (s *Sessions) Set(w http.ResponseWriter, r *http.Request, sess Session) {
	http.SetCookie(w, &http.Cookie{Name: s.name, Value: s.Value(sess), Path: "/", MaxAge: int(s.ttl / time.Second),
		HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
}

// Clear removes the session cookie.
func (s *Sessions) Clear(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: s.name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
}

// finish ends a verified sign-in, for OIDC and SAML alike. Admit may refuse the person, and then
// no cookie is set. With Sessions set the cookie is written, then OnSession runs if set, else the
// browser goes to landing.
func finish(w http.ResponseWriter, r *http.Request, sess Session, sessions *Sessions, admit func(Session) error,
	onSession func(http.ResponseWriter, *http.Request, Session), landing string) {
	if admit != nil {
		if err := admit(sess); err != nil {
			http.Error(w, "you do not have access to this factory; ask an admin to add you", http.StatusForbidden)
			return
		}
	}
	if sessions != nil {
		sessions.Set(w, r, sess)
	}
	if onSession != nil {
		onSession(w, r, sess)
		return
	}
	if landing == "" {
		landing = "/"
	}
	http.Redirect(w, r, landing, http.StatusSeeOther)
}
