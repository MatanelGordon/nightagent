#!/bin/sh
# Lists changed root-package tests. Identifier references from changed
# declarations are followed transitively across the package, up to 60 tests.
set -eu

if [ "$#" -ne 1 ]; then
  echo "usage: scripts/changed-tests.sh <base-ref>" >&2
  exit 2
fi
base=$(git merge-base HEAD "$1")
root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
GO=${GO:-go}
exec "$GO" run "$root/scripts/changed-tests.go" "$base"
