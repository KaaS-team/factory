#!/usr/bin/env bash
# Cut a factory release. Param runs this by hand; no session or workflow runs it.
#   scripts/release.sh v9.1.0
# It checks the tree, builds a snapshot, and only pushes the tag after you type the version back.
# The tag starts .github/workflows/release.yml: binaries (darwin, linux, windows), the brew formula,
# ghcr.io/kaas-team/factory:<version> and the Helm chart on gh-pages.
set -euo pipefail

tag="${1:?usage: scripts/release.sh vX.Y.Z}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || { echo "not a vX.Y.Z tag: $tag" >&2; exit 1; }
cd "$(git rev-parse --show-toplevel)"

# 1. The tree is main, clean and level with origin.
git fetch origin main --tags
[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || { echo "check out main first" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "the tree has changes" >&2; exit 1; }
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || { echo "main is not origin/main" >&2; exit 1; }
! git rev-parse -q --verify "refs/tags/$tag" >/dev/null || { echo "$tag exists" >&2; exit 1; }

# 2. The live workflow is the staged one. A cloud session cannot push .github/workflows, so copy
#    ci/release.yml over in a local commit with the workflow scope before the first tag.
go run ./tools/cidrift -strict

# 3. One-time setup, checked here and done by hand when missing:
#    - a gh-pages branch:   git switch --orphan gh-pages && git commit --allow-empty -m "helm repo" \
#                           && git push origin gh-pages && git switch main
#    - Settings > Pages:    deploy from the gh-pages branch, root folder.
#    - after the first push, ghcr.io/kaas-team/factory: Package settings > visibility, if it should be public.
git ls-remote --exit-code origin refs/heads/gh-pages >/dev/null || { echo "create the gh-pages branch first (step 3)" >&2; exit 1; }

# 4. The gate and a snapshot of everything the tag will publish.
just check
goreleaser build --snapshot --clean
ls dist | grep -q windows || { echo "the snapshot built no windows binary" >&2; exit 1; }
helm lint deploy/helm/factory

# 5. The tag. Nothing above published anything.
read -r -p "Type $tag to push the tag: " again
[ "$again" = "$tag" ] || { echo "not pushed" >&2; exit 1; }
git tag -a "$tag" -m "$tag"
git push origin "refs/tags/$tag"

# 6. After the release workflow finishes:
#    docker pull ghcr.io/kaas-team/factory:${tag#v}
#    helm repo add factory https://kaas-team.github.io/factory && helm repo update && helm search repo factory
echo "pushed $tag; watch the release workflow, then run the checks in step 6"
