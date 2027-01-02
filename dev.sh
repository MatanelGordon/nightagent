#!/bin/sh
# Runs a command in src/ of the extracted release, with the Go and the Node of
# the release first on the PATH and Go and npm set to work without a network:
#   sh ./dev.sh go vet ./...
#   sh ./dev.sh gofmt -l .
#   sh ./dev.sh npm --prefix web run check
# test.sh and rebuild.sh run through it.
set -eu

release=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
if [ "$#" -eq 0 ]; then
  printf 'Usage: %s COMMAND [ARGUMENT...]\n' "$0" >&2
  exit 2
fi
go_bin=$(sh "$release/install-go.sh" "$release/toolchain/installed")
cd "$release/src"
tools=$PWD/build/tools
mkdir -p "$tools" build/tmp

unset GOROOT
# An extracted release has no other sessions to wait for (src/scripts/heavy-lock.sh).
export NIGHTAGENT_LOCK_DISABLE=1
export CGO_ENABLED=0 GOENV=off GOFLAGS='' GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
export GOOS=linux
export GOARCH=$("$go_bin" env GOHOSTARCH)
export GOCACHE="$PWD/build/go-cache"
export GOMODCACHE="$PWD/build/go-modcache"
# Test programs and the scripts of tests run from here, also where /tmp is mounted noexec.
export GOTMPDIR="$PWD/build/tmp" TMPDIR="$PWD/build/tmp"
# The complete Node archive supplies both node and npm. It is installed beside
# the Go toolchain once, after its upstream checksum has been verified.
case "$GOARCH" in amd64) node_arch=x64 ;; arm64) node_arch=arm64 ;; *)
  echo "No Node archive for $GOARCH." >&2
  exit 1
  ;;
esac
entry=$(awk -v suffix="-linux-$node_arch.tar.gz" '
  NF == 2 && substr($2, length($2) - length(suffix) + 1) == suffix { print }
' "$release/toolchain/NODE-SHA256SUMS")
[ -n "$entry" ] || {
  printf 'No Node toolchain was bundled for %s.\n' "$GOARCH" >&2
  exit 1
}
node_archive=${entry##* }
node_folder=${node_archive%.tar.gz}
node_parent=$release/toolchain/installed-node
node_root=$node_parent/$node_folder
node=$node_root/bin/node
(
  cd "$release/toolchain"
  printf '%s\n' "$entry" | sha256sum --check --status -
) || {
  printf 'Node archive checksum verification failed for %s.\n' "$node_archive" >&2
  exit 1
}
if [ ! -x "$node" ]; then
  [ ! -e "$node_root" ] || {
    printf 'Node installation target is incomplete: %s\n' "$node_root" >&2
    exit 1
  }
  mkdir -p "$node_parent"
  staging=$(mktemp -d "$node_parent/.node-install.XXXXXX")
  trap 'rm -rf "$staging"' EXIT HUP INT TERM
  tar -xzf "$release/toolchain/$node_archive" -C "$staging"
  mv "$staging/$node_folder" "$node_root"
fi
expected=v$(printf '%s' "$node_folder" | sed 's/^node-v\([^-]*\)-.*/\1/')
[ "$("$node" --version)" = "$expected" ] || {
  printf 'The bundled Node did not report %s.\n' "$expected" >&2
  exit 1
}
ln -sf "$node" "$tools/node"

export NPM_CONFIG_CACHE="$release/npm-cache"
export NPM_CONFIG_AUDIT=false NPM_CONFIG_FUND=false NPM_CONFIG_OFFLINE=true NPM_CONFIG_UPDATE_NOTIFIER=false
PATH=$(dirname -- "$go_bin"):$node_root/bin:$tools:$PATH
export PATH
exec "$@"
