#!/bin/sh
# Lists changed root-package tests. Direct calls to changed helpers in the same
# file are followed; transitive calls and helpers shared from another file are
# intentionally not inferred.
set -eu

if [ "$#" -ne 1 ]; then
  echo "usage: scripts/changed-tests.sh <base-ref>" >&2
  exit 2
fi
base=$(git merge-base HEAD "$1")
root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
GO=${GO:-go}
exec "$GO" run "$root/scripts/changed-tests.go" "$base"
