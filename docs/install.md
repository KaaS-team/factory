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

The release does not publish a container image or a Helm chart yet. The chart source is in
`deploy/helm/factory`.

## Next

```sh
factory doctor
```

`factory first-run --dry-run` also needs the `auditor` binary on your `PATH`; `factory doctor` warns when it is missing, and the
error prints the install command.

## Releasing

`goreleaser` builds the archives for darwin, linux and windows on amd64 and arm64
(`factory_<os>_<arch>.tar.gz`, `.zip` on windows), the checksums file and the tap formula from
`.goreleaser.yaml`. The image and chart jobs are staged in `ci/release.yml` and run only once that file
replaces `.github/workflows/release.yml`. `scripts/release.sh` holds the steps for cutting a release. The release workflow runs on a `v*` tag and needs the `HOMEBREW_TAP_DEPLOY_KEY` secret: the private half of a write deploy key on
`KaaS-team/homebrew-tap`. Without it the release still ships and the formula push is skipped.

The binary reports its build with `factory --version`: version, commit and date.

To try it without publishing: `goreleaser release --snapshot --clean`, then look in `dist/`.
