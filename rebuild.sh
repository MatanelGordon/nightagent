#!/bin/sh
set -eu

release=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
exec sh "$release/dev.sh" sh -eu -c '
  npm --prefix web ci --offline
  npm --prefix web run build
  go build -mod=vendor -trimpath -buildvcs=false -o build/nightagent .
  printf "Rebuilt the UI and NightAgent at %s/build/nightagent\n" "$PWD"
  printf "Install it with install.sh --program \"%s/build/nightagent\" and the options of your first installation, then restart the service.\n" "$PWD"
'
