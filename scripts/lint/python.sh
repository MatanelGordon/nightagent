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

# in_baseline PATH succeeds when the baseline excuses PATH for any rule.
in_baseline() {
  [ -f scripts/lint/baseline/python.tsv ] && awk -F'\t' -v p="$1" '$2 == p {found = 1} END {exit !found}' scripts/lint/baseline/python.tsv
}

# --fix rewrites the files the baseline does not already excuse.
if [ "$LINT_FIX" = 1 ]; then
  for file in "${files[@]}"; do
    if in_baseline "$file"; then continue; fi
    "$ruff" check --quiet --no-cache --fix "$file" || true
    "$ruff" format --quiet --no-cache "$file"
  done
fi

findings() {
  # concise format: path:line:col: CODE message
  "$ruff" check --no-cache --output-format=concise "${files[@]}" 2>&1 | sed -nE 's/^([^:]+):[0-9]+:[0-9]+: ([A-Z]+[0-9]+) (\[\*\] )?(.*)$/\1\t\2\t\4/p' || true
  "$ruff" format --check --no-cache "${files[@]}" 2>&1 | sed -nE 's/^Would reformat: (.*)$/\1\tformat\tnot formatted by ruff (make fmt)/p' || true
}

status=0
findings | lint_ratchet python || status=1
lint_report python "$status"
