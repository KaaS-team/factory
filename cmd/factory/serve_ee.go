//go:build ee

// SPDX-License-Identifier: LicenseRef-KaaS-EE

package main

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	ui "github.com/KaaS-team/ui"
	"github.com/crewjam/saml"
	"github.com/spf13/cobra"

	eeaudit "github.com/KaaS-team/factory/ee/audit"
	"github.com/KaaS-team/factory/ee/authz"
	"github.com/KaaS-team/factory/ee/contract"
	"github.com/KaaS-team/factory/ee/identity"
	"github.com/KaaS-team/factory/ee/policy"
	"github.com/KaaS-team/factory/ee/scim"
	"github.com/KaaS-team/factory/ee/sso"
	"github.com/KaaS-team/factory/internal/admin"
	"github.com/KaaS-team/factory/internal/dashboard"
	"github.com/KaaS-team/factory/internal/dispatch/broker"
	"github.com/KaaS-team/factory/internal/serve"
	"github.com/KaaS-team/factory/internal/web"
	"github.com/KaaS-team/factory/internal/worker"
)

// The enterprise site's environment. KAAS_ because FACTORY_ is the config layer's; the OIDC issuer
// and audience are serve's own FACTORY_OIDC_ISSUER and FACTORY_OIDC_AUDIENCE.
const (
	envSessionKey   = "KAAS_SSO_SESSION_KEY"    // at least 32 bytes; setting it turns the site on
	envOrg          = "KAAS_ORG"                // the org this factory serves
	envPublicURL    = "KAAS_PUBLIC_URL"         // https://factory.example: the base of every IdP redirect
	envOIDCClient   = "KAAS_OIDC_CLIENT_ID"     // defaults to the audience
	envOIDCSecret   = "KAAS_OIDC_CLIENT_SECRET" // turns OIDC sign-in on
	envSAMLMetadata = "KAAS_SAML_METADATA"      // the IdP metadata XML file; turns SAML sign-in on
	envSSOGroups    = "KAAS_SSO_GROUPS"         // group=role pairs, comma separated
	envAdminUsers   = "KAAS_ADMIN_USERS"        // the console's local users file
	envWorkerPools  = "KAAS_WORKER_POOLS"       // `pool sha256hex` lines; hosts the worker plane
)

// Paths the site serves beside the app.
const (
	oidcLogin = "/auth/oidc/login"
	samlLogin = "/auth/saml/login"
)

// eeSite is the enterprise half of `factory serve` and `factory dashboard`: SSO sign-in that sets
// the session cookie, the identity that reads it, SCIM, the admin console and the worker plane.
type eeSite struct {
	org      string
	identity contract.Identity
	sessions *sso.Sessions
	login    string // the sign-in path the web app links; empty when no IdP is configured
	mounts   map[string]http.Handler
	console  *admin.Console
}

// sessionIdentity is the Directory, plus the signed SSO session cookie: a value that verifies as
// a session is resolved through Directory.Session on every request, so a deprovision takes
// effect at once; anything else goes to the Directory as the credential it was presented as.
type sessionIdentity struct {
	*identity.Directory
	sessions *sso.Sessions
}

func (s sessionIdentity) Authenticate(ctx context.Context, c contract.Credential) (contract.Principal, error) {
	if sess, err := s.sessions.Verify(c.Value); err == nil {
		return s.Session(sess)
	}
	return s.Directory.Authenticate(ctx, c)
}

// parseGroups reads "group=role,group=role" into an org-wide group map.
func parseGroups(v string) (authz.GroupMap, error) {
	var m authz.GroupMap
	for _, pair := range strings.Split(v, ",") {
		if pair = strings.TrimSpace(pair); pair == "" {
			continue
		}
		g, r, ok := strings.Cut(pair, "=")
		if !ok {
			return nil, fmt.Errorf("%s: %q is not group=role", envSSOGroups, pair)
		}
		m = append(m, authz.GroupRole{Group: strings.TrimSpace(g), Role: contract.Role(strings.TrimSpace(r))})
	}
	return m, m.Validate()
}

// newEESite builds the site from getenv, or returns nil when KAAS_SSO_SESSION_KEY is unset.
func newEESite(ctx context.Context, getenv func(string) string) (*eeSite, error) {
	key := getenv(envSessionKey)
	if key == "" {
		return nil, nil
	}
	org, base := getenv(envOrg), strings.TrimSuffix(getenv(envPublicURL), "/")
	if org == "" || base == "" {
		return nil, fmt.Errorf("%s needs %s and %s", envSessionKey, envOrg, envPublicURL)
	}
	groups, err := parseGroups(getenv(envSSOGroups))
	if err != nil {
		return nil, err
	}
	sessions, err := sso.NewSessions(admin.CookieName, []byte(key), 8*time.Hour, nil)
	if err != nil {
		return nil, err
	}
	cfg := identity.DirectoryConfig{Org: org, Groups: groups}
	iss, aud := getenv(serve.EnvOIDCIssuer), getenv(serve.EnvOIDCAudience)
	if aud == "" {
		aud = "factory"
	}
	if iss != "" {
		v, err := sso.NewIDTokenVerifier(ctx, iss, aud, "")
		if err != nil {
			return nil, fmt.Errorf("oidc: %w", err)
		}
		cfg.Tokens = v
	}
	store := scim.NewMemoryStore()
	dir, err := identity.NewDirectory(store, cfg)
	if err != nil {
		return nil, err
	}
	site := &eeSite{org: org, identity: sessionIdentity{dir, sessions}, sessions: sessions, mounts: map[string]http.Handler{}}
	admit := func(s sso.Session) error { _, err := dir.Session(s); return err }

	auth := http.NewServeMux()
	if secret := getenv(envOIDCSecret); secret != "" {
		if iss == "" {
			return nil, fmt.Errorf("%s needs %s", envOIDCSecret, serve.EnvOIDCIssuer)
		}
		client := getenv(envOIDCClient)
		if client == "" {
			client = aud
		}
		o, err := sso.NewOIDC(ctx, sso.OIDCConfig{Issuer: iss, ClientID: client, ClientSecret: secret, RedirectURL: base + "/auth/oidc/callback",
			Sessions: sessions, Admit: admit, Landing: "/admin/"})
		if err != nil {
			return nil, fmt.Errorf("oidc: %w", err)
		}
		auth.HandleFunc("GET "+oidcLogin, o.Login)
		auth.HandleFunc("GET /auth/oidc/callback", o.Callback)
		site.login = oidcLogin
	}
	if path := getenv(envSAMLMetadata); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("saml: %w", err)
		}
		var md saml.EntityDescriptor
		if err := xml.Unmarshal(raw, &md); err != nil {
			return nil, fmt.Errorf("saml: %s is not IdP metadata: %w", path, err)
		}
		sm, err := sso.NewSAML(sso.SAMLConfig{IDPMetadata: &md, EntityID: base + "/auth/saml/metadata", ACSURL: base + "/auth/saml/acs",
			Sessions: sessions, Admit: admit, Landing: "/admin/"})
		if err != nil {
			return nil, fmt.Errorf("saml: %w", err)
		}
		auth.HandleFunc("GET "+samlLogin, sm.Login)
		auth.HandleFunc("POST /auth/saml/acs", sm.ACS)
		auth.HandleFunc("GET /auth/saml/metadata", sm.ServeMetadata)
		if site.login == "" {
			site.login = samlLogin
		}
	}
	auth.HandleFunc("POST /auth/signout", func(w http.ResponseWriter, r *http.Request) {
		sessions.Clear(w, r)
		http.Redirect(w, r, "/", http.StatusSeeOther)
	})
	site.mounts["/auth/"] = auth

	if tok := getenv("FACTORY_SCIM_TOKEN"); tok != "" {
		site.mounts["/scim/v2/"] = scim.NewTenantHandler(dir.Store(), map[string]string{tok: org}, nil)
	}
	var workers admin.Workers
	if path := getenv(envWorkerPools); path != "" {
		pools, err := loadPools(path)
		if err != nil {
			return nil, err
		}
		l := broker.NewLeaser(broker.LeaserOptions{})
		site.mounts["/v1/"] = (&worker.Plane{L: l, Pools: pools}).Handler()
		workers = admin.FromLeaser(l)
	}
	users := getenv(envAdminUsers)
	if users == "" {
		users = filepath.Join(".factory", "state", "admin-users.json")
	}
	site.console, err = admin.New(admin.Config{Org: org, Identity: site.identity, Authorizer: authz.New(), Audit: eeaudit.Open(chainPath()),
		SCIM: store, Groups: groups, Local: &admin.LocalUsers{Path: users}, Policy: policy.Paths{}.FromEnv(), Workers: workers})
	if err != nil {
		return nil, err
	}
	return site, nil
}

// handler serves the site's paths and sends every other request to app. The console guards its
// own routes; app keeps whatever guard it had.
func (s *eeSite) handler(app http.Handler) http.Handler {
	mux := http.NewServeMux()
	for prefix, h := range s.mounts {
		mux.Handle(prefix, h)
	}
	console := s.console.Handler()
	mux.Handle(admin.Prefix, console)
	mux.Handle("/admin", http.RedirectHandler(admin.Prefix, http.StatusMovedPermanently))
	mux.Handle(ui.Prefix, console)
	mux.Handle("/", app)
	return mux
}

// eeServe mounts the site in `factory serve`. With no other guard in front of the serve routes it
// also guards them with the site's identity, so turning the site on never leaves them open.
func eeServe(ctx context.Context, o *serve.Options) error {
	site, err := newEESite(ctx, os.Getenv)
	if err != nil || site == nil {
		return err
	}
	if o.Wrap == nil && o.Access == nil {
		o.Access = &serve.Access{Identity: site.identity, Authorizer: authz.New()}
	}
	inner := o.Wrap
	o.Wrap = func(h http.Handler) http.Handler {
		if inner != nil {
			h = inner(h)
		}
		return site.handler(h)
	}
	return nil
}

// eeDashboard gives `factory dashboard` the site's identity and SSO sign-in.
func eeDashboard(cmd *cobra.Command) error {
	site, err := newEESite(cmd.Context(), os.Getenv)
	if err != nil || site == nil {
		return err
	}
	delete(site.mounts, "/v1/") // the worker plane lives in serve, with the leases
	if site.login == "" {
		return errors.New("dashboard: SSO needs an identity provider; set " + envOIDCSecret + " or " + envSAMLMetadata)
	}
	cmd.SetContext(dashboard.WithSite(cmd.Context(), dashboard.Site{
		Identity: site.identity, Authorizer: authz.New(), Org: site.org,
		SSO:   &web.SSO{Cookie: site.sessions.Name(), Kind: contract.CredOIDCIDToken, Login: site.login},
		Mount: site.handler,
	}))
	return nil
}
