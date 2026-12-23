#!/usr/bin/env bash
# Tests what the two QA workflows (docs/PR-QA.md) may hand out, by reading them:
#   scripts/pr-qa/test-workflows.sh
# pr-qa.yml runs the pull request's own code, so it gets no token beyond reading the contents and no
# secret. pr-qa-report.yml never gives Codex a credential, because a command that Codex runs could read
# it from the CLI's /proc/PID/environ.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
first=$root/.github/workflows/pr-qa.yml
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

# only NAME PATTERN KEY FILE checks every "KEY:" of FILE: it holds a block, not a value on its line,
# and each line of the block, up to the next line that is indented no deeper than the key, matches
# the extended regular expression PATTERN.
only() {
  local found
  found=$(awk -v key="$3" -v want="$2" '
    $0 ~ "^ *" key ":" {
      depth = match($0, /[^ ]/) - 1
      value = $0
      sub("^ *" key ": *", "", value)
      if (value != "" && value !~ /^#/) print NR ": " $0
      inside = 1
      next
    }
    inside && $0 !~ /^ *(#.*)?$/ {
      if (match($0, /[^ ]/) - 1 <= depth) inside = 0
      else if ($0 !~ want) print NR ": " $0
    }' "$4")
  if [ -n "$found" ]; then fail "$1:"$'\n'"$found"; else pass "$1"; fi
}

none "pr-qa.yml hands no token or secret to the pull request's code" \
  'github\.token|secrets\.|GH_TOKEN|GITHUB_TOKEN' "$first"
only "pr-qa.yml may only read the contents" '^ *contents: read *(#.*)?$' permissions "$first"
none "pr-qa-report.yml gives Codex no credential" 'OPENAI_API_KEY|CODEX_API_KEY' "$report"
none "pr-qa-report.yml runs no Codex" '@openai/codex|--agent codex' "$report"

if [ "$failures" -gt 0 ]; then
  echo "test-workflows: $failures check(s) failed" >&2
  exit 1
fi
echo "test-workflows: all checks passed"
