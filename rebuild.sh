#!/bin/sh
set -eu

release=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
go_bin=$(sh "$release/install-go.sh" "$release/toolchain/installed")
cd "$release/src"
mkdir -p build

unset GOROOT
export CGO_ENABLED=0 GOENV=off GOFLAGS='' GOWORK=off GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local
export GOOS=linux
export GOARCH=$("$go_bin" env GOHOSTARCH)
export GOCACHE="$PWD/build/go-cache"
export GOMODCACHE="$PWD/build/go-modcache"
"$go_bin" build -mod=vendor -trimpath -buildvcs=false -o build/nightagent .
printf 'Rebuilt NightAgent at %s/build/nightagent\n' "$PWD"
