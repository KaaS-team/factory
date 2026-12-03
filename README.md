# KaaS Factory

KaaS Factory turns a goal into reviewed pull requests: it plans tickets, runs them on parallel
coding-agent sessions, checks each result against your gates, and lands them through a merge queue.

## Quickstart

Inside the repository you want to automate:

```sh
factory doctor
factory init --tier solo --tracker github --yes
factory first-run --ready
```

`doctor` checks your tools. `init` writes `factory.yaml` into your repo's `.factory` folder; it takes
the repo from `--repo owner/name` or the `origin` remote, and with the `github` tracker it stops when
neither gives one. Without `--yes` it asks its questions in a terminal form (`--accessible` for plain
prompts), and it exits with an error when stdin is not a terminal. Trackers: `github`, `linear`,
`jira`, `gitlab`, `azure`. Dispatchers: `local` (the default), `claude-cloud`, `fire`, `k8s`.
`first-run --ready` checks that the repo builds, tests and has a gate, and changes nothing.
`first-run --dry-run` goes further: it audits the repository and lists the first fixes, and needs the
`auditor` binary on your `PATH`.

On a real repo, run `factory onboard` instead of `init`: it writes a shadow-mode config and lists the
gaps. Running both needs `--force` on the second, which overwrites the first.

## The loop

```mermaid
flowchart LR
  G[Goal] --> P[Plan]
  P --> T[Tickets]
  T --> S1[Session 1]
  T --> S2[Session 2]
  T --> S3[Session 3]
  S1 & S2 & S3 --> V{Verify}
  V -- pass --> M[Merge queue]
  V -- fail --> T
  M --> B[Green base]
```

Each ticket runs in its own session. Your own gates (tests, lint, build) decide whether a result moves
on. The merge queue lands one change at a time, so the base stays green. Risky changes wait for your
approval.

## Install

```sh
brew install kaas-team/tap/factory
```

Or, with no sudo (installs to `$HOME/.local/bin`, checks the checksum first):

```sh
curl -fsSL https://raw.githubusercontent.com/KaaS-team/factory/main/install.sh | sh
```

Or build from a clone with Go 1.26 or newer: `go build -o factory ./cmd/factory`. More in [docs/install.md](docs/install.md).

The enterprise build (`go build -tags ee ./cmd/factory`, or the `factory-ee_<os>_<arch>` archive from
the next release) adds the `policy` and `scim` commands and carries `ee/LICENSE`.

## CLI

```sh
factory plan "add rate limiting to the API"
factory plan "add rate limiting to the API" --approve
factory run
factory status
factory queue
factory logs <ticket>
factory steer <ticket> "use the existing limiter"
factory cancel <ticket>
factory retry <ticket>
```

`plan` turns a goal into a ticket graph. `--approve` files it. `run` starts the loop.

### Command list

| Group | Commands |
|---|---|
| Set up | `doctor`, `smoke`, `init`, `onboard`, `first-run`, `ready`, `config`, `packs`, `add`, `upgrade`, `version` |
| Plan and run | `plan`, `plan-review`, `triage`, `run`, `stack`, `program`, `resume`, `dispatch`, `serve`, `worker`, `eval`, `design`, `review`, `review-dismiss`, `learn`, `repomap`, `checkpoint`, `browsercheck` |
| Watch and steer | `status`, `queue`, `logs`, `open`, `steer`, `ask`, `manage`, `cancel`, `retry`, `board`, `dashboard`, `report`, `shadow`, `audit`, `attention`, `metrics` |
| Connect | `mcp`, `a2a`, `intake` |

The full flag list for every command is in [docs/cli-reference.md](docs/cli-reference.md). A test keeps
it equal to the real command tree.

## MCP

Use the factory from Claude Code or any MCP client.

```sh
factory mcp
```

This serves over stdio. Add `--http 127.0.0.1:8080` for HTTP at `/mcp`; it needs a bearer secret
(see `factory mcp --help`). Tools include `plan`, `approve_plan`, `create_task`, `status`, `list_tickets`,
`queue`, `dispatch`, `cancel`, `retry` and `steer`. The board is a resource at `factory://board`.

## Tiers

Pick one with `factory init --tier <name>`. Each tier is a preset you can edit afterwards.

| Tier | `--tier` | What it sets |
|---|---|---|
| Solo | `solo` | One slot, local sessions, you approve every change. |
| Team | `startup`, `scaleup` | Three to six local slots, low-risk changes auto-approve. |
| Org | `enterprise` | Six slots, approval always, daily team and monthly spend caps. |
| Enterprise | `regulated` | Approval always, and the requester cannot approve or auto-merge. |

`oss` is a fifth preset: two local slots, approval always.

## Configuration

Settings come from layers, lowest to highest: defaults, the org file, the team file, the repository
file, `FACTORY_*` variables, and flags. The org layer is a ceiling. Every key is in
[docs/config.md](docs/config.md).

The `repo` key names the project in the tracker, and each tracker reads its token and address from
the environment, never from a file:

| `tracker` | `repo` holds | Variables |
|---|---|---|
| `github` | `owner/name` | `GITHUB_TOKEN`, or `GITHUB_APP_PRIVATE_KEY` with the `github_app` keys; `GITHUB_API_URL` |
| `linear` | the team | `LINEAR_API_KEY`, `LINEAR_API_URL` |
| `jira` | the project | `JIRA_API_TOKEN`, `JIRA_URL` |
| `gitlab` | the project | `GITLAB_TOKEN`, `GITLAB_URL` |
| `azure` | the project | `AZURE_DEVOPS_TOKEN`, `AZURE_DEVOPS_ORG_URL` |

## Links

- [docs/config.md](docs/config.md) for every setting.
- [AGENTS.md](AGENTS.md) for the package map and the gate.
- Issues and releases: https://github.com/KaaS-team/factory

## Contributing and license

See [CONTRIBUTING.md](CONTRIBUTING.md) and [LICENSE](LICENSE). Built by [KaaS](https://kaas.team). Security: [SECURITY.md](SECURITY.md).
