package web

import (
	"net/http"
	"net/url"
	"strings"

	ui "github.com/KaaS-team/ui"

	"github.com/KaaS-team/factory/ee/contract"
)

// safeNext keeps a post-sign-in redirect on this site: a path, never a scheme or another host.
// Browsers drop control characters and read a backslash as a slash, so either one anywhere
// refuses the value, as does anything url.Parse does not read as a bare path under one slash.
func safeNext(v string) string {
	if !onePath(v) || strings.ContainsFunc(v, func(c rune) bool { return c < 0x20 || c == 0x7f || c == '\\' }) {
		return "/"
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || !onePath(u.Path) {
		return "/"
	}
	return v
}

// onePath reports whether p starts with exactly one slash.
func onePath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//")
}

func (s *server) signinForm(w http.ResponseWriter, r *http.Request, next, msg string) ui.Form {
	return ui.Form{
		ID: "signin", Action: "/signin?next=" + url.QueryEscape(next), CSRF: csrfToken(w, r), Error: msg,
		Fields: []ui.Field{{Name: "token", Label: "API token", Type: "password", Required: true,
			Help: "Your admin issues the token. It is kept in a cookie for this browser only."}},
		Submit: ui.Button{Label: "Sign in", Type: "submit", Variant: "primary"},
	}
}

// signinData is the sign-in screen: the token form and, with SSO on, the link that starts it.
type signinData struct {
	Form ui.Form
	SSO  *ui.Button
}

func (s *server) signinView(w http.ResponseWriter, r *http.Request, next, msg string) signinData {
	d := signinData{Form: s.signinForm(w, r, next, msg)}
	if s.opts.SSO != nil {
		d.SSO = &ui.Button{Label: "Sign in with your company account", Href: s.opts.SSO.Login, Variant: "primary"}
	}
	return d
}

func (s *server) signinPage(w http.ResponseWriter, r *http.Request) {
	if s.opts.Identity == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	s.render(w, r, http.StatusOK, "signin", page{Title: "Sign in", Nav: "signin", Data: s.signinView(w, r, next, "")})
}

func (s *server) signin(w http.ResponseWriter, r *http.Request) {
	if s.opts.Identity == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	if !s.csrfOK(r) {
		s.render(w, r, http.StatusForbidden, "signin", page{Title: "Sign in", Nav: "signin", Data: s.signinView(w, r, next, "This form expired. Try again.")})
		return
	}
	tok := r.PostFormValue("token")
	p, err := s.opts.Identity.Authenticate(r.Context(), contract.Credential{Kind: contract.CredAPIToken, Value: tok})
	if tok == "" || err != nil || p.Disabled {
		s.render(w, r, http.StatusUnauthorized, "signin", page{Title: "Sign in", Nav: "signin", Data: s.signinView(w, r, next, "That token did not work. Check it and try again.")})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: tokenCookie, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *server) signout(w http.ResponseWriter, r *http.Request) {
	if !s.csrfOK(r) {
		s.fail(w, r, http.StatusForbidden, "This form expired", "Reload the page and try again.")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: tokenCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	if s.opts.SSO != nil {
		http.SetCookie(w, &http.Cookie{Name: s.opts.SSO.Cookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	http.Redirect(w, r, "/signin", http.StatusSeeOther)
}
