#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
version=$(cat VERSION)
tag="v$version"
archive="cron-up_${tag}_darwin_arm64.tar.gz"
repo=adaex/cron-up
[[ "$version" =~ ^[0-9]+\.([1-9]|1[012])\.[1-9][0-9]*$ ]]
[[ "$(uname -sm)" == "Darwin arm64" ]]
[[ -z "$(git status --porcelain)" ]] || { echo "请先提交改动" >&2; exit 1; }
[[ "$(git rev-parse HEAD)" == "$(git rev-parse origin/main)" ]]
go vet ./...
go test -race ./...
tmp=$(mktemp -d /tmp/cron-up-release.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$tmp/cron-up" .
codesign --force --sign - --identifier local.cron-up "$tmp/cron-up"
codesign --verify --strict "$tmp/cron-up"
[[ "$("$tmp/cron-up" version)" == "cron-up $version" ]]
cp README.md LICENSE "$tmp/"
key=$(git config user.signingkey)
(
  cd "$tmp"
  COPYFILE_DISABLE=1 tar -czf "$archive" cron-up README.md LICENSE
  shasum -a 256 "$archive" > checksums.txt
  gpg --local-user "$key" --armor --detach-sign checksums.txt
  gpg --verify checksums.txt.asc checksums.txt
)
if ! git show-ref --verify --quiet "refs/tags/$tag"; then
  git tag -s "$tag" -m "发布 $version"
fi
git verify-tag "$tag"
[[ "$(git rev-list -1 "$tag")" == "$(git rev-parse HEAD)" ]]
git push origin "refs/tags/$tag"
gh release create "$tag" --repo "$repo" --verify-tag --title "$tag" \
  --notes "macOS Apple Silicon · brew install adaex/tap/cron-up" \
  "$tmp/$archive" "$tmp/checksums.txt" "$tmp/checksums.txt.asc"
