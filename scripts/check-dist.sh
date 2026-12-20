#!/bin/sh
set -eu
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
temp=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-check.XXXXXX")
trap 'rm -rf "$temp"' EXIT HUP INT TERM
unzip -q "dist/nightagent-$version.zip" -d "$temp"
cd "$temp"
if command -v sha256sum >/dev/null 2>&1; then sha256sum -c --quiet SHA256SUMS; else shasum -a 256 -c --quiet SHA256SUMS; fi
for arch in amd64:x86-64 arm64:aarch64; do
  file "bin/node-linux-${arch%:*}" | grep -q "ELF 64-bit.*${arch#*:}"
  test -x "bin/node-linux-${arch%:*}"
done
for arch in amd64 arm64; do
  for name in "bin/nightagent-linux-$arch" "testdata/bin/fake-claude-linux-$arch" "testdata/bin/fake-vllm-linux-$arch"; do
    file "$name" | grep -q 'statically linked'
    test -x "$name"
  done
done
printf '%s\n' 'Archive checksums, executable bits, static Linux binaries, and the Node programs verified.'
sh testdata/offline-check.sh
