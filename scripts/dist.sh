#!/bin/sh
set -eu
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
[ -n "$version" ]
stage=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-dist.XXXXXX")
trap 'rm -rf "$stage"' EXIT HUP INT TERM
mkdir -p dist "$stage/bin" "$stage/testdata/bin" "$stage/src" "$stage/toolchain"
archives=${NIGHTAGENT_GO_ARCHIVES:-build/toolchains}
if [ -z "${NIGHTAGENT_GO_ARCHIVES:-}" ] && [ -f ../toolchain/SHA256SUMS ]; then
  archives=../toolchain
fi
cp scripts/go-toolchains.sha256 "$stage/toolchain/SHA256SUMS"
while read -r digest archive; do
  if [ ! -f "$archives/$archive" ]; then
    printf 'Missing %s. Run make toolchains on a connected release machine.\n' "$archives/$archive" >&2
    exit 1
  fi
  cp "$archives/$archive" "$stage/toolchain/$archive"
done < scripts/go-toolchains.sha256
(
  cd "$stage/toolchain"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c SHA256SUMS >/dev/null
  else
    shasum -a 256 -c SHA256SUMS >/dev/null
  fi
)
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOAMD64=v1 "$GO" build -mod=vendor -trimpath -buildvcs=false -ldflags='-s -w' -o "$stage/bin/nightagent-linux-$arch" .
  for fake in fake-claude fake-vllm; do
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOAMD64=v1 "$GO" build -mod=vendor -trimpath -buildvcs=false -ldflags='-s -w' -o "$stage/testdata/bin/$fake-linux-$arch" "./testdata/$fake"
  done
done
cp install.sh install-go.sh rebuild.sh uninstall.sh nightagent.example.yaml CHANGELOG.md "$stage/"
cp -R templates claude examples docs systemd LICENSES "$stage/"
cp -R testdata/fake-claude testdata/fake-vllm testdata/sample-night testdata/offline-check.sh "$stage/testdata/"
cp ./*.go go.mod go.sum Makefile install.sh install-go.sh rebuild.sh uninstall.sh nightagent.example.yaml CHANGELOG.md "$stage/src/"
cp -R web vendor scripts templates systemd claude examples docs LICENSES testdata "$stage/src/"
root=$(pwd)
target="$root/dist/nightagent-$version.zip"
(
  cd "$stage"
  find . -type f | LC_ALL=C sort | while IFS= read -r path; do
    if command -v sha256sum >/dev/null 2>&1; then
      sha256sum "$path"
    else
      shasum -a 256 "$path"
    fi
  done > "$stage.manifest"
  mv "$stage.manifest" SHA256SUMS
  zip -q -r -n .gz "$stage.zip" .
)
mv -f "$stage.zip" "$target"
printf '%s\n' "$target"
