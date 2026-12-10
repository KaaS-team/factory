# KaaS Factory

Plans work into tickets and runs them on parallel coding-agent sessions, then lands them through a
merge queue. Go v9. The TypeScript line is deleted; tag `ts-final` holds it.

## Gate

`just check` is the gate: gofmt, vet, golangci-lint, `go test -race`, static build, ratchet, cidrift (reports drift between staged `ci/` workflows and `.github/workflows`; `factory doctor` shows it too), and the impact-map audit (`.agents/repo.json` `impact` must claim every tracked file and gate step). CI and the
pre-push hook run it. `./gate.sh` runs the same steps without `just`, except that it vets with both `GOOS=linux` and
`GOOS=darwin` where `just` runs plain `go vet`. `just fast` skips race and lint; run it
before every push. It must end with zero errors and zero warnings.

## Boundaries

- `internal/api` is the one contract. The CLI, TUI, MCP and dashboard reach the core only through
  `Control` and `Event`.
- A copied file starts with `// Ported from <repo>@<sha> <path>`, MIT or Apache-2.0 only, with a section in
  `THIRD_PARTY_NOTICES.md` (`internal/provenance` test).
- No provider key anywhere. Token counts, cost and model names stay out of PR bodies and customer views.
- Cloud sessions cannot push `.github/workflows/**`.

## Package map

| Path | Holds |
|---|---|
| `cmd/factory` | the `factory` CLI |
| `internal/api` | the contract and its ports |
| `internal/core` | the planner, loop and state |
| `internal/plan`, `internal/plancmd` | plan DAG and `factory plan` |
| `internal/mergeq` | the merge queue |
| `internal/dispatch` | session runners: `local`, `fire`, `routines`, `k8s`, `shadow`, `untrusted`, `broker` |
| `internal/tracker` | trackers: github, gitlab, azure, jira, linear |
| `internal/agent` | coding-agent capabilities and the ACP client |
| `internal/notify` | notifiers and chat approvals |
| `internal/admin` | the ee admin console |
| `internal/merge`, `internal/queue` | merge modes and the speculative batch round (not yet called by a command) |
| `internal/mcp` | the MCP server |
| `internal/dashboard`, `internal/tui` | the board views |
| `internal/config` | layered config |
| `internal/firstrun` | `factory first-run` |
| `internal/eval` | evals |
| `pkg/agentrun`, `pkg/sandbox`, `pkg/retry` | public packages |
| `ee` | enterprise code, its own licence |
| `ee/contract` | the Apache-2.0 enterprise contracts; see `docs/cloud/README.md` |
| `internal/cidrift` | the staged `ci/` vs `.github/workflows` comparison |
| `tools/ratchet`, `tools/cidrift`, `tools/gate`, `tools/prcheck`, `tools/doccheck`, `tools/reach`, `tools/mutation` | repo checks; `tools/mutation` proves the verify gate rejects each deliberate deviation |
| `packs`, `template`, `evals` | pack, skill and eval data |
| `docs` | guides; `docs/demo` holds demo output |

`tools/doccheck` fails when a backticked path in `README.md` or `AGENTS.md` does not exist.
