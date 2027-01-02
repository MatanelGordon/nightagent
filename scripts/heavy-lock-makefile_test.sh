#!/usr/bin/env bash
# Checks that the Makefile takes the lock of scripts/heavy-lock.sh wherever it should:
# every recipe line starts with $(HEAVY), or is in the list of light ones below. So a new
# target that builds or tests cannot forget the lock. Then it runs two small targets for
# real, with a lock folder of its own. `make test-heavy-lock` calls it.
# The single quotes keep $ for make and for the shell of the command.
# shellcheck disable=SC2016
set -euo pipefail

root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
cd "$root"
unset NIGHTAGENT_LOCK_DISABLE NIGHTAGENT_LOCK_HELD NIGHTAGENT_LOCK_COMMAND NIGHTAGENT_LOCK_MAX_WAIT NIGHTAGENT_JOBS
# make test-heavy-lock hands its own flags and variables to the makes below.
unset MAKEFLAGS MFLAGS MAKELEVEL CMD
work=$(mktemp -d "${TMPDIR:-/tmp}/heavy lock make.XXXXXX")
trap 'rm -rf "$work"' EXIT
export NIGHTAGENT_LOCK_DIR="$work/lock folder"
failures=0

check() { # check NAME GOT WANT
  if [ "$2" = "$3" ]; then
    echo "ok   $1"
  else
    printf 'FAIL %s\n  got:  %s\n  want: %s\n' "$1" "$2" "$3" >&2
    failures=$((failures + 1))
  fi
}

# Recipe lines without the lock, as "target: start of the line", and why.
light() {
  cat <<'LIGHT'
heavy: test -n
node-check: version=
web/dist/index.html: $(MAKE) --no-print-directory ui
ui-check: set -eu; total=0;
test-node-version-message: set -eu; output=
build: mkdir -p build
fixtures: mkdir -p build
test-heavy-lock: bash scripts/heavy-lock
hooks: git config core.hooksPath
LIGHT
}

# recipes prints "target: command" for each recipe line, with continued lines joined and
# without the @ that hides a command.
recipes() {
  awk '
    /^\t/ {
      line = substr($0, 2)
      if (!more) { command = ""; sub(/^[@+-]+/, "", line) }
      sub(/^[ \t]+/, "", line)
      more = sub(/[ \t]*\\$/, "", line)
      command = command (command == "" ? "" : " ") line
      if (!more) print target ": " command
      next
    }
    /^[A-Za-z0-9_.\/ -]+:([^=]|$)/ { target = $0; sub(/:.*/, "", target) }
  ' "$1"
}

# unlocked FILE prints the recipe lines that neither take the lock nor are light.
unlocked() {
  local line start found
  recipes "$1" | while IFS= read -r line; do
    case "${line#*: }" in '$(HEAVY) '*) continue ;; esac
    found=
    while IFS= read -r start; do
      case "$line" in "$start"*) found=1 ;; esac
    done < <(light)
    if [ -z "$found" ]; then printf '%s\n' "$line"; fi
  done
}

check "every recipe takes the lock or is light" "$(unlocked Makefile)" ""
# The check itself finds a line that forgot the lock.
printf 'heavy-one:\n\t$(HEAVY) go build .\n\t@go test \\\n\t\t./...\n' >"$work/Makefile"
check "a recipe without the lock is found" "$(unlocked "$work/Makefile")" 'heavy-one: go test ./...'

status=0
# The quotes and the $ have to reach the shell of the command as they were written.
out=$(make --no-print-directory heavy CMD='echo "a  b" $((1 + 1)); sed -n 1p "$NIGHTAGENT_LOCK_DIR/heavy.lock"; exit 7' 2>"$work/err") || status=$?
branch=$(git symbolic-ref --short -q HEAD || git rev-parse --short HEAD 2>/dev/null || basename "$root")
check "make heavy runs its command under the lock of this branch" "$out" "a  b 2
$branch"
check "make heavy fails when its command fails" "$([ "$status" -ne 0 ] && echo failed)" failed
check "the lock is free afterwards" "$(ls "$NIGHTAGENT_LOCK_DIR")" ""

out=$(NIGHTAGENT_LOCK_MAX_WAIT=5 make --no-print-directory heavy CMD='make --no-print-directory heavy CMD="echo inner"' 2>"$work/err") || cat "$work/err" >&2
check "a target inside a target does not wait for itself" "$out" inner

if make --no-print-directory heavy >"$work/out" 2>&1; then status=0; else status=1; fi
check "make heavy without a command says what is missing" "$status $(grep -c 'Name the command' "$work/out")" "1 1"

if [ "$failures" -gt 0 ]; then
  echo "heavy-lock-makefile: $failures check(s) failed" >&2
  exit 1
fi
echo "heavy-lock-makefile: all checks passed"
