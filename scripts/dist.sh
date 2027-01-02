#!/bin/sh
set -eu

version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
[ -n "$version" ]
[ -s web/dist/index.html ] || { echo 'Missing web/dist. Run make ui before make dist.' >&2; exit 1; }

work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-dist.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM
production="$work/production"
development="$work/development"
mkdir -p dist "$production/bin" "$development"

archives=${NIGHTAGENT_GO_ARCHIVES:-build/toolchains}
if [ -z "${NIGHTAGENT_GO_ARCHIVES:-}" ] && [ -f ../toolchain/SHA256SUMS ]; then
  archives=../toolchain
fi
missing() { printf 'Missing %s. Run make toolchains on a connected release machine.\n' "$1" >&2; exit 1; }
verify() { if command -v sha256sum >/dev/null 2>&1; then sha256sum -c - >/dev/null; else shasum -a 256 -c - >/dev/null; fi; }

# Node runs JavaScript schedules in the production archive. The development
# archive also keeps the complete Node archives, because npm is needed there.
while read -r digest archive; do
  case "$archive" in *-x64.tar.gz) node=bin/node-linux-amd64 ;; *) node=bin/node-linux-arm64 ;; esac
  if [ -f "$archives/$archive" ]; then
    printf '%s  %s\n' "$digest" "$archives/$archive" | verify
    tar -xzOf "$archives/$archive" "${archive%.tar.gz}/bin/node" > "$production/$node"
    tar -xzOf "$archives/$archive" "${archive%.tar.gz}/LICENSE" > "$production/node-license.txt"
  elif [ "$archives" = ../toolchain ]; then
    cp "../$node" "$production/$node"
    cp ../LICENSES/node.txt "$production/node-license.txt"
  else
    missing "$archives/$archive"
  fi
  chmod 755 "$production/$node"
done < scripts/node.sha256

# Claude and vLLM come from the operator's network. Their test stand-ins stay
# as source in the development archive and are never shipped as programs.
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOAMD64=v1 "$GO" build -mod=vendor -trimpath -buildvcs=false -ldflags='-s -w' -o "$production/bin/nightagent-linux-$arch" .
done

cp install.sh uninstall.sh nightagent.example.yaml CHANGELOG.md "$production/"
cp -R templates themes claude examples docs systemd LICENSES "$production/"
mkdir "$production/remote"
cp remote/nightagent-ssh "$production/remote/"
mv "$production/node-license.txt" "$production/LICENSES/node.txt"

# Start the development archive with the exact runtime tree, then add only the
# files needed to change, test, and rebuild NightAgent without a network.
cp -R "$production/." "$development/"
cp install-go.sh rebuild.sh dev.sh test.sh "$development/"
mkdir -p "$development/testdata" "$development/src" "$development/toolchain"
cp -R testdata/sample-night testdata/offline-check.sh "$development/testdata/"
cp ./*.go go.mod go.sum Makefile install.sh install-go.sh rebuild.sh dev.sh test.sh uninstall.sh nightagent.example.yaml CHANGELOG.md "$development/src/"
cp -R vendor scripts templates themes systemd claude examples docs LICENSES testdata remote docker "$development/src/"
mkdir "$development/src/web"
tar -C web --exclude='./node_modules' --exclude='./coverage' -cf - . | tar -C "$development/src/web" -xf -

cp scripts/go-toolchains.sha256 "$development/toolchain/SHA256SUMS"
while read -r digest archive; do
  [ -f "$archives/$archive" ] || missing "$archives/$archive"
  cp "$archives/$archive" "$development/toolchain/$archive"
done < scripts/go-toolchains.sha256
( cd "$development/toolchain" && verify < SHA256SUMS )

cp scripts/node.sha256 "$development/toolchain/NODE-SHA256SUMS"
while read -r digest archive; do
  [ -f "$archives/$archive" ] || missing "$archives/$archive"
  cp "$archives/$archive" "$development/toolchain/$archive"
done < scripts/node.sha256
( cd "$development/toolchain" && verify < NODE-SHA256SUMS )

[ -d "$archives/npm-cache/_cacache" ] || missing "$archives/npm-cache"
cp -R "$archives/npm-cache" "$development/npm-cache"

archive() { # STAGE TARGET
  stage=$1 target=$2
  temporary="$work/${target##*/}"
  (
    cd "$stage"
    find . -type f | LC_ALL=C sort | while IFS= read -r path; do
      if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$path"
      else
        shasum -a 256 "$path"
      fi
    done > "$work/manifest"
    mv "$work/manifest" SHA256SUMS
    zip -q -r -n .gz "$temporary" .
  )
  mv -f "$temporary" "$target"
  printf '%s\n' "$target"
}

root=$(pwd)
archive "$production" "$root/dist/nightagent-$version.zip"
archive "$development" "$root/dist/nightagent-$version-dev.zip"
