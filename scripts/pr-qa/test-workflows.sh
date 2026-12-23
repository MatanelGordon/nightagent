#!/usr/bin/env bash
# Tests what the two QA workflows (docs/PR-QA.md) may hand out, by reading them:
#   scripts/pr-qa/test-workflows.sh
# pr-qa-report.yml never gives Codex a credential, because a command that Codex runs could read it from
# the CLI's /proc/PID/environ.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
report=$root/.github/workflows/pr-qa-report.yml
failures=0

pass() {
  echo "ok   $1"
}

fail() {
  echo "FAIL $1" >&2
  failures=$((failures + 1))
}

# none NAME PATTERN FILE checks that no line of FILE matches the extended regular expression, and
# prints the lines that do.
none() {
  local found
  if found=$(grep -nE -- "$2" "$3"); then
    fail "$1:"$'\n'"$found"
  else
    pass "$1"
  fi
}

none "pr-qa-report.yml gives Codex no credential" 'OPENAI_API_KEY|CODEX_API_KEY' "$report"
none "pr-qa-report.yml runs no Codex" '@openai/codex|--agent codex' "$report"

if [ "$failures" -gt 0 ]; then
  echo "test-workflows: $failures check(s) failed" >&2
  exit 1
fi
echo "test-workflows: all checks passed"
