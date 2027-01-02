#!/usr/bin/env bash
# Lint (lock): the switches of the lock for heavy jobs (scripts/heavy-lock.sh) stand only
# where they belong. A switch in a script or a settings file would turn the lock off for
# everybody, and nobody would notice until a machine is overloaded again.
#   scripts/lint/lock.sh [--all]
# It reads every file each time: it takes no time, and one wrong line is enough.
# See scripts/lint/lib.sh for the contract.
# shellcheck source=scripts/lint/lib.sh
. "$(dirname "$0")/lib.sh"

# The off switch: pipelines, the image and release builds, the lock itself, and the documents.
OFF='NIGHTAGENT_LOCK_DISABLE'
OFF_ALLOWED='^(\.github/(workflows|actions)/.*|Dockerfile|dev\.sh|scripts/heavy-lock.*|scripts/lint/(lock|test)\.sh|docs/.*\.md|(AGENTS|CLAUDE|CONTRIBUTING|README|CHANGELOG)\.md)$'
# What the lock hands to its own jobs and tests. Setting one of them goes around the lock too.
INNER='NIGHTAGENT_LOCK_(HELD|TEST_TIMES)'
INNER_ALLOWED='^(scripts/heavy-lock.*|scripts/lint/(lock|test)\.sh|docs/.*\.md|(AGENTS|CLAUDE|CONTRIBUTING|CHANGELOG)\.md)$'

status=0

# outside REGEX ALLOWED fails on each file that matches REGEX and whose path ALLOWED does not match.
outside() {
  local files file
  # git grep exits 1 when nothing matches, and above 1 when it could not look.
  files=$(git grep --untracked -lIE -e "$1" -- . ':!vendor' ':!web/vendor') || [ $? -eq 1 ] || exit 2
  while IFS= read -r file; do
    if [ -z "$file" ] || [[ $file =~ $2 ]]; then continue; fi
    echo "$file: $1 does not belong here (CONTRIBUTING.md, One heavy job at a time)" >&2
    status=1
  done <<<"$files"
}
outside "$OFF" "$OFF_ALLOWED"
outside "$INNER" "$INNER_ALLOWED"

# A pipeline has its machine for itself: waiting, and half of the CPUs, would only make it slow.
for file in .github/workflows/*.yml; do
  [ -f "$file" ] || continue
  if ! grep -qE "^  $OFF: '1'\$" "$file"; then
    echo "$file: set $OFF: '1' in env: at the top of the workflow" >&2
    status=1
  fi
done

lint_report lock "$status"
