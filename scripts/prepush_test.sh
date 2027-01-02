#!/bin/sh
# Checks which steps scripts/prepush.sh chooses for the files of a change.
set -eu

root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
cd "$root"

wants() {
  steps=$1
  shift
  got=$(printf '%s\n' "$@" | bash scripts/prepush.sh --plan | paste -sd ' ' -)
  if [ "$got" != "$steps" ]; then
    echo "prepush for $*: got \"$got\", want \"$steps\"" >&2
    exit 1
  fi
}

wants 'lint' README.md docs/CONFIG.md docs/screenshots/logs.png
wants 'lint' remote/test-e2e.sh .github/workflows/lint.yml
wants 'lint-go lint go' queue.go
wants 'lint-go lint go' docs/EVENTS.md
wants 'lint-go lint go settings-page' config.go
wants 'web lint settings-page' web/src/app.css
wants 'lint-go web lint go settings-page' queue.go web/package-lock.json
wants 'lint e2e-list' scripts/e2e-shards.cjs
wants 'lint e2e-list' .github/workflows/tests.yml
if [ -n "$(bash scripts/prepush.sh --plan </dev/null)" ]; then
  echo "prepush found steps for a change of no files" >&2
  exit 1
fi
echo "prepush chooses its steps by the changed files"
