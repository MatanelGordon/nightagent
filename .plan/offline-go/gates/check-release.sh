#!/bin/sh
set -eu
stage=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-toolchain-check.XXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
unzip -q "dist/nightagent-$version.zip" -d "$stage"
cd "$stage"
shasum -a 256 -c SHA256SUMS >/dev/null
for path in install-go.sh rebuild.sh src/vendor/modules.txt src/web/index.html; do
  test -f "$path"
done
for arch in amd64 arm64; do
  test -f "toolchain/go1.26.11.linux-$arch.tar.gz"
done
cmp toolchain/SHA256SUMS src/scripts/go-toolchains.sha256
cd toolchain
shasum -a 256 -c SHA256SUMS
