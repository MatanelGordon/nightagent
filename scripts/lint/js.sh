#!/usr/bin/env bash
# JavaScript, JSON, YAML, CSS and Markdown: ESLint (correctness), Prettier (format)
# and markdownlint (Markdown structure). The tools are pinned in tools/lint/package.json.
#   scripts/lint/js.sh [--fix] [--all]
# --fix runs Prettier on the files that are not in the baseline. See lib.sh for the rest.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=scripts/lint/lib.sh
source "$here/lib.sh"

tools="$LINT_ROOT/tools/lint"
bin="$tools/node_modules/.bin"

# Install the pinned tools when they are missing or older than the lock file.
if [ "${LINT_USE_PATH:-0}" != 1 ]; then
  if [ ! -d "$tools/node_modules" ] || [ "$tools/package-lock.json" -nt "$tools/node_modules/.package-lock.json" ]; then
    if ! command -v npm >/dev/null 2>&1; then
      echo "lint js: npm is not installed" >&2
      exit 2
    fi
    npm ci --prefix "$tools" --no-audit --no-fund --loglevel=error >&2 || {
      echo "lint js: npm ci failed" >&2
      exit 2
    }
    touch "$tools/node_modules/.package-lock.json"
  fi
else
  bin=$(dirname "$(command -v eslint || echo /usr/bin/eslint)")
fi

# lint_files fails when nothing matches, which is not an error here.
script_files=$(lint_files '\.(js|cjs|mjs)$' || true)
format_files=$(lint_files '\.(js|cjs|mjs|json|ya?ml|css|md)$' || true)
markdown_files=$(lint_files '\.md$' || true)

# Run a tool on a list of files (one per line) and keep its output in "$2".
# Tool exit codes mean findings, so only 2 and more are failures to run.
run_tool() {
  local out=$1 list=$2 status=0
  shift 2
  [ -n "$list" ] || {
    : >"$out"
    return 0
  }
  # shellcheck disable=SC2046
  "$@" $(printf '%s\n' "$list" | tr '\n' ' ') >"$out" 2>&1 || status=$?
  if [ "$status" -ge 2 ]; then
    cat "$out" >&2
    echo "lint js: $1 could not run" >&2
    exit 2
  fi
}

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if [ "$LINT_FIX" = 1 ] && [ -n "$format_files" ]; then
  fixable=""
  while IFS= read -r file; do
    lint_baselined js "$file" format || fixable="$fixable$file"$'\n'
  done <<<"$format_files"
  fixable=${fixable%$'\n'}
  if [ -n "$fixable" ]; then run_tool "$work/fix" "$fixable" "$bin/prettier" --write --log-level warn; fi
fi

# ESLint: JSON, turned into "path<TAB>eslint/rule<TAB>message" lines below.
run_tool "$work/eslint" "$script_files" "$bin/eslint" --format json --no-warn-ignored
# Prettier: one unformatted path per line.
run_tool "$work/prettier" "$format_files" "$bin/prettier" --list-different
# markdownlint: "path:line:col error MD001/name message".
run_tool "$work/markdown" "$markdown_files" "$bin/markdownlint-cli2" --no-globs

{
  if [ -s "$work/eslint" ]; then
    # A message with no rule name is a parse error.
    node -e '
      const root = process.argv[1] + "/";
      for (const file of JSON.parse(require("fs").readFileSync(process.argv[2], "utf8"))) {
        for (const m of file.messages) {
          const text = m.message.replace(/\s+/g, " ");
          console.log(file.filePath.replace(root, "") + "\teslint/" + (m.ruleId || "parse") + "\t" + text);
        }
      }' "$LINT_ROOT" "$work/eslint"
  fi
  sed -E '/^$/d; s#^(.*)$#\1\tformat\tnot formatted by Prettier (run make fmt)#' "$work/prettier"
  sed -nE 's#^([^:]+):[0-9]+(:[0-9]+)? (error|warning) (MD[0-9]+)/([^ ]+) (.*)$#\1\tmarkdownlint/\4\t\6#p' "$work/markdown"
} | LC_ALL=C sort -u >"$work/findings"

status=0
lint_ratchet js <"$work/findings" >&2 || status=1
lint_report js "$status"
