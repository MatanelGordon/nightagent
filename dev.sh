#!/bin/sh
# Runs a command in src/ of the extracted release, with the Go and the Node of
# the release first on the PATH and Go set to work without a network:
#   sh ./dev.sh go vet ./...
#   sh ./dev.sh gofmt -l .
#   sh ./dev.sh node --check web/app.js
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
mkdir -p "$tools"

unset GOROOT
export CGO_ENABLED=0 GOENV=off GOFLAGS='' GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
export GOOS=linux
export GOARCH=$("$go_bin" env GOHOSTARCH)
export GOCACHE="$PWD/build/go-cache"
export GOMODCACHE="$PWD/build/go-modcache"
# The Node of this host stays in use when the one of the release does not run here.
node=$release/bin/node-linux-$GOARCH
if "$node" --version >/dev/null 2>&1; then ln -sf "$node" "$tools/node"; else rm -f "$tools/node"; fi
PATH=$(dirname -- "$go_bin"):$tools:$PATH
export PATH
exec "$@"
