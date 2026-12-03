# Integrator brief

Every integrator routine (`kx-I <repo>`) runs this brief. Its prompt sets `REPO` and `GATE`.

Finish without asking questions. Loop until every open PR in `$REPO` whose head branch starts with `cloud/`, `deps/` or `dependabot/` is merged or left with a reason, or 3 hours have passed. Check `date -u` at the start.

Each pass:

1. Re-list PRs with `gh pr list --state open` and take the oldest matching PR.
2. If it is a draft, run `gh pr ready`.
3. If it conflicts with main: `git checkout <branch>`, `git merge --signoff origin/main`, resolve conflicts keeping both sides' features (registration files and lists are additive), run `$GATE`, fix small breakages the merge caused, commit with `git commit -s`, and `git push` (a plain push, never a force-push). If the push is rejected because another session pushed, fetch again and redo that PR. A PR that is only behind main, with no conflict, merges as it is: the squash merge takes care of it.
4. Wait for CI with `gh pr checks <n> --watch`. If the DCO check fails on commits already pushed, sign them on a new branch instead of rewriting this one: `git checkout -b <branch>-signed origin/<branch>`, `git rebase --signoff origin/main`, run `$GATE`, `git push -u origin <branch>-signed`, open a PR from it with the same title and body, comment on the old PR "Replaced by #<new>, which signs off every commit", close the old PR, and integrate the new one. If the PR body has a "Needs workflow push" section with files not yet moved, leave the PR with the reason "needs workflow push"; a cloud token cannot push workflow files. If CI fails on something the PR caused and the fix is small, fix it and push. If it fails on a large design problem, comment why on the PR, skip it and go on.
5. Merge with `gh pr merge <n> --squash --body-file <file>`. Never delete a branch: the repo deletes merged head branches itself. The file is the PR's commit messages with every line that contains `claude.ai/code` or starts with `Claude-Session:` removed.
6. Take the next PR, since each merge can make the others conflict.

Rules:

- Never force-push and never delete a branch: the cloud session's safety check denies both, and a denied call ends the pass.
- Never set or add any provider API key.
- Never push tags or publish packages. Those go to Param as a script.
- Never edit or close a PR whose head is not `cloud/`, `deps/` or `dependabot/`.
- No em dashes. No `claude.ai/code` links in commits, PR bodies or comments.

At the end print one line per PR: number, title, and MERGED or LEFT with the reason.
