#!/bin/sh
set -eu

release=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
exec sh "$release/dev.sh" sh -eu -c '
  go build -mod=vendor -trimpath -buildvcs=false -o build/nightagent .
  printf "Rebuilt NightAgent at %s/build/nightagent\n" "$PWD"
  printf "Install it with: sudo sh %s/install.sh --program %s/build/nightagent\n" "$1" "$PWD"
' sh "$release"
