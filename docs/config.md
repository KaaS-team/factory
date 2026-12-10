# Config reference

Generated from `internal/config`. Do not edit by hand.

Layers, lowest to highest precedence: builtin, org, team, repo, env, flags.
Each key is a path in `.factory/factory.yaml` and the variable `FACTORY_<KEY>` with dots as underscores.
The flags layer has one key: `slots`, set by `factory run --slots`.
Keys under `models.` are open: any tier name takes a string. A session's model is the first of: `models.stage_<node>` for its workflow stage, its tier through `models.<tier>`, `models.kind_<label>` for a ticket label, then with `route_by_size` on `models.small`, `models.medium` or `models.large` for the ticket's size, else the built-in size default.
Keys under `shadow_modes.` are open: any workflow name takes `off`, `observe` or `on` (no entry is `on`). Observe records what the factory would do and makes no branch or pull request; off dispatches nothing. `factory run` refuses an `off` or `observe` entry that names no workflow in the repo. A layer below the org can only lower a mode (`off`, then `observe`, then `on`). The legacy `shadow: true` means observe for every workflow that is not off. Modes are matched on workflow names, which the repo chooses, so an org that must hold a repo back sets `shadow: true`.

| Key | Type | Default | Layer rule |
|---|---|---|---|
| `repo` | string | `""` | any layer may set it |
| `tracker` | string | `"github"` | any layer may set it |
| `brand_footer` | string | `""` | any layer may set it |
| `approval` | string | `"risk"` | any layer may set it |
| `dispatcher` | string | `"local"` | any layer may set it |
| `slots` | int | `6` | org value is a cap; lower layers may lower it, never raise it |
| `workflow` | string | `"feature-to-pr"` | any layer may set it |
| `agents` | list | `[claude]` | org value is an allow-list; lower layers may only remove entries |
| `packs` | list | `[]` | org value is an allow-list; lower layers may only remove entries |
| `budgets.node` | number | `5` | org value is a cap; lower layers may lower it, never raise it |
| `budgets.ticket` | number | `12` | org value is a cap; lower layers may lower it, never raise it |
| `budgets.team_day` | number | `100` | org value is a cap; lower layers may lower it, never raise it |
| `budgets.month` | number | `0` | org value is a cap; lower layers may lower it, never raise it |
| `merge_mode` | string | `"queue"` | any layer may set it |
| `batch_size` | int | `1` | org value is a cap; lower layers may lower it, never raise it |
| `stall_after` | duration | `20m0s` | any layer may set it |
| `models_allowed` | list | `[]` | org value is an allow-list; lower layers may only remove entries |
| `base` | string | `"main"` | any layer may set it |
| `poll_interval` | duration | `15s` | any layer may set it |
| `stage_timeout` | duration | `15m0s` | any layer may set it |
| `max_retries` | int | `3` | org value is a cap; lower layers may lower it, never raise it |
| `max_open_prs` | int | `3` | org value is a cap; lower layers may lower it, never raise it |
| `gates` | list | `[]` | any layer may set it |
| `protected_paths` | list | `[]` | any layer may set it |
| `risk_max` | risk | `"high"` | lower layers may pick a risk at or below the org's |
| `auto_merge` | bool | `false` | when the org sets false, lower layers cannot set true |
| `auto_merge_max_risk` | risk | `"low"` | lower layers may pick a risk at or below the org's |
| `requester_cannot_approve` | bool | `true` | when the org sets true, lower layers cannot set false |
| `shadow` | bool | `false` | when the org sets true the value is true; lower layers cannot turn it off |
| `sandbox` | bool | `true` | when the org sets true, lower layers cannot set false |
| `sandbox_runtime` | string | `""` | any layer may set it |
| `route_by_size` | bool | `false` | any layer may set it |
| `spec_approval` | bool | `false` | when the org sets true, lower layers cannot set false |
| `trust.min_role` | role | `"write"` | the org value is a floor; lower layers may only pick a role at or above it |
| `trust.allow` | list | `[]` | any layer may set it |
| `learn.sink_command` | string | `""` | org, team, env or flags only; a repo factory.yaml that sets it fails to load |
| `learn.sink_tool` | string | `""` | any layer may set it |
| `notify.channels` | list | `[]` | any layer may set it |
| `notify.approvers` | list | `[]` | org, team, env or flags only; a repo factory.yaml that sets it fails to load |
| `notify.telegram_chat_id` | string | `""` | any layer may set it |
| `notify.telegram_api` | string | `""` | any layer may set it |
| `notify.pagerduty_url` | string | `""` | any layer may set it |
| `notify.email_smtp` | string | `""` | any layer may set it |
| `notify.email_from` | string | `""` | any layer may set it |
| `notify.email_to` | list | `[]` | any layer may set it |
| `notify.sensitive` | list | `[]` | any layer may set it |
| `landing.mode` | string | `"off"` | any layer may set it |
| `landing.autopilot` | string | `"prod"` | any layer may set it |
| `landing.threshold` | number | `0.9` | any layer may set it |
| `landing.max_files` | int | `0` | any layer may set it |
| `landing.max_lines` | int | `0` | any layer may set it |
| `landing.denied` | list | `[]` | any layer may set it |
| `landing.max_batch` | int | `8` | any layer may set it |
| `landing.test_cmd` | string | `""` | org, team, env or flags only; a repo factory.yaml that sets it fails to load |
| `landing.land_cmd` | string | `""` | org, team, env or flags only; a repo factory.yaml that sets it fails to load |
| `landing.revert_watch` | bool | `false` | when the org sets false, lower layers cannot set true |
| `landing.watch_window` | duration | `1h0m0s` | any layer may set it |
| `landing.ci_cmd` | string | `""` | org, team, env or flags only; a repo factory.yaml that sets it fails to load |
| `landing.revert_cmd` | string | `""` | org, team, env or flags only; a repo factory.yaml that sets it fails to load |
| `egress.allow` | list | `[]` | org value is an allow-list; lower layers may only remove entries |
| `github_app.id` | int | `0` | any layer may set it |
| `github_app.installation_id` | int | `0` | any layer may set it |
| `github_app.key_file` | string | `""` | any layer may set it |
