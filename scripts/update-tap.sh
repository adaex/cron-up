#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
tap=${1:?请提供 homebrew-tap 仓库的绝对路径}
[[ "$tap" == /* && -d "$tap/Formula" ]]
version=$(cat VERSION)
tag="v$version"
archive="cron-up_${tag}_darwin_arm64.tar.gz"
tmp=$(mktemp -d /tmp/cron-up-tap.XXXXXXXX)
trap 'rm -rf "$tmp"' EXIT
git verify-tag "$tag"
[[ "$(git rev-list -1 "$tag")" == "$(git rev-parse HEAD)" ]]
key=$(gpg --with-colons --fingerprint "$(git config user.signingkey)" | awk -F: '$1=="fpr" && !seen++ {print $10}')
[[ -n "$key" ]]
(
  cd "$tmp"
  gh release download "$tag" --repo adaex/cron-up --pattern "$archive" --pattern checksums.txt --pattern checksums.txt.asc
  gpg --verify --assert-signer "$key" checksums.txt.asc checksums.txt
  shasum -a 256 "$archive" | cmp - checksums.txt
)
sha=$(cut -d ' ' -f1 "$tmp/checksums.txt")
formula=Formula/cron-up.rb
[[ -z "$(git -C "$tap" status --porcelain -- "$formula")" ]]
cat > "$tap/$formula" <<RUBY
class CronUp < Formula
  desc "Warm up interactive Claude Code sessions for scheduled tasks"
  homepage "https://github.com/adaex/cron-up"
  url "https://github.com/adaex/cron-up/releases/download/$tag/$archive"
  version "$version"
  sha256 "$sha"
  license "MIT"

  depends_on arch: :arm64
  depends_on :macos

  def install
    bin.install "cron-up"
  end

  def caveats
    "After reviewing the scan roots, run cron-up install to enable the LaunchAgent."
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/cron-up version")
  end
end
RUBY
git -C "$tap" status --short -- "$formula"
