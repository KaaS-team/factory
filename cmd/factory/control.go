package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KaaS-team/factory/internal/agent"
	"github.com/KaaS-team/factory/internal/api"
	"github.com/KaaS-team/factory/internal/config"
	"github.com/KaaS-team/factory/internal/core"
	"github.com/KaaS-team/factory/internal/dispatch/fire"
	"github.com/KaaS-team/factory/internal/dispatch/k8s"
	"github.com/KaaS-team/factory/internal/dispatch/local"
	"github.com/KaaS-team/factory/internal/dispatch/routines"
	"github.com/KaaS-team/factory/internal/dispatch/shadow"
	"github.com/KaaS-team/factory/internal/dispatch/spend"
	"github.com/KaaS-team/factory/internal/dispatch/untrusted"
	"github.com/KaaS-team/factory/internal/events"
	"github.com/KaaS-team/factory/internal/githubauth"
	"github.com/KaaS-team/factory/internal/intake"
	"github.com/KaaS-team/factory/internal/mergeq"
	"github.com/KaaS-team/factory/internal/mergeq/wire"
	"github.com/KaaS-team/factory/internal/meter"
	"github.com/KaaS-team/factory/internal/meter/price"
	"github.com/KaaS-team/factory/internal/observe"
	"github.com/KaaS-team/factory/internal/observe/ghsource"
	"github.com/KaaS-team/factory/internal/policygate"
	"github.com/KaaS-team/factory/internal/reconcile"
	"github.com/KaaS-team/factory/internal/reconcile/eventlog"
	"github.com/KaaS-team/factory/internal/route"
	boxrt "github.com/KaaS-team/factory/internal/runtime"
	"github.com/KaaS-team/factory/internal/store"
	"github.com/KaaS-team/factory/internal/tracker/asana"
	"github.com/KaaS-team/factory/internal/tracker/azure"
	"github.com/KaaS-team/factory/internal/tracker/clickup"
	"github.com/KaaS-team/factory/internal/tracker/github"
	"github.com/KaaS-team/factory/internal/tracker/gitlab"
	"github.com/KaaS-team/factory/internal/tracker/jira"
	"github.com/KaaS-team/factory/internal/tracker/linear"
	"github.com/KaaS-team/factory/internal/tracker/plane"
	"github.com/KaaS-team/factory/pkg/sandbox"
	"github.com/KaaS-team/factory/pkg/sandbox/remote"
	gogithub "github.com/google/go-github/v79/github"
)

// newControl builds the api.Control every command talks to. Tests replace it with a fake.
var newControl = func(cfg config.Config) (api.Control, error) {
	d, err := newDeps(cfg)
	if err != nil {
		return nil, err
	}
	if d.Stages, err = stagesFor(cfg); err != nil {
		return nil, fmt.Errorf("open the workflow checkpoints: %w", err)
	}
	// An empty store (first start, or a deleted file) is rebuilt from the thread. Only the GitHub
	// tracker has an observer and thread reads to rebuild from.
	if st, ok := d.Store.(*store.Store); ok {
		if _, gh := d.Tracker.(*github.Tracker); gh {
			if _, err := st.RebuildIfEmpty(context.Background(), d.Tracker, d.Observer); err != nil {
				return nil, fmt.Errorf("rebuild the store from the thread: %w", err)
			}
		}
	}
	return core.New(d, coreConfig(cfg))
}

// newDeps builds the loop's ports from the config. Tests replace it to run a real Core on fakes.
var newDeps = buildDeps

// The environment variables the adapters read. Config holds names and ids, never secrets.
const (
	envGitHubToken   = "GITHUB_TOKEN"
	envGitHubURL     = "GITHUB_API_URL"
	envGitHubAppKey  = "GITHUB_APP_PRIVATE_KEY"
	envLinearToken   = "LINEAR_API_KEY"
	envLinearURL     = "LINEAR_API_URL"
	envJiraToken     = "JIRA_API_TOKEN"
	envJiraURL       = "JIRA_URL"
	envGitLabToken   = "GITLAB_TOKEN"
	envGitLabURL     = "GITLAB_URL"
	envAzureToken    = "AZURE_DEVOPS_TOKEN"
	envAzureOrgURL   = "AZURE_DEVOPS_ORG_URL"
	envAzureRepo     = "AZURE_DEVOPS_REPO"
	envPlaneToken    = "PLANE_API_KEY"
	envPlaneURL      = "PLANE_URL"
	envAsanaToken    = "ASANA_ACCESS_TOKEN"
	envClickUpToken  = "CLICKUP_API_TOKEN"
	envRoutinesToken = "CLAUDE_ROUTINES_TOKEN"
	envRoutinesURL   = "CLAUDE_ROUTINES_URL"
	envRoutine       = "CLAUDE_ROUTINE_ID"

	defaultRoutinesURL = "https://api.anthropic.com"
	readyLabel         = "factory:ready"
	dbPath             = ".factory/cache/factory.db"
	stepLogDir         = ".factory/cache/steps"
	checkpointPath     = ".factory/cache/checkpoints.db"
	specApprovalsPath  = ".factory/state/spec-approvals.json"
)

// trackers is one row per tracker adapter. The key is the value of the `tracker` config key.
var trackers = map[string]func(config.Config) (api.Tracker, error){
	"github": func(c config.Config) (api.Tracker, error) {
		g, err := newGitHubConn(c)
		if err != nil {
			return nil, err
		}
		return g.tracker()
	},
	"linear": func(c config.Config) (api.Tracker, error) {
		return linear.New(linear.Config{Team: c.Repo, TokenEnv: envLinearToken, BaseURL: os.Getenv(envLinearURL), ReadyLabel: readyLabel})
	},
	"jira": func(c config.Config) (api.Tracker, error) {
		return jira.New(jira.Config{BaseURL: os.Getenv(envJiraURL), Project: c.Repo, TokenEnv: envJiraToken, ReadyLabel: readyLabel})
	},
	"gitlab": func(c config.Config) (api.Tracker, error) {
		return gitlab.New(gitlab.Config{BaseURL: os.Getenv(envGitLabURL), Project: c.Repo, TokenEnv: envGitLabToken, ReadyLabel: readyLabel})
	},
	"azure": func(c config.Config) (api.Tracker, error) {
		return azure.New(azure.Config{OrgURL: os.Getenv(envAzureOrgURL), Project: c.Repo, Repository: os.Getenv(envAzureRepo), TokenEnv: envAzureToken, ReadyTag: readyLabel})
	},
	// repo is "<workspace slug>/<project id>".
	"plane": func(c config.Config) (api.Tracker, error) {
		ws, project, ok := strings.Cut(c.Repo, "/")
		if !ok {
			return nil, fmt.Errorf("tracker plane: repo %q is not <workspace>/<project id>", c.Repo)
		}
		return plane.New(plane.Config{BaseURL: os.Getenv(envPlaneURL), Workspace: ws, Project: project, TokenEnv: envPlaneToken, ReadyLabel: readyLabel})
	},
	// repo is the project gid.
	"asana": func(c config.Config) (api.Tracker, error) {
		return asana.New(asana.Config{Project: c.Repo, TokenEnv: envAsanaToken, ReadyTag: readyLabel})
	},
	// repo is the list id.
	"clickup": func(c config.Config) (api.Tracker, error) {
		return clickup.New(clickup.Config{List: c.Repo, TokenEnv: envClickUpToken, ReadyTag: readyLabel})
	},
}

// dispatchers is one row per dispatcher adapter. The key is the value of the `dispatcher` config key.
var dispatchers = map[string]func(context.Context, config.Config) (api.Dispatcher, error){
	"claude-cloud": func(_ context.Context, c config.Config) (api.Dispatcher, error) {
		tok := os.Getenv(envRoutinesToken)
		if tok == "" {
			return nil, fmt.Errorf("dispatcher claude-cloud: env var %s is not set", envRoutinesToken)
		}
		fmt.Fprintln(os.Stderr, config.DispatcherNote(c.Dispatcher))
		return routines.New(routines.Config{BaseURL: routinesURL(), Token: tok, MaxConcurrent: c.Slots})
	},
	"fire": func(_ context.Context, c config.Config) (api.Dispatcher, error) {
		tok, id := os.Getenv(envRoutinesToken), os.Getenv(envRoutine)
		switch {
		case tok == "":
			return nil, fmt.Errorf("dispatcher fire: env var %s is not set", envRoutinesToken)
		case id == "":
			return nil, fmt.Errorf("dispatcher fire: env var %s is not set", envRoutine)
		}
		return fire.New(fire.Config{BaseURL: routinesURL(), Token: tok, Routine: id, Limiter: fire.NewLimiter(time.Now), MaxConcurrent: c.Slots})
	},
	"local": func(ctx context.Context, c config.Config) (api.Dispatcher, error) {
		repo, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		cfg := local.Config{Worktrees: worktrees(repo), MaxConcurrent: c.Slots,
			Sandbox: c.Sandbox && canJail(sandbox.Probe()), GitDir: filepath.Join(repo, ".git"), Runtime: c.SandboxRuntime, SetupRepo: repo}
		cfg.Agent = builderAgent(c.Agents)
		if err := checkRuntime(c.SandboxRuntime); err != nil {
			return nil, err
		}
		if c.Tracker == "github" { // a pull request's author is only known on GitHub
			g, err := newGitHubConn(c)
			if err != nil {
				return nil, err
			}
			if cfg.Untrusted, err = g.untrusted(); err != nil {
				return nil, err
			}
		}
		return local.New(ctx, cfg)
	},
	"k8s": func(ctx context.Context, c config.Config) (api.Dispatcher, error) {
		cfg, err := k8s.FromEnv(os.Getenv, os.ReadFile)
		if err != nil {
			return nil, err
		}
		repo, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		cfg.Source = worktrees(repo).Add
		cfg.MaxConcurrent = c.Slots
		return k8s.New(ctx, cfg)
	},
}

// checkRuntime accepts the sandbox runtimes: "" or "local" for the local jail, "remote" for the service that
// FACTORY_SANDBOX_URL names, and the opt-in box runtimes "docker", "microsandbox" and "e2b". The remote
// ones fail at start-up when that service is not set.
func checkRuntime(rt string) error {
	switch {
	case rt == "" || rt == "local":
		return nil
	case rt == sandbox.BackendRemote:
		_, err := remote.FromEnv()
		return err
	case boxrt.Known(rt):
		_, err := boxrt.Open(rt)
		return err
	}
	return fmt.Errorf("sandbox_runtime %q: want local, %q, %q, %q or %q", rt, sandbox.BackendRemote, boxrt.Docker, boxrt.Microsandbox, boxrt.E2B)
}

// canJail says whether this host can enforce a jail; where it cannot, sandbox: true is a no-op.
func canJail(c sandbox.Capabilities) bool { return c.Landlock || c.SandboxExec }

// gitHubConn is what the GitHub tracker, observer source and merge queue share: one repo, one token.
type gitHubConn struct {
	owner, repo, baseURL string
	footer               string
	http                 *http.Client
}

func newGitHubConn(c config.Config) (gitHubConn, error) {
	owner, repo, ok := strings.Cut(c.Repo, "/")
	if !ok || owner == "" || repo == "" {
		return gitHubConn{}, fmt.Errorf("tracker github: key repo must be owner/name, got %q", c.Repo)
	}
	auth, err := gitHubAuth(c)
	if err != nil {
		return gitHubConn{}, err
	}
	return gitHubConn{owner: owner, repo: repo, footer: c.BrandFooter, baseURL: os.Getenv(envGitHubURL),
		http: &http.Client{Timeout: 30 * time.Second, Transport: auth}}, nil
}

// gitHubAuth signs requests as the GitHub App when its config keys are set, else with GITHUB_TOKEN.
func gitHubAuth(c config.Config) (http.RoundTripper, error) {
	a := c.GitHubApp
	if a.ID == 0 {
		tok := os.Getenv(envGitHubToken)
		if tok == "" {
			return nil, fmt.Errorf("tracker github: env var %s is not set", envGitHubToken)
		}
		return bearer{tok, apiHost(), http.DefaultTransport}, nil
	}
	if a.InstallationID == 0 {
		return nil, errors.New("tracker github: github_app.installation_id is required with github_app.id")
	}
	var pem []byte
	var err error
	if a.KeyFile != "" {
		pem, err = githubauth.KeyFromFile(a.KeyFile)
	} else {
		pem, err = githubauth.KeyFromEnv(envGitHubAppKey)
	}
	if err != nil {
		return nil, fmt.Errorf("tracker github: %w", err)
	}
	app := &githubauth.App{ID: int64(a.ID), InstallationID: int64(a.InstallationID), PrivateKeyPEM: pem, APIBase: os.Getenv(envGitHubURL)}
	if _, err := app.JWT(); err != nil {
		return nil, fmt.Errorf("tracker github: %w", err)
	}
	return appAuth{app, http.DefaultTransport}, nil
}

func (g gitHubConn) tracker() (*github.Tracker, error) {
	return github.New(github.Config{Owner: g.owner, Repo: g.repo, BaseURL: g.baseURL, HTTPClient: g.http, Footer: g.footer})
}

func (g gitHubConn) client() (*gogithub.Client, error) {
	c := gogithub.NewClient(g.http)
	if g.baseURL != "" {
		u, err := url.Parse(strings.TrimSuffix(g.baseURL, "/") + "/")
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("github: bad %s %q", envGitHubURL, g.baseURL)
		}
		c.BaseURL = u
	}
	return c, nil
}

// access reads a login's permission level on the repository.
type access struct {
	c           *gogithub.Client
	owner, repo string
}

func (a access) Permission(ctx context.Context, user string) (string, error) {
	lv, _, err := a.c.Repositories.GetPermissionLevel(ctx, a.owner, a.repo, user)
	return lv.GetPermission(), err
}

// untrusted returns the local dispatcher's Untrusted hook: for a brief whose ticket is a pull
// request, the tools to deny when its author lacks write access. An issue is the operator's own
// work and gets nil; a pull request whose author cannot be read counts as untrusted.
func (g gitHubConn) untrusted() (func(context.Context, api.Brief) []string, error) {
	c, err := g.client()
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, b api.Brief) []string {
		n, err := strconv.Atoi(string(b.Ticket))
		if err != nil {
			return nil
		}
		is, _, err := c.Issues.Get(ctx, g.owner, g.repo, n)
		if err == nil && !is.IsPullRequest() {
			return nil
		}
		return untrusted.Deny(ctx, access{c, g.owner, g.repo}, is.GetUser().GetLogin())
	}, nil
}

// gitHubParts builds the GitHub observer source and merge queue for the repository in the working
// directory. The queue runs every PR through the landing guard, which raises merge_approval and
// missing_proof items in the inbox's attention store. Other trackers keep the not-configured stand-ins.
func gitHubParts(c config.Config, tr *github.Tracker) (api.Observer, core.MergeQueue, error) {
	g, err := newGitHubConn(c)
	if err != nil {
		return nil, nil, err
	}
	client, err := g.client()
	if err != nil {
		return nil, nil, err
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, nil, err
	}
	guard, err := mergeGuard(c, client, g.owner, g.repo, attentionFile)
	if err != nil {
		return nil, nil, err
	}
	q, err := wire.New(tr, dir, mergeq.Config{}, client, g.owner, g.repo, wire.WithGuard(guard))
	if err != nil {
		return nil, nil, err
	}
	return observe.New(ghsource.New(client, g.owner, g.repo, c.Base)), q, nil
}

// recorded stores every session it dispatches, so `factory logs` can find a ticket's latest one.
type recorded struct {
	api.Dispatcher
	st     *store.Store
	prices *price.Catalog
	models *sessionModels
}

// sessionModels remembers the model each dispatched session was briefed with.
type sessionModels struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *sessionModels) set(key, model string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[key] = model
}

func (s *sessionModels) get(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[key]
}

// Usage prices a session's tokens from the embedded catalog when the dispatcher reported none. A
// reported cost is kept as it is, and a model the catalog does not know stays at 0 (unknown), never
// a guess.
func (r recorded) Usage(ctx context.Context, s api.Session) (api.Usage, error) {
	u, err := r.Dispatcher.Usage(ctx, s)
	if err != nil || u.CostUSD != 0 || r.prices == nil {
		return u, err
	}
	res := r.prices.Cost(r.models.get(s.Key), price.Input{Usage: price.Usage{
		"input": float64(u.InputTokens), "output": float64(u.OutputTokens),
		"input_cache_read": float64(u.CacheReadTokens), "input_cache_creation": float64(u.CacheWriteTokens),
	}})
	if res.Total != nil {
		u.CostUSD = *res.Total
	}
	return u, nil
}

func (r recorded) Dispatch(ctx context.Context, b api.Brief) (api.Session, error) {
	s, err := r.Dispatcher.Dispatch(ctx, b)
	if err != nil {
		return s, err
	}
	r.models.set(s.Key, b.Model)
	// Dispatch is idempotent per attempt, so a failed write is safe to retry on the next tick.
	if err := r.st.PutSession(ctx, s); err != nil {
		return s, fmt.Errorf("record session %s: %w", s.Key, err)
	}
	return s, nil
}

func routinesURL() string {
	if u := os.Getenv(envRoutinesURL); u != "" {
		return u
	}
	return defaultRoutinesURL
}

// bearer adds an Authorization header to requests for host only; a redirect must not carry the token away.
type bearer struct {
	token, host string
	next        http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == b.host {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.next.RoundTrip(r)
}

func apiHost() string {
	if u, _ := url.Parse(os.Getenv(envGitHubURL)); u != nil && u.Host != "" {
		return u.Host
	}
	return "api.github.com"
}

// appAuth adds a GitHub App installation token, minted or refreshed as needed, to every request.
type appAuth struct {
	app  *githubauth.App
	next http.RoundTripper
}

func (a appAuth) RoundTrip(r *http.Request) (*http.Response, error) {
	tok, err := a.app.Token(r.Context())
	if err != nil {
		return nil, err
	}
	return bearer{tok, apiHost(), a.next}.RoundTrip(r)
}

func pick[T any](port, key string, table map[string]T) (T, error) {
	f, ok := table[key]
	if !ok {
		var zero T
		names := make([]string, 0, len(table))
		for n := range table {
			names = append(names, n)
		}
		sort.Strings(names)
		return zero, fmt.Errorf("%s: unknown %q (allowed: %s)", port, key, strings.Join(names, ", "))
	}
	return f, nil
}

func buildTracker(c config.Config) (api.Tracker, error) {
	f, err := pick("tracker", c.Tracker, trackers)
	if err != nil {
		return nil, err
	}
	return f(c)
}

func buildDispatcher(ctx context.Context, c config.Config) (api.Dispatcher, error) {
	d, _, _, err := buildDispatcherViews(ctx, c)
	return d, err
}

// buildDispatcherViews is buildDispatcher plus the run page's sources from runViews.
func buildDispatcherViews(ctx context.Context, c config.Config) (api.Dispatcher, *events.Relay, core.Diffs, error) {
	f, err := pick("dispatcher", c.Dispatcher, dispatchers)
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := f(ctx, c)
	if err != nil {
		return nil, nil, nil, err
	}
	relay, diffs, err := runViews(d)
	if err != nil {
		return nil, nil, nil, err
	}
	configureBudget()
	return policygate.Wrap(spend.Wrap(d)), relay, diffs, nil
}

func buildDeps(c config.Config) (core.Deps, error) {
	trk, err := buildTracker(c)
	if err != nil {
		return core.Deps{}, err
	}
	// The dispatcher lives as long as the process; its context is cancelled when the process ends.
	disp, relay, diffs, err := buildDispatcherViews(context.Background(), c)
	if err != nil {
		return core.Deps{}, err
	}
	if err := checkShadowModes(".", c.ShadowModes); err != nil {
		return core.Deps{}, err
	}
	disp = shadow.Wrap(disp, c, shadow.NewFileWriter(shadow.DefaultPath), shadow.WithTracker(trk))
	approvals, err := intake.OpenFileApprovals(specApprovalsPath)
	if err != nil {
		return core.Deps{}, err
	}
	disp = intake.RequireSpecApproval(disp, trk, approvals, c.SpecApproval)
	st, err := openStore()
	if err != nil {
		return core.Deps{}, err
	}
	var obs api.Observer = observe.New(notConfiguredSource{})
	var queue core.MergeQueue = notConfiguredQueue{}
	switch tr := trk.(type) {
	case *github.Tracker:
		if obs, queue, err = gitHubParts(c, tr); err != nil {
			return core.Deps{}, err
		}
	case *gitlab.Tracker:
		// Merge requests stand in for pull requests; Run merges pinned to the approved head SHA.
		obs, queue = observe.New(gitlab.NewSource(tr, c.Base)), gitlab.NewQueue(tr)
	case *azure.Tracker:
		// Pull requests in the project's repository (AZURE_DEVOPS_REPO, default the project name).
		obs, queue = observe.New(azure.NewSource(tr, c.Base)), azure.NewQueue(tr)
	}
	// The run's merge step is a `factory merge` round under landing.mode and the revert watch.
	if queue, err = newLandingQueue(queue, latestObservation(obs, st), c.Landing, os.Stderr, &landingWatches); err != nil {
		return core.Deps{}, err
	}
	if c.Shadow {
		// Shadow mode writes nothing to the repo: the queue lists entries but never merges.
		queue = shadowQueue{queue}
	}
	steps, err := eventlog.Open(stepLogDir)
	if err != nil {
		return core.Deps{}, err
	}
	b := func(usd float64) api.Budget { return api.Budget{USD: usd} }
	prices, err := price.Load()
	if err != nil {
		return core.Deps{}, fmt.Errorf("load the price catalog: %w", err)
	}
	ask, err := askStage(c)
	if err != nil {
		return core.Deps{}, err
	}
	return core.Deps{
		Tracker: trk, Dispatcher: recorded{disp, st, prices, &sessionModels{}}, Observer: obs, Store: st,
		Meter: meter.New(meter.Budgets{Node: b(c.Budgets.Node), Ticket: b(c.Budgets.Ticket), TeamDay: b(c.Budgets.TeamDay)}, time.Now),
		Queue: queue, Clock: core.RealClock{}, Log: steps, Output: relay, Diffs: diffs, Ask: ask,
		EndRun: endRun,
	}, nil
}

// endRun writes a finished run's line to the ledger in the working directory, the one `factory metrics`
// reads, so cost per accepted outcome counts runs by workflow and prompt variant.
func endRun(ctx context.Context, r spend.RunEnd) error { return spend.EndRun(ctx, ".", nil, r) }

// askStage answers factory:ask issues on the builder agent, read-only, in a throwaway worktree of
// origin/<base> of the repo the factory runs in. Shadow mode writes nothing, so it answers none.
func askStage(c config.Config) (core.Asker, error) {
	if c.Shadow {
		return nil, nil
	}
	a, ok := agent.Lookup(builderAgent(c.Agents))
	if !ok {
		return nil, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	base := c.Base
	if base == "" {
		base = "main"
	}
	return core.AgentAsker{Agent: a, Dir: dir, Ref: "origin/" + base}, nil
}

// latestObservation observes a ticket's newest recorded attempt.
func latestObservation(obs api.Observer, st *store.Store) func(context.Context, api.TicketID) (api.Observation, error) {
	return func(ctx context.Context, id api.TicketID) (api.Observation, error) {
		s, err := st.LatestSession(ctx, id)
		if err != nil {
			return api.Observation{}, err
		}
		return obs.Observe(ctx, id, s.Attempt)
	}
}

// outputSource is the optional dispatcher hook for a session's raw output; the local dispatcher has it.
type outputSource interface {
	OnOutput(func(api.TicketID, events.Chunk))
}

// runViews connects what the run page shows to the dispatcher before any wrapper hides it: the
// agent's raw output, and the attempt's diff from the worktree the local dispatcher made.
func runViews(disp api.Dispatcher) (*events.Relay, core.Diffs, error) {
	relay := &events.Relay{}
	o, ok := disp.(outputSource)
	if !ok {
		return relay, nil, nil
	}
	o.OnOutput(relay.Send)
	if _, local := disp.(*local.Dispatcher); !local {
		return relay, nil, nil
	}
	repo, err := os.Getwd()
	if err != nil {
		return nil, nil, err
	}
	return relay, worktrees(repo), nil
}

func openStore() (*store.Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	return store.Open(dbPath)
}

func coreConfig(c config.Config) core.Config {
	return core.Config{
		Reconcile: reconcile.Config{Tick: c.PollInterval, StallAfter: c.StallAfter, MaxAttempts: c.MaxRetries, MaxConcurrent: c.Slots, Base: c.Base},
		Team:      c.Repo,
		Budget:    api.Budget{USD: c.Budgets.Ticket},
		Route:     route.Config{Models: c.Models, BySize: c.RouteBySize},
	}
}

// notConfiguredQueue stands in for the merge queue on trackers other than GitHub, GitLab and Azure DevOps.
type notConfiguredQueue struct{}

func (notConfiguredQueue) Enqueue(context.Context, api.TicketID, int) error { return nil }
func (notConfiguredQueue) Queued(context.Context) ([]mergeq.Entry, error)   { return nil, nil }
func (notConfiguredQueue) Run(context.Context) (mergeq.Report, error) {
	return mergeq.Report{}, errors.New("merge queue is not configured in this build")
}

// shadowQueue reads the wrapped queue but refuses Run, so shadow mode never merges or pushes.
type shadowQueue struct{ core.MergeQueue }

func (shadowQueue) Enqueue(context.Context, api.TicketID, int) error { return nil }
func (shadowQueue) Run(context.Context) (mergeq.Report, error) {
	return mergeq.Report{}, errors.New("merge queue does not run in shadow mode")
}

// notConfiguredSource stands in for the observer source on trackers other than GitHub, GitLab and Azure DevOps.
type notConfiguredSource struct{}

var errNoSource = errors.New("observer source is not configured in this build")

func (notConfiguredSource) Branch(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, errNoSource
}
func (notConfiguredSource) PullRequest(context.Context, string) (observe.PR, bool, error) {
	return observe.PR{}, false, errNoSource
}
func (notConfiguredSource) Checks(context.Context, int) (observe.Checks, error) {
	return observe.ChecksNone, errNoSource
}
func (notConfiguredSource) DiffFiles(context.Context, string) ([]string, error) {
	return nil, errNoSource
}
