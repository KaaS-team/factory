# KaaS Factory

KaaS Factory turns a goal into reviewed pull requests: it plans tickets, runs them on parallel
coding-agent sessions, checks each result against your gates, and lands them through a merge queue.

## Quickstart

Inside the repository you want to automate:

```sh
factory doctor
factory init --tier solo
factory first-run --dry-run
```

`doctor` checks your tools. `init` writes `factory.yaml` into your repo's `.factory` folder. `first-run --dry-run` audits the
repository, lists the first fixes, and changes nothing. On a real repo, run `factory onboard` first: it writes a shadow-mode config and lists the gaps.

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

Or build from source with Go 1.26 or newer: `go install github.com/KaaS-team/factory/cmd/factory@latest`. More in [docs/install.md](docs/install.md).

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

`factory apply <proposal.json> --dir <checkout>` is the write half of the propose and apply split. It
threat-scans an agent's proposal (secrets, CI or hook edits, paths that leave the checkout, network
calls off the task's egress allowlist) and writes the changes only when the scan is clean. A refused
proposal writes nothing, prints each finding and exits 3.

### Command list

| Group | Commands |
|---|---|
| Set up | `doctor`, `smoke`, `init`, `onboard`, `first-run`, `ready`, `config`, `packs`, `add`, `upgrade`, `version` |
| Plan and run | `plan`, `plan-review`, `triage`, `run`, `stack`, `program`, `resume`, `dispatch`, `serve`, `worker`, `eval`, `design`, `review`, `review-dismiss`, `learn`, `repomap`, `checkpoint`, `browsercheck`, `apply` |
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
| Team | `startup`, `scaleup` | Three to six slots on routines, low-risk changes auto-approve. |
| Org | `enterprise` | Six slots, approval always, daily team and monthly spend caps. |
| Enterprise | `regulated` | Approval always, and the requester cannot approve or auto-merge. |

`oss` is a fifth preset: two local slots, approval always.

## Configuration

Settings come from layers, lowest to highest: defaults, the org file, the team file, the repository
file, `FACTORY_*` variables, and flags. The org layer is a ceiling. Every key is in
[docs/config.md](docs/config.md).

`sandbox_runtime` picks where the local dispatcher runs each agent. Empty or `local` keeps the host
jail. `remote` uses the service `FACTORY_SANDBOX_URL` names. `docker`, `microsandbox` and `e2b` are
opt-in boxes: when the worktree has a .factory/setup.json file (a base image and setup steps), the first
run builds a warm image from it and later runs start from that image. `docker` needs that file, since
it has no default image; `microsandbox` and `e2b` reach their service through `FACTORY_SANDBOX_URL`
and `FACTORY_SANDBOX_TOKEN` and refuse to start without them. The box gets the worktree path as its
working directory; it does not mount or copy the worktree.

## Links

- [docs/config.md](docs/config.md) for every setting.
- [AGENTS.md](AGENTS.md) for the package map and the gate.
- Issues and releases: https://github.com/KaaS-team/factory

## Contributing and license

See [CONTRIBUTING.md](CONTRIBUTING.md) and [LICENSE](LICENSE). Built by [KaaS](https://kaas.team). Security: [SECURITY.md](SECURITY.md).
