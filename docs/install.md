# Install

Three ways to get the `factory` CLI. Brew and the script install a prebuilt binary from a GitHub release.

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

## Homebrew

```sh
brew install kaas-team/tap/factory
```

Homebrew installs the same release binary from the `KaaS-team/homebrew-tap` formula and handles
upgrades with `brew upgrade factory`.

## Go

```sh
go install github.com/KaaS-team/factory/cmd/factory@latest
```

This builds from source and needs Go 1.26 or newer. The binary lands in `$(go env GOPATH)/bin`.

## Windows

Download `factory_windows_amd64.zip` or `factory_windows_arm64.zip` from the release, check it
against `checksums.txt`, and put `factory.exe` on your `PATH`. The script and Homebrew do not cover
Windows, and `factory upgrade` does not replace a Windows binary.

## Container image and Helm chart

Each release pushes `ghcr.io/kaas-team/factory:<version>` (amd64 and arm64) and publishes the chart
in `deploy/helm/factory` at the same version:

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

## Releasing

`goreleaser` builds the archives for darwin, linux and windows on amd64 and arm64
(`factory_<os>_<arch>.tar.gz`, `.zip` on windows), the checksums file and the tap formula from
`.goreleaser.yaml`. The same workflow pushes the container image and publishes the Helm chart to the
`gh-pages` branch. `scripts/release.sh` holds the steps for cutting a release. The release workflow runs on a `v*` tag and needs the `HOMEBREW_TAP_DEPLOY_KEY` secret: the private half of a write deploy key on
`KaaS-team/homebrew-tap`. Without it the release still ships and the formula push is skipped.

The binary reports its build with `factory --version`: version, commit and date.

To try it without publishing: `goreleaser release --snapshot --clean`, then look in `dist/`.
