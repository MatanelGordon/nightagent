#!/bin/sh
# Runs the checks of make test on src/ of the extracted release, without a
# network and without Make: the Go tests against the fake Claude and the fake
# vLLM, and the UI checks, tests and build. Test names run only the Go tests
# that begin with them, as make test-only does; the UI checks still run:
#   sh ./test.sh TestNight TestEventLog
set -eu

release=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
exec sh "$release/dev.sh" sh -eu -c '
  npm --prefix web ci --offline
  npm --prefix web run check
  npm --prefix web test
  npm --prefix web run build
  for fake in fake-claude fake-vllm; do
    go build -mod=vendor -trimpath -o "build/$fake" "./testdata/$fake"
  done
  if [ "$#" -gt 0 ]; then
    GO=go exec sh scripts/run-tests.sh "$@"
  fi
  go test -mod=vendor -count=1 ./...
  for file in web/*.js scripts/*.cjs; do node --check "$file"; done
  echo "The UI checks and build, Go tests, and syntax check of the JavaScript passed."
' sh "$@"
