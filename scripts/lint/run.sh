#!/usr/bin/env bash
# Runs every linter (or the ones named) and says which failed.
#   scripts/lint/run.sh [--fix] [--all] [tool ...]
# make lint, make lint-all and make fmt call it. See CONTRIBUTING.md.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd)
opts=()
tools=()
for arg in "$@"; do
  case "$arg" in --*) opts+=("$arg") ;; *) tools+=("$arg") ;; esac
done
if [ ${#tools[@]} -eq 0 ]; then
  for script in "$here"/*.sh; do
    name=$(basename "$script" .sh)
    case "$name" in lib | run | test) continue ;; esac
    tools+=("$name")
  done
fi
failed=()
for name in "${tools[@]}"; do
  if [ ! -f "$here/$name.sh" ]; then
    echo "lint: no linter called $name" >&2
    failed+=("$name")
    continue
  fi
  bash "$here/$name.sh" "${opts[@]+"${opts[@]}"}" || failed+=("$name")
done
if [ ${#failed[@]} -gt 0 ]; then
  echo "lint: failed: ${failed[*]}" >&2
  exit 1
fi
echo "lint: all clean (${tools[*]})"
