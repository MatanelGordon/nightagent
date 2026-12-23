#!/usr/bin/env bash
# Lints shell scripts with shellcheck and formats them with shfmt.
#   scripts/lint/shell.sh [--fix] [--all]
# See scripts/lint/lib.sh for the contract and the ratchet.
set -euo pipefail
# shellcheck source=scripts/lint/lib.sh
. "$(dirname "$0")/lib.sh"

SHELLCHECK_VERSION=0.10.0
SHFMT_VERSION=3.10.0
# The repo's indentation is two spaces; case branches are indented.
SHFMT_OPTS=(-i 2 -ci)

# A shell script is a *.sh file or a file whose first line is a shell shebang.
SHELL_SHEBANG='^#! ?(/usr/bin/env (ba)?sh|/bin/(ba)?sh)( |$)'
# .plan/** holds the gates of finished plans: history, not product. They are
# linted only with --all, where the baseline records what they contain.
PLAN_PATH='^\.plan/'

shell_files() {
  local file
  lint_files '.' | while IFS= read -r file; do
    if [ "$LINT_ALL" != 1 ] && [[ $file =~ $PLAN_PATH ]]; then continue; fi
    if [[ $file == *.sh ]] || head -c 128 "$file" | head -n 1 | grep -aEq -- "$SHELL_SHEBANG"; then
      printf '%s\n' "$file"
    fi
  done
}

case "$(lint_platform)" in
  linux_amd64)
    sc_sum=6c881ab0698e4e6ea235245f22832860544f17ba386442fe7e9d629f8cbedf87
    sc_os_arch=linux.x86_64
    shfmt_sum=1f57a384d59542f8fac5f503da1f3ea44242f46dff969569e80b524d64b71dbc
    shfmt_os_arch=linux_amd64
    ;;
  linux_arm64)
    sc_sum=324a7e89de8fa2aed0d0c28f3dab59cf84c6d74264022c00c22af665ed1a09bb
    sc_os_arch=linux.aarch64
    shfmt_sum=9d23013d56640e228732fd2a04a9ede0ab46bc2d764bf22a4a35fb1b14d707a8
    shfmt_os_arch=linux_arm64
    ;;
  darwin_arm64)
    sc_sum=bbd2f14826328eee7679da7221f2bc3afb011f6a928b848c80c321f6046ddf81
    sc_os_arch=darwin.aarch64
    shfmt_sum=86030533a823c0a7cd92dee0f74094e5b901c3277b43def6337d5e19e56fe553
    shfmt_os_arch=darwin_arm64
    ;;
  *)
    echo "lint shell: no pinned shellcheck for $(lint_platform); set LINT_USE_PATH=1" >&2
    exit 2
    ;;
esac

shellcheck=$(lint_fetch shellcheck "$SHELLCHECK_VERSION" \
  "https://github.com/koalaman/shellcheck/releases/download/v$SHELLCHECK_VERSION/shellcheck-v$SHELLCHECK_VERSION.$sc_os_arch.tar.xz" \
  "$sc_sum" "shellcheck-v$SHELLCHECK_VERSION/shellcheck")
shfmt=$(lint_fetch shfmt "$SHFMT_VERSION" \
  "https://github.com/mvdan/sh/releases/download/v$SHFMT_VERSION/shfmt_v${SHFMT_VERSION}_$shfmt_os_arch" \
  "$shfmt_sum")

files=()
while IFS= read -r file; do files+=("$file"); done < <(shell_files)
if [ ${#files[@]} -eq 0 ]; then
  lint_report shell 0
  exit 0
fi

# --fix formats the files the baseline does not already excuse.
if [ "$LINT_FIX" = 1 ]; then
  for file in "${files[@]}"; do
    if ! lint_baselined shell "$file" format; then "$shfmt" -w "${SHFMT_OPTS[@]}" "$file"; fi
  done
fi

# findings prints the problems of the files, or returns 2 when a checker could not run (see lint_run).
findings() {
  # gcc format of the checker: path:line:col: severity: message [SCnnnn]. It exits 1 when it found any.
  lint_run shell 's/^([^:]+):[0-9]+:[0-9]+: [a-z]+: (.*) \[(SC[0-9]+)\]$/\1\t\3\t\2/p' 1 -- \
    "$shellcheck" --format=gcc --external-sources "${files[@]}" || return 2
  # -l prints the path of each unformatted file and exits 0; any other status is an error.
  lint_run shell 's/^(.+)$/\1\tformat\tnot formatted by shfmt (make fmt)/p' 0 -- \
    "$shfmt" -l "${SHFMT_OPTS[@]}" "${files[@]}" || return 2
}

found=$(findings) || exit 2
status=0
printf '%s\n' "$found" | lint_ratchet shell || status=1
lint_report shell "$status"
