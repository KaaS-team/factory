# Landing with `factory merge`

`factory merge --changes <file>` runs one round of a speculative queue over the changes in a JSON
list (`id`, `branch`, `files`, `lines`, `confidence`, `ci`, `approved`). Each change is decided under
`landing.mode`, `landing.autopilot` and the hard limits `landing.max_files`, `landing.max_lines` and
`landing.denied`.

- `off`, the default, holds every change and runs no hook.
- `trial` tests each stacked prefix with `landing.test_cmd` (exit 0 is green), prints what would land
  and lands nothing.
- `confident` lands the longest green prefix with `landing.land_cmd` when each change's confidence
  reaches `landing.threshold`, and prints the change that turned the next prefix red as ejected.
  It files no fix ticket.

`landing.autopilot` is `prod` by default (green CI and a human approval), `stage` (green CI) or `dev`.
After a landing, the revert watch polls `landing.ci_cmd` for `landing.watch_window` and reverts a red
main with `landing.revert_cmd`. It runs only when `landing.revert_watch` is true; it is false by default.
The hook keys are org, team, env or flag settings only. Every flag matches a key in
[config.md](config.md).

## In `factory run`

A run's merge step is the same round over the tickets in the merge queue, so a run lands nothing in
`off`, lands nothing in `trial`, and lands through `landing.land_cmd` in `confident`; the tracker's
own merge queue does not land from a run. The round prints to stderr. Each ticket's branch, diff files
and checks come from its newest observed attempt. A run has no confidence score, so `confident`
lands only at `landing.threshold` 0, and no human approval, so autopilot `prod` waits. A run refuses
`landing.max_lines` outside `off`, because it does not count changed lines. In `confident`, a
rejected or ejected ticket goes to a human, and a ticket with no observed branch or diff files is
held, because its path and file limits cannot be checked. The round runs each time a ticket reaches
the merge queue, over every ticket still queued, so in `off` and `trial` held tickets are decided
again. The revert watch runs beside the loop, and `factory run` waits for it before it exits; a
second interrupt stops it.

The planner's pick step also orders tickets by folder: when two open tickets name an overlapping
backticked folder in their bodies, the older one starts first and the newer waits until it is done.
