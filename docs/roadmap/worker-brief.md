# Worker brief for roadmap cloud sessions

Every `kx-<id>` routine runs this brief. Its prompt gives REPO, ISSUE, ID, BRANCH and GATE. Work end to end without asking questions.

1. Read the ticket in full: `gh api repos/$REPO/issues/$ISSUE`. Read the repo's AGENTS.md or CLAUDE.md and the `.claude/rules/*` files that match what you touch. The ticket is the spec: build what it lists under Build, nothing more, and touch only the paths under Owns unless the code forces otherwise. If the ticket is wrong about the code (a line moved, a file is missing, a thing already exists), follow the code and say so in the PR body. If the ticket has an "Also changes" section, clone each listed repo with `gh repo clone`, use the same branch name, and open one PR per repo.
2. Branch `$BRANCH` from `origin/main`.
3. Done-gate, all required before you open the PR:
   - If `scripts/kaas/check-affected.py` exists, `python3 scripts/kaas/check-affected.py --base origin/main --run` passes with 0 errors and 0 warnings. Otherwise `$GATE` passes with 0 errors and 0 warnings.
   - Every Verify item in the ticket has a named test or a command you ran, with its output pasted in the PR body.
   - The revert check was done: revert the change, watch the named test fail, paste the failure output.
   - If a check cannot run in the cloud session (no Docker, no browser, no service), list it under "Not run here" with the exact command. Never claim it passed.
4. Commit with `git commit -s`: CI's DCO check rejects a commit without a `Signed-off-by` line. Commit messages end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
   - A cloud token cannot push files under `.github/workflows/`. Put each workflow file you add or change at `ci/pending-workflows/<name>.yml` instead, and list it in the PR body under "Needs workflow push" as `ci/pending-workflows/<name>.yml -> .github/workflows/<name>.yml`. A local session with the `workflow` scope moves it.
5. Push and open a PR into `main` titled `[$ID] <issue title without its [ID] prefix>`. The body has the sections "Built", "Left out" (and why), "Verify" (each item with its output) and "Not run here". It ends with `Closes #$ISSUE` and `🤖 Generated with [Claude Code](https://claude.com/claude-code)`. No claude.ai/code links anywhere. If the repo has `.github/pull_request_template.md`, the body also has every `##` section that template lists, each filled with real content (`not run` and why is fine; an empty or placeholder section is not). In factory, run `go run ./tools/prcheck body --file <body.md>` and open the PR only when it prints `check-pr-body: ok`.
6. To update the branch, merge `origin/main` into it. Never rebase, never force-push. Do not merge the PR; the `kx-I` integrator merges it.
7. Never print or commit a secret, and never set or add any provider API key (ANTHROPIC_*, OPENAI_* or any other). No operator detail (model names, hosts, tokens, stack traces) in customer-facing text. No em dashes in prose.
8. Tags, releases and package publishes wait for Param: write them as a script in the PR, never run them.
9. If `gh` GraphQL is blocked, open the PR with `gh api repos/$REPO/pulls -f title=... -f head=$BRANCH -f base=main -f body=...`. Run a gate longer than 10 minutes in the background and wait for it. Do not end the session until the PR is open or you have written exactly what blocks it.
