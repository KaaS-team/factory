# Workflows

A ticket runs a workflow: named steps, each with a step type, the label the ticket holds while the
step runs, and where it goes next. This page describes what the Go loader (`internal/graph`) and
`factory run` do today.

## Which workflow a ticket runs

A ticket whose `workflow` field is empty runs the default. The default is, in order: `WORKFLOW.md`
at the repo root, else `.factory/workflows/issue-to-pr.yml` (`.yaml`, `.md`), else the built-in
`issue-to-pr`: a `build` step, then a `verify` step in a fresh session, with a rejected verify going
back to build.

A ticket that names a workflow runs `.factory/workflows/<name>.yml`, `.yaml` or `.md` from the repo.
A name with no such file is an error for that ticket. There is no fallback to another copy.

Prompt variants of a workflow run side by side. Each file `.factory/workflows/<name>@<variant>.yml`,
`.yaml` or `.md` is one variant. When any exist, a ticket naming `<name>` (or the default,
`issue-to-pr`) runs one of them, and `<name>.yml` itself is not run. The variant is picked from
the ticket id, so a ticket keeps its variant across restarts and many tickets split about evenly.
When a ticket's PR lands, `factory run` writes its ledger line with the workflow, the variant and a
merged `pr` outcome. `factory metrics --workflow <name>` compares the variants by cost per accepted
outcome.

Workflows load when a ticket reaches its stage, not when `factory run` starts, so a file that does
not parse fails the ticket that uses it. `factory doctor` loads every file under
`.factory/workflows` and prints a failing `workflows` row naming the bad file; a repo without that
directory gets no row.

## What `factory run` runs

`factory run` runs agent steps only. A workflow with any `check`, `human`, `fanout` or `transform`
step, or with a `park` edge (which becomes a `human` step), fails at stage time with
`node <id> is a <kind> node; factory run runs agent nodes only`. The files under
`template/.factory/workflows/` are examples, not a fallback; `feature-to-pr`, `approved-plan-to-pr`
and `security-audit` park, so they do not run under `factory run`.

The run loop follows an edge with no `if:`. It evaluates no conditions, so every edge with an `if:`
counts as false. A step left with no edge for its outcome escalates the ticket to a person
(`workflow <name>: node <id> has no <outcome> edge`).

## Step keys

The loader accepts these keys on a step; any other key is a load error.

| key | meaning |
|---|---|
| `uses` | the step type. Agent steps: `triage`, `plan`, `build`, `verify`, `pr`, `import-plan`, `report`, `agent`. Others: `check`, `human`, `fanout`, `transform` |
| `label` | the `factory:*` label the ticket holds during the step; unique per workflow |
| `next` | a step id, or a list of edges |
| `reject` | where a failed step goes; required on a verify step |
| `revise` | where a revision request goes |
| `run`, `runtime` | a `check` step's command; only on a `check` step |
| `rules` | a `transform` step's rules file, a path inside the repo; required there |
| `tier` | `small` or `large`; only on an agent step |
| `budget` | a whole number of tokens above zero; only on an agent step |
| `skills` | a list of skill names; only on an agent step |
| `prompt` | the step's prompt text |
| `verify`, `fresh_session` | mark a step as a verify, or run it in a fresh session (a verify step always is). A finished verify step posts a `verify` marker: its result and each check run and commit status on the PR head (name and result); no PR means it lists no gates |
| `mcp`, `needs`, `approval`, `gates`, `after`, `credentials` | parsed and stored on the step |

An edge in a `next:` list takes `to`, `if`, `park`, `approve`, `revise` and `after`.

## What the loader refuses

An unknown key, an unknown step type, a duplicate label, an edge to a missing step, a `next:` loop
(only `reject`, `revise` and `approve` may point back), a step no edge reaches, edges after one with
no `if:`, a verify step without `reject`, a `check` step without `run`, and `tier`, `budget` or
`skills` on a step that is not an agent step.

## Example

```yaml
name: quick-fix
steps:
  build: { uses: build, label: factory:building, next: verify }
  verify: { uses: verify, label: factory:verifying, next: pr, reject: build }
  pr: { uses: pr, label: factory:in-review, revise: build }
```

Check a file before a ticket reaches it with `factory doctor`.
