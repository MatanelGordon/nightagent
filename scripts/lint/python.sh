#!/usr/bin/env bash
# Lints and formats Python with ruff (rules and style in ruff.toml).
#   scripts/lint/python.sh [--fix] [--all]
# See scripts/lint/lib.sh for the contract and the ratchet.
set -euo pipefail
# shellcheck source=scripts/lint/lib.sh
. "$(dirname "$0")/lib.sh"

RUFF_VERSION=0.11.0

case "$(lint_platform)" in
  linux_amd64) ruff_sum=ad61c55a3b361e4f451e90247d6ca6018c2563f41c5142c1f8388138bdac96b3 ruff_target=x86_64-unknown-linux-gnu ;;
  linux_arm64) ruff_sum=e4e69fe47ad319aeef0983e26e927907d7521214a7d72c79cf2e2b15316ecfa5 ruff_target=aarch64-unknown-linux-gnu ;;
  darwin_arm64) ruff_sum=09ea313f2aab3844432b46c6c5e3e066b26ae4953f4bac1e545176e5dea22306 ruff_target=aarch64-apple-darwin ;;
  *)
    echo "lint python: no pinned ruff for $(lint_platform); set LINT_USE_PATH=1" >&2
    exit 2
    ;;
esac

ruff=$(lint_fetch ruff "$RUFF_VERSION" \
  "https://github.com/astral-sh/ruff/releases/download/$RUFF_VERSION/ruff-$ruff_target.tar.gz" \
  "$ruff_sum" "ruff-$ruff_target/ruff")

files=()
while IFS= read -r file; do files+=("$file"); done < <(lint_files '\.py$')
if [ ${#files[@]} -eq 0 ]; then
  lint_report python 0
  exit 0
fi

# --fix rewrites the files the baseline does not already excuse, for any rule.
if [ "$LINT_FIX" = 1 ]; then
  for file in "${files[@]}"; do
    if lint_baselined python "$file"; then continue; fi
    "$ruff" check --quiet --no-cache --fix "$file" || true
    "$ruff" format --quiet --no-cache "$file"
  done
fi

# findings prints the problems of the files, or returns 2 when ruff could not run (see lint_run).
# ruff exits 1 when it found problems and 2 when it could not run, as with a ruff.toml it cannot read.
findings() {
  # concise format: path:line:col: CODE message, where a file it cannot parse has the code SyntaxError.
  lint_run python 's/^([^:]+):[0-9]+:[0-9]+: ([A-Z]+[0-9]+|SyntaxError):? (\[\*\] )?(.*)$/\1\t\2\t\4/p' 1 -- \
    "$ruff" check --no-cache --output-format=concise "${files[@]}" || return 2
  lint_run python 's/^Would reformat: (.*)$/\1\tformat\tnot formatted by ruff (make fmt)/p' 1 -- \
    "$ruff" format --check --no-cache "${files[@]}" || return 2
}

found=$(findings) || exit 2
status=0
printf '%s\n' "$found" | lint_ratchet python || status=1
lint_report python "$status"
