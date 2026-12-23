#!/usr/bin/env bash
# Lints Dockerfiles with hadolint (rules in .hadolint.yaml).
#   scripts/lint/docker.sh [--all]
# hadolint has no formatter, so --fix changes nothing here.
set -euo pipefail
# shellcheck source=scripts/lint/lib.sh
. "$(dirname "$0")/lib.sh"

HADOLINT_VERSION=2.12.0

# hadolint publishes no Apple-silicon build; the x86-64 one runs under Rosetta.
case "$(lint_platform)" in
  linux_amd64) hl_sum=56de6d5e5ec427e17b74fa48d51271c7fc0d61244bf5c90e828aab8362d55010 hl_name=Linux-x86_64 ;;
  linux_arm64) hl_sum=5798551bf19f33951881f15eb238f90aef023f11e7ec7e9f4c37961cb87c5df6 hl_name=Linux-arm64 ;;
  darwin_arm64 | darwin_amd64) hl_sum=2a5b7afcab91645c39a7cebefcd835b865f7488e69be24567f433dfc3d41cd27 hl_name=Darwin-x86_64 ;;
  *)
    echo "lint docker: no pinned hadolint for $(lint_platform); set LINT_USE_PATH=1" >&2
    exit 2
    ;;
esac

hadolint=$(lint_fetch hadolint "$HADOLINT_VERSION" \
  "https://github.com/hadolint/hadolint/releases/download/v$HADOLINT_VERSION/hadolint-$hl_name" \
  "$hl_sum")

files=()
while IFS= read -r file; do files+=("$file"); done < <(lint_files '(^|/)(Dockerfile(\.[^/]*)?|[^/]*\.Dockerfile)$')
if [ ${#files[@]} -eq 0 ]; then
  lint_report docker 0
  exit 0
fi

findings() {
  # tty format without colour: path:line RULE severity: message
  "$hadolint" --config .hadolint.yaml --no-color "${files[@]}" 2>&1 | sed -nE 's/^([^:]+):[0-9]+ ([A-Z]+[0-9]+) [a-z]+: (.*)$/\1\t\2\t\3/p' || true
}

status=0
findings | lint_ratchet docker || status=1
lint_report docker "$status"
