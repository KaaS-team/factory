# Install

Three ways to get the `factory` CLI. Brew and the script install a prebuilt binary from a GitHub release.
Each release has darwin and linux archives; windows archives and the `factory-ee` archives start with
the next release.

## Script

```sh
curl -fsSL https://raw.githubusercontent.com/KaaS-team/factory/main/install.sh | sh
```

The script detects your OS (macOS or Linux) and CPU (amd64 or arm64), downloads the archive and
`checksums.txt` from the latest release, checks the sha256, and copies `factory` to
`$HOME/.local/bin`. It never uses sudo. If the checksum does not match, it installs nothing.

| Variable | Effect |
|---|---|
| `FACTORY_VERSION` | Install a release tag such as `v9.0.0` instead of the latest. |
| `FACTORY_BIN_DIR` | Install somewhere other than `$HOME/.local/bin`. |
| `PREFIX` | Install to `$PREFIX/bin` when `FACTORY_BIN_DIR` is unset. `PREFIX=/usr/local` needs a user who can write there. |

The flags `--version <tag>`, `--dir <path>` and `--uninstall` (removes `<dir>/factory` and nothing
else) win over the variables; pass them after `sh -s --`. `factory` ignores these variables, so
leaving them exported is safe.

## Homebrew

```sh
brew install kaas-team/tap/factory
```

Homebrew installs the same release binary from the `KaaS-team/homebrew-tap` formula and handles
upgrades with `brew upgrade factory`.

## From source

```sh
git clone https://github.com/KaaS-team/factory && cd factory
go build -o factory ./cmd/factory
```

This needs Go 1.26 or newer. `go install ...@latest` does not work: the module path has no `/v9`
suffix, so the Go toolchain cannot resolve the v9 tags.

## Windows

From the next release, download `factory_windows_amd64.zip` or `factory_windows_arm64.zip`, check it
against `checksums.txt`, and put `factory.exe` on your `PATH`. The script and Homebrew do not cover
Windows, and `factory upgrade` does not replace a Windows binary.

## Container image and Helm chart

No release has published a container image or a Helm chart yet, and the next one will not either:
the image and chart jobs are staged in `ci/release.yml` and run only once that file replaces
`.github/workflows/release.yml`. From then on each release pushes `ghcr.io/kaas-team/factory:<version>`
and publishes the chart in `deploy/helm/factory`:

```sh
helm repo add factory https://kaas-team.github.io/factory
helm install factory factory/factory
```

## Notifications

Alerts are off until `notify.channels` lists a channel: `slack`, `telegram`, `discord`, `email`,
`webhook` or `pagerduty`. The other `notify.*` keys in [config.md](config.md) hold chat ids, SMTP
addresses and endpoints. Secrets come only from environment variables: `KAAS_SLACK_WEBHOOK_URL`,
`KAAS_TELEGRAM_BOT_TOKEN`, `KAAS_DISCORD_WEBHOOK_URL`, `KAAS_NOTIFY_WEBHOOK_URL` (signed with
`KAAS_NOTIFY_WEBHOOK_SECRET` when set), `KAAS_PAGERDUTY_ROUTING_KEY`, and `KAAS_SMTP_USER` with
`KAAS_SMTP_PASSWORD`. A listed channel whose variable is unset stops the command.

`factory run` and `factory serve` alert on a stalled ticket and on a ticket that failed three
times. `factory serve` also alerts when a ticket crosses 80% and 100% of its budget, and sends each
open merge approval that links a GitHub PR, pinned to the PR head SHA it reads with `GITHUB_TOKEN`.

With `slack` listed and `KAAS_SLACK_SIGNING_SECRET` and `KAAS_APPROVAL_TOKEN_KEY` set, the Slack
message carries Approve and Reject buttons. Point the Slack app's interactivity URL at
/intake/slack/actions on the serve listener. Only ids in `notify.approvers` (such as `slack:U123`)
may answer, and that key cannot be set from a repository file. An approval is refused when the PR
head moved after the request. `factory doctor` lists the configured channels.

Sensitive file alerts are not wired yet: the run loop does not hand its observations to the
notifier.

## Next

```sh
factory doctor
```

`factory first-run --dry-run` also needs the `auditor` binary on your `PATH`; `factory doctor` warns when it is missing, and the
error prints the install command.

## Trackers and dispatchers

`factory init --tracker` takes `github`, `linear`, `jira`, `gitlab` or `azure`. The `repo` key names
the project in that tracker, and the tracker reads its credentials from the environment, never
from a file:

| `tracker` | `repo` holds | Variables |
|---|---|---|
| `github` | `owner/name` | `GITHUB_TOKEN`, or `GITHUB_APP_PRIVATE_KEY` with the `github_app` keys; `GITHUB_API_URL` |
| `linear` | the team | `LINEAR_API_KEY`, `LINEAR_API_URL` |
| `jira` | the project | `JIRA_API_TOKEN`, `JIRA_URL` |
| `gitlab` | the project | `GITLAB_TOKEN`, `GITLAB_URL` |
| `azure` | the project | `AZURE_DEVOPS_TOKEN`, `AZURE_DEVOPS_ORG_URL` |
| `plane` | `<workspace>/<project id>` | `PLANE_API_KEY`, `PLANE_URL` |
| `asana` | the project gid | `ASANA_ACCESS_TOKEN` |
| `clickup` | the list id | `CLICKUP_API_TOKEN` |

`factory init --dispatcher` takes `local` (the default), `claude-cloud`, `fire` or `k8s`; `k8s` is
configured as in [k8s.md](k8s.md).

## Releasing

`goreleaser` builds the archives for darwin, linux and windows on amd64 and arm64
(`factory_<os>_<arch>.tar.gz`, `.zip` on windows), the checksums file and the tap formula from
`.goreleaser.yaml`, plus the same set as `factory-ee_<os>_<arch>` built with `-tags ee` and carrying
`ee/LICENSE`. `scripts/release.sh` holds the steps for cutting a release. The release workflow runs on a `v*` tag and needs the `HOMEBREW_TAP_DEPLOY_KEY` secret: the private half of a write deploy key on
`KaaS-team/homebrew-tap`. Without it the release still ships and the formula push is skipped.

The binary reports its build with `factory --version`: version, commit and date.

To try it without publishing: `goreleaser release --snapshot --clean`, then look in `dist/`.
