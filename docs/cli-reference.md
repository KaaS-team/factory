# CLI reference

Generated from the command tree. Do not edit by hand.

## factory

`factory`

Plan work into tickets and run them on parallel coding-agent sessions

## factory a2a

`factory a2a [flags]`

Serve the factory as an A2A agent

| Flag | Type | Default | Description |
|---|---|---|---|
| `--addr` | string | `127.0.0.1:8787` | listen address |
| `--audit-log` | string | `.factory/a2a-audit.jsonl` | file that gets one JSON line per call |
| `--signing-key` | string | `` | ECDSA P-256 PEM key that signs the agent card (a new key per start when empty) |

## factory add

`factory add <repo>#<path>[@ref] [flags]`

Pin a file from a GitHub repository (MIT or Apache-2.0 only) in factory.lock

| Flag | Type | Default | Description |
|---|---|---|---|
| `--kind` | string | `` | skill, agent, workflow or check (default: from the path) |
| `--root` | string | `.` | repository root holding factory.lock and .factory/cache |

## factory apply

`factory apply <proposal.json> [flags]`

Threat-scan an agent's proposal file and write its changes only when the scan is clean

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dir` | string | `.` | checkout to write the changes into |

## factory ask

`factory ask <ticket> <question...> [flags]`

Ask a read-only question about a running or finished ticket, answered from its ledger and transcript

| Flag | Type | Default | Description |
|---|---|---|---|
| `--json` | bool | `false` | print the answer as JSON |

## factory attention

`factory attention [flags]`

List what needs a person: approvals, refusals, stops and missing proof

| Flag | Type | Default | Description |
|---|---|---|---|
| `--file` | string | `.factory/attention.json` | attention store file |

## factory attention resolve

`factory attention resolve <id> <approve|reject|retry|dismiss>`

Close an attention item with one of its allowed actions

## factory audit

`factory audit`

Read the audit log of what the factory did

## factory audit export

`factory audit export [flags]`

Print audit records from the last --since, as jsonl or csv

| Flag | Type | Default | Description |
|---|---|---|---|
| `--format` | string | `jsonl` | jsonl or csv |
| `--since` | string | `7d` | how far back to read, such as 7d or 12h |

## factory best-of

`factory best-of <ticket> [flags]`

Run one ready ticket on N agents and keep the branch whose gate is green with the smallest diff

| Flag | Type | Default | Description |
|---|---|---|---|
| `--agent` | stringSlice | `[claude]` | agents the attempts run on, in turn (repeat or comma-separate) |
| `--base` | string | `HEAD` | ref every attempt starts from |
| `--gate` | string | `if [ -x .factory/gates.sh ]; then .factory/gates.sh; else gates.sh; fi` | gate command run in each worktree; only a GREEN FACTORY_GATES line passes |
| `--gate-timeout` | duration | `30m0s` | limit per gate run |
| `--n` | int | `2` | number of attempts |

## factory board

`factory board [flags]`

Open the terminal board

| Flag | Type | Default | Description |
|---|---|---|---|
| `--operator` | bool | `false` | show tokens against budget on each card |
| `--replay` | string | `` | play a recorded headless event stream (NDJSON) instead of a live fleet |
| `--speed` | float64 | `1` | replay speed: 10 plays ten times faster than recorded |

## factory browsercheck

`factory browsercheck [flags]`

Run browser steps in headless Chrome and print one FACTORY_GATES line

| Flag | Type | Default | Description |
|---|---|---|---|
| `--out` | string | `.factory/browser-out` | directory for screenshots |
| `--profile` | string | `` | Chrome user-data-dir whose Default profile is copied, without caches, for the run |
| `--secrets` | string | `` | YAML file of secrets for type_secret steps; values are never printed |
| `--steps` | string | `.factory/browser-steps.yaml` | YAML file of browser steps |

## factory cancel

`factory cancel <ticket>`

Cancel a ticket's running session

## factory checkpoint

`factory checkpoint`

Snapshot and restore the worktree around an agent session

## factory checkpoint diff

`factory checkpoint diff <session> <run>`

List the paths that differ between run N and the worktree now

## factory checkpoint drop

`factory checkpoint drop <session>`

Delete a session's snapshots

## factory checkpoint reap

`factory checkpoint reap`

Delete snapshots and scratch dirs left by sessions that never ended

## factory checkpoint restore

`factory checkpoint restore <session> <run>`

Put the worktree back as run N saved it

## factory checkpoint save

`factory checkpoint save <session> <run>`

Snapshot tracked, staged and untracked files as run N

## factory config

`factory config`

Read resolved configuration

## factory config explain

`factory config explain <key>`

Print which layer set a key and which layers it overrode

## factory config get

`factory config get <key>`

Print the resolved value of a key

## factory dashboard

`factory dashboard [flags]`

Serve the fleet web app: board, attention inbox and run timelines

| Flag | Type | Default | Description |
|---|---|---|---|
| `--addr` | string | `127.0.0.1:8787` | listen address (loopback by default) |
| `--allow-actions` | bool | `false` | let the local user retry, cancel, steer and resolve attention items |
| `--operator` | bool | `false` | show usage and budget numbers |

## factory design

`factory design`

Make design edits to a JSX tree without a coding agent

| Flag | Type | Default | Description |
|---|---|---|---|
| `--jail` | bool | `false` | run the pack under the sandbox with no network and only the tree writable |
| `--pack` | string | `packs/design` | directory of the design pack |

## factory design edit

`factory design edit <dir> <file> <requests.json> [flags]`

Apply edit requests (a JSON list of requests) to a file and print the diff without writing it

| Flag | Type | Default | Description |
|---|---|---|---|
| `--strip-ids` | bool | `false` | leave no data-oid or move key in the result |

## factory design stamp

`factory design stamp <dir>`

Give every JSX element under dir one unique oid

## factory design tweak

`factory design tweak <dir> <delta>`

Apply a design delta (a file under dir) to the tree; fail when the edit needs an agent

## factory dispatch

`factory dispatch <ticket>`

Start a session for a ticket now

## factory doctor

`factory doctor`

Check the tools and settings the factory needs

## factory egress

`factory egress [flags]`

Start the session egress proxy with the egress.allow host allowlist from config

| Flag | Type | Default | Description |
|---|---|---|---|
| `--ca-out` | string | `` | file to write the proxy CA certificate to (PEM) |
| `--listen` | string | `127.0.0.1:3128` | address the proxy listens on |

## factory eval

`factory eval [flags]`

Run the fixtures matrix and write a scorecard

| Flag | Type | Default | Description |
|---|---|---|---|
| `--agent` | string | `` | agent preset name, never a model name (required) |
| `--arm` | stringSlice | `[preset]` | arms to run: preset, control (bare-bash baseline) |
| `--fixtures` | string | `evals/fixtures` | directory of fixtures |
| `--format` | string | `` | edit format axis, e.g. diff or whole |
| `--out` | string | `evals` | directory the scorecard is written to |
| `--packs` | string | `` | packs lock file the run used, e.g. factory.lock |
| `--redo` | bool | `false` | rerun tickets --run-dir already finished |
| `--replay` | bool | `false` | re-score the outputs stored in --run-dir without dispatching |
| `--run-dir` | string | `` | keep results and trajectories here so a killed run resumes |
| `--split` | string | `dev` | samples to run: dev (default) or holdout; holdout runs only when named |
| `--tries` | int | `1` | tries per ticket; the scorecard gets pass_rate_1..N |
| `--workflow` | string | `` | workflow name (required) |

## factory eval check

`factory eval check [flags]`

Lint the fixtures; exit 1 when one is malformed

| Flag | Type | Default | Description |
|---|---|---|---|
| `--fix` | bool | `false` | write back the data the tree determines |
| `--fixtures` | string | `evals/fixtures` | directory of fixtures |

## factory eval compare

`factory eval compare <old> <new>`

Compare two sets of trajectory files offline

## factory eval diff

`factory eval diff <old.json> <new.json>`

Compare two scorecards; exit 1 when the new one is worse

## factory eval replay

`factory eval replay <run.trace.jsonl>`

Print the spans a run recorded, gate spans with their triggered flag

## factory eval run

`factory eval run [flags]`

Run one split of the fixtures matrix and write a scorecard

| Flag | Type | Default | Description |
|---|---|---|---|
| `--agent` | string | `` | agent preset name, never a model name (required) |
| `--arm` | stringSlice | `[preset]` | arms to run: preset, control (bare-bash baseline) |
| `--fixtures` | string | `evals/fixtures` | directory of fixtures |
| `--format` | string | `` | edit format axis, e.g. diff or whole |
| `--out` | string | `evals` | directory the scorecard is written to |
| `--packs` | string | `` | packs lock file the run used, e.g. factory.lock |
| `--redo` | bool | `false` | rerun tickets --run-dir already finished |
| `--replay` | bool | `false` | re-score the outputs stored in --run-dir without dispatching |
| `--run-dir` | string | `` | keep results and trajectories here so a killed run resumes |
| `--split` | string | `dev` | samples to run: dev (default) or holdout; holdout runs only when named |
| `--tries` | int | `1` | tries per ticket; the scorecard gets pass_rate_1..N |
| `--workflow` | string | `` | workflow name (required) |

## factory eval splits

`factory eval splits <scorecard.json>...`

Print pass rate per split, dev and holdout side by side

## factory eval stats

`factory eval stats <trajectories>`

Summarise trajectory files offline

## factory first-run

`factory first-run [flags]`

Audit this repo and show what the factory would fix, at no cost

| Flag | Type | Default | Description |
|---|---|---|---|
| `--annotations` | string | `.factory/annotations.yml` | reason-tagged suppressions file; the default is optional |
| `--dir` | string | `.` | the repository --ready checks |
| `--dry-run` | bool | `false` | stop after the report; say what would be dispatched |
| `--fix` | bool | `false` | dispatch one build for the first covered finding and open a draft pull request; with --ready, repair failed checks in place instead |
| `--gh` | string | `` | also audit this GitHub repo (owner/repo) |
| `--ready` | bool | `false` | check the repo is ready for agents: builds, tests, AGENTS.md, gate script, CI, branch protection; with --fix, repair what can be repaired in place |
| `--sarif` | string | `` | also write the findings to this file as SARIF 2.1.0 |

## factory init

`factory init [flags]`

Write .factory/factory.yaml from a tier preset

| Flag | Type | Default | Description |
|---|---|---|---|
| `--accessible` | bool | `false` | plain numbered prompts instead of the full-screen form |
| `--dir` | string | `.` | repo root to write into |
| `--dispatcher` | string | `` | dispatcher: local, claude-cloud, fire, k8s; default local |
| `--force` | bool | `false` | overwrite an existing .factory/factory.yaml |
| `--repo` | string | `` | owner/name; default from the origin remote |
| `--tier` | string | `` | tier preset: solo, startup, scaleup, enterprise, regulated, oss |
| `--tracker` | string | `` | tracker: github, linear, jira, gitlab, azure, plane, asana, clickup; github needs owner/name from --repo or the origin remote |
| `--yes` | bool | `false` | run without prompts; needs --tier and --tracker (without it, init needs a terminal) |

## factory intake

`factory intake`

Take work from Slack and Sentry

## factory intake serve

`factory intake serve [flags]`

Serve the Slack events and Sentry webhook endpoints

| Flag | Type | Default | Description |
|---|---|---|---|
| `--addr` | string | `127.0.0.1:8787` | listen address |
| `--sentry-secret-env` | string | `FACTORY_SENTRY_CLIENT_SECRET` | env var holding the Sentry client secret |
| `--slack-secret-env` | string | `FACTORY_SLACK_SIGNING_SECRET` | env var holding the Slack signing secret |
| `--slack-token-env` | string | `FACTORY_SLACK_BOT_TOKEN` | env var holding the Slack bot token |
| `--store` | string | `.factory/intake/tickets.jsonl` | ticket file |

## factory learn

`factory learn [flags]`

Open the lessons PR, or with --export print lessons as JSONL (--all: every registered repo)

| Flag | Type | Default | Description |
|---|---|---|---|
| `--all` | bool | `false` | cover every registered repo |
| `--export` | bool | `false` | print lessons as JSONL instead of opening a PR; writes no database |

## factory logs

`factory logs <ticket> [flags]`

Print what a ticket's session is doing

| Flag | Type | Default | Description |
|---|---|---|---|
| `-f, --follow` | bool | `false` | keep polling until the session ends |
| `--interval` | duration | `5s` | poll interval for --follow |
| `--json` | bool | `false` | print one JSON event per line |

## factory manage

`factory manage [flags]`

Watch active runs: nudge or restart stalled ones, handle failing CI, feed review comments back

| Flag | Type | Default | Description |
|---|---|---|---|
| `--every` | duration | `5m0s` | time between passes |
| `--once` | bool | `false` | run one pass and exit |
| `--restart-after` | duration | `2h0m0s` | no progress for this long: queue a new attempt (0 = never) |
| `--stall-after` | duration | `30m0s` | no progress for this long: send a nudge |

## factory mcp

`factory mcp [flags]`

Serve the factory to Claude Code over stdio, or over HTTP with --http (MCP)

| Flag | Type | Default | Description |
|---|---|---|---|
| `--http` | string | `` | serve streamable HTTP at /mcp on this address (default host 127.0.0.1); with FACTORY_OIDC_ISSUER and FACTORY_OIDC_AUDIENCE it requires OIDC bearer tokens; otherwise the static token is read from FACTORY_MCP_TOKEN |
| `--read-only` | bool | `false` | serve only the read tools; write tools are refused |
| `--resource-url` | string | `` | public URL of the /mcp endpoint, published in the protected resource metadata (default: FACTORY_OIDC_AUDIENCE when it is a URL) |

## factory merge

`factory merge [flags]`

Run one merge queue round under the landing policy (mode off by default: lands nothing)

| Flag | Type | Default | Description |
|---|---|---|---|
| `--changes` | string | `` | JSON list of queued changes: id, branch, files, lines, confidence, ci, approved (- for stdin) |
| `--landing.autopilot` | string | `` | overrides config key landing.autopilot |
| `--landing.ci_cmd` | string | `` | overrides config key landing.ci_cmd |
| `--landing.denied` | stringSlice | `[]` | paths no landed change may touch (glob, or dir/**) |
| `--landing.land_cmd` | string | `` | overrides config key landing.land_cmd |
| `--landing.max_batch` | string | `` | overrides config key landing.max_batch |
| `--landing.max_files` | string | `` | overrides config key landing.max_files |
| `--landing.max_lines` | string | `` | overrides config key landing.max_lines |
| `--landing.mode` | string | `` | overrides config key landing.mode |
| `--landing.revert_cmd` | string | `` | overrides config key landing.revert_cmd |
| `--landing.revert_watch` | string | `` | overrides config key landing.revert_watch |
| `--landing.test_cmd` | string | `` | overrides config key landing.test_cmd |
| `--landing.threshold` | string | `` | overrides config key landing.threshold |
| `--landing.watch_window` | string | `` | overrides config key landing.watch_window |

## factory metrics

`factory metrics [flags]`

Cost per accepted outcome per workflow or team, or per prompt variant of one workflow

| Flag | Type | Default | Description |
|---|---|---|---|
| `--by` | string | `workflow` | group by workflow or team |
| `--json` | bool | `false` | print JSON |
| `--since` | string | `` | window start, RFC 3339 or YYYY-MM-DD (inclusive) |
| `--team` | string | `` | only this team |
| `--until` | string | `` | window end, RFC 3339 or YYYY-MM-DD (exclusive) |
| `--workflow` | string | `` | compare the prompt variants of this workflow |

## factory onboard

`factory onboard [flags]`

Detect this repo, write a starter shadow config and list what is missing

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dir` | string | `.` | the repository to onboard |
| `--dry-run` | bool | `false` | show the config and the gaps; write nothing |
| `--force` | bool | `false` | overwrite an existing .factory/factory.yaml |
| `--tier` | string | `solo` | starter tier preset, as in `factory init` |
| `--tracker` | string | `github` | issue tracker, as in `factory init` |

## factory open

`factory open <ticket> [flags]`

Print the worktree of a ticket's latest run, or open it in t3code with --t3

| Flag | Type | Default | Description |
|---|---|---|---|
| `--t3` | bool | `false` | open the worktree in t3code (needs t3code or t3 on PATH) |

## factory packs

`factory packs`

Inspect the packs pinned in factory.lock

## factory packs install

`factory packs install <name>[@version] [flags]`

Install a pack from a signed catalogue

| Flag | Type | Default | Description |
|---|---|---|---|
| `--catalogue` | string | `` | catalogue file or URL; its signature is read from <catalogue>.sig |
| `--pubkey` | string | `` | base64 ed25519 public key (default: $FACTORY_PACKS_PUBKEY) |
| `--root` | string | `.` | repository root holding factory.lock and .factory/cache |

## factory packs list

`factory packs list [flags]`

Print each lock entry

| Flag | Type | Default | Description |
|---|---|---|---|
| `--json` | bool | `false` | print JSON |
| `--root` | string | `.` | repository root holding factory.lock and .factory/cache |

## factory packs match

`factory packs match <dir> [flags]`

List the skill packs whose paths or keywords match

| Flag | Type | Default | Description |
|---|---|---|---|
| `--path` | stringSlice | `[]` | a file the task touches (repeatable) |
| `--text` | string | `` | the task text |

## factory packs migrate

`factory packs migrate <owner/repo#path> [flags]`

Run a migration pack pinned in factory.lock over the repository

| Flag | Type | Default | Description |
|---|---|---|---|
| `--root` | string | `.` | repository root holding factory.lock and .factory/cache |

## factory packs run

`factory packs run <pack.yaml> -- <command> [args] [flags]`

Run a command and retry it while the manifest's success checks fail

| Flag | Type | Default | Description |
|---|---|---|---|
| `--root` | string | `.` | repository root holding factory.lock and .factory/cache |
| `--unlocked` | bool | `false` | run a pack that is not pinned in factory.lock (local authoring only) |

## factory packs upgrade

`factory packs upgrade [flags]`

Bump pinned packs to their newest upstream when the eval says it is not worse

| Flag | Type | Default | Description |
|---|---|---|---|
| `--baseline` | string | `` | scorecard JSON of the pinned version |
| `--cache` | string | `` | directory for cached bare repositories (default: factory-packs under the system temp dir) |
| `--candidate` | string | `` | scorecard JSON of the new version |
| `--dir` | string | `.` | directory holding factory.lock |
| `--dry-run` | bool | `false` | report what would change and write nothing |
| `--remote` | string | `https://github.com` | base URL packs are cloned from |
| `--tolerance` | float64 | `0.05` | largest allowed rise in tokens per merged PR, as a fraction |

## factory packs verify

`factory packs verify [flags]`

Re-hash the cache against factory.lock

| Flag | Type | Default | Description |
|---|---|---|---|
| `--root` | string | `.` | repository root holding factory.lock and .factory/cache |

## factory plan

`factory plan [goal] [flags]`

Turn a goal, epic or spec into a ticket DAG; --approve files it

| Flag | Type | Default | Description |
|---|---|---|---|
| `--approve` | bool | `false` | file the tickets (or write the ranks); without it nothing is written |
| `--epic` | int | `0` | read the spec and tickets from epic issue `n` |
| `--from-prd` | string | `` | read a PRD from `file` and draft the epic and ordered tickets from it |
| `--json` | bool | `false` | print the DAG as JSON |
| `--rank` | string | `` | rank ready tickets by `method` (rice or wsjf) from their Score line; with --approve write the priorities |
| `--repo-dir` | string | `` | the repository the agent reads when drafting from a goal (default: here) |
| `--slice` | bool | `false` | cut straight dependency chains into units of about 30 minutes, one PR each |
| `--spec` | string | `` | read the spec and tickets from `file` |

## factory plan-review

`factory plan-review [flags]`

Review a plan in the terminal: its epic, tickets and acceptance criteria; approve or revise

| Flag | Type | Default | Description |
|---|---|---|---|
| `--from-prd` | string | `` | review the epic and tickets drafted from the PRD in `file` |

## factory program

`factory program <epic> [flags]`

Run an epic as a program: a tech lead dispatches worker tickets and adjusts the plan

| Flag | Type | Default | Description |
|---|---|---|---|
| `--run` | string | `` | the run id (default program-<epic>) |

## factory queue

`factory queue`

Show tickets ready to run and the merge queue

## factory ready

`factory ready [flags]`

Open the first-run readiness report: checks, fixes, and a key to apply them

| Flag | Type | Default | Description |
|---|---|---|---|
| `--dir` | string | `.` | the repository to check |

## factory repomap

`factory repomap [flags]`

Print a ranked, token-budgeted symbol map of the repository for a context pack

| Flag | Type | Default | Description |
|---|---|---|---|
| `--budget` | int | `1024` | token budget of the map |
| `--root` | string | `.` | repository root |
| `--ticket` | string | `` | ticket text; files and identifiers it names seed the ranking |

## factory report

`factory report [flags]`

Show tokens per merged PR, rework, human touches and cycle time (operator only)

| Flag | Type | Default | Description |
|---|---|---|---|
| `--brief` | bool | `false` | print the daily brief: merged, reverted, not merged and touched by a person (24h unless --since is set) |
| `--budget` | bool | `false` | print spend against each budget in .factory/budgets.yaml |
| `--by` | string | `team` | group rows by team, workflow or pack |
| `--churn` | string | `14d` | with --cost, a revert within this long after merge counts against the PR |
| `--cost` | bool | `false` | print cost per surviving merged PR, per repo and in total |
| `--json` | bool | `false` | write JSON instead of markdown |
| `--out` | string | `` | write the report to this file; never under .github/ or a PR body file |
| `--since` | string | `7d` | window length ending now, such as 7d or 36h |

## factory resume

`factory resume <run>`

Continue a stack or program run from its state on disk after a crash

## factory retry

`factory retry <ticket>`

Queue a new attempt for a ticket

## factory review

`factory review [flags]`

Run the check packs in .factory/checks against the uncommitted changes, edits returned as patches

| Flag | Type | Default | Description |
|---|---|---|---|
| `--base` | string | `` | ref the prompt's diff starts from (empty: only the uncommitted changes) |
| `--second` | bool | `false` | also review each check with a fresh session of an installed agent from another model family |
| `--timeout` | duration | `10m0s` | limit per check |

## factory review-dismiss

`factory review-dismiss <kind> [flags]`

Record a review finding as wrong so the review stops repeating it

| Flag | Type | Default | Description |
|---|---|---|---|
| `--file` | string | `` | file the finding was on |
| `--reason` | string | `` | why the finding was wrong |
| `--reword` | string | `` | the wording you wanted instead |

## factory run

`factory run [flags]`

Run the factory; --headless streams one JSON event per line

| Flag | Type | Default | Description |
|---|---|---|---|
| `--headless` | bool | `false` | print one api.Event JSON object per line and nothing else on stdout |
| `--slots` | int | `0` | number of parallel slots (overrides config) |

## factory serve

`factory serve [flags]`

Run the factory loop as a service with /healthz, /readyz and /events

| Flag | Type | Default | Description |
|---|---|---|---|
| `--addr` | string | `127.0.0.1:8787` | address for /healthz, /readyz and /events |
| `--drain` | duration | `30s` | how long to wait for the tick in flight on SIGTERM |

## factory serve token

`factory serve token`

Print a session token for the serve listener, signed from KAAS_SERVE_PASSWORD

## factory shadow

`factory shadow [flags]`

Summarize what shadow mode would have dispatched

| Flag | Type | Default | Description |
|---|---|---|---|
| `--file` | string | `.factory/shadow.ndjson` | shadow log to read |

## factory smoke

`factory smoke [flags]`

Run the loop once against a sandbox GitHub repository with a fake agent

| Flag | Type | Default | Description |
|---|---|---|---|
| `--shadow` | bool | `false` | shadow run: nothing is dispatched or merged |
| `--timeout` | duration | `5m0s` | how long to wait for the work to land |

## factory stack

`factory stack <epic> [flags]`

Open an epic's plan as a stack of branches and PRs, each based on the one below

| Flag | Type | Default | Description |
|---|---|---|---|
| `--prefix` | string | `stack/` | the prefix of each branch name |
| `--run` | string | `` | the run id (default stack-<epic>) |
| `--trunk` | string | `main` | the branch the bottom PR targets |

## factory status

`factory status [flags]`

Show the board, one row per slot

| Flag | Type | Default | Description |
|---|---|---|---|
| `--json` | bool | `false` | print the board as one JSON object |

## factory steer

`factory steer <ticket> [message...]`

Send a message to a ticket's running session

## factory triage

`factory triage <ticket> [flags]`

Classify a ticket and decide: proceed, needs-info, duplicate or refused

| Flag | Type | Default | Description |
|---|---|---|---|
| `--apply` | bool | `false` | write the decision back to the ticket as a comment; without it nothing is written |
| `--json` | bool | `false` | print the decision as JSON |
| `--protected` | stringSlice | `[]` | path `prefixes` agents may not edit; a ticket naming one is refused |

## factory upgrade

`factory upgrade [flags]`

Replace this binary with the latest factory release

| Flag | Type | Default | Description |
|---|---|---|---|
| `--check` | bool | `false` | report whether a newer release exists and change nothing |

## factory version

`factory version`

Print the factory version

## factory worker

`factory worker`

Run a self-hosted worker, or the plane that leases to it

## factory worker plane

`factory worker plane [flags]`

Serve the worker API: registry, leases and re-leasing

| Flag | Type | Default | Description |
|---|---|---|---|
| `--listen` | string | `:8080` | address to listen on |
| `--pools` | string | `` | file of `pool sha256hex` lines; hashes only, never tokens |
| `--ttl` | duration | `30s` | lease and worker lifetime without a heartbeat |

## factory worker run

`factory worker run [flags]`

Connect outbound to the control plane, lease jobs and run them here

| Flag | Type | Default | Description |
|---|---|---|---|
| `--allow` | stringSlice | `[factory]` | program names a job may run |
| `--cap` | stringSlice | `[]` | capability this worker offers, for example docker |
| `--drain` | duration | `5m0s` | how long SIGTERM lets the current job finish |
| `--label` | stringSlice | `[]` | label key=value (os and arch are added) |
| `--plane` | string | `` | control plane URL (https) |
| `--token-file` | string | `` | file holding the pool token |

## factory worker token

`factory worker token <pool>`

Mint a pool token: the token goes to stdout, the line for --pools to stderr
