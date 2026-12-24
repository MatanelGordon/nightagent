#!/bin/sh
# Runs changed root-package tests repeatedly with one race-enabled binary.
set -eu

if [ "$#" -gt 1 ]; then
  echo "usage: scripts/test-changed.sh [base-ref]" >&2
  exit 2
fi
base=${1:-origin/main}
root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
GO=${GO:-go}
tests=$(GO="$GO" sh "$root/scripts/changed-tests.sh" "$base")
if [ -z "$tests" ]; then
  echo "no changed Go tests"
  exit 0
fi
if printf '%s\n' "$tests" | grep -Ev '^[A-Za-z0-9_]+$'; then
  echo "changed-tests returned an unsafe name" >&2
  exit 2
fi
pattern=$(printf '%s\n' "$tests" | paste -sd '|' -)
echo "running changed Go tests 20 times with the race detector: $(printf '%s' "$tests" | tr '\n' ' ')"
exec env CGO_ENABLED=1 GO="$GO" TEST_COMPILE_FLAGS=-race TEST_COUNT=20 \
  TEST_FILTER="^($pattern)$" sh "$root/scripts/test-parallel.sh"
