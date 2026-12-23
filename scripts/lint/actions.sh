#!/usr/bin/env bash
# Lints GitHub Actions workflows with actionlint, which also runs shellcheck on
# their run: steps when it finds shellcheck on PATH.
#   scripts/lint/actions.sh [--all]
# actionlint has no formatter, so --fix changes nothing here.
set -euo pipefail
# shellcheck source=scripts/lint/lib.sh
. "$(dirname "$0")/lib.sh"

ACTIONLINT_VERSION=1.7.7
# The same pin as shell.sh, so the run: steps are checked like any script.
SHELLCHECK_VERSION=0.10.0

case "$(lint_platform)" in
  linux_amd64)
    al_sum=023070a287cd8cccd71515fedc843f1985bf96c436b7effaecce67290e7e0757 al_os_arch=linux_amd64
    sc_sum=6c881ab0698e4e6ea235245f22832860544f17ba386442fe7e9d629f8cbedf87 sc_os_arch=linux.x86_64
    ;;
  linux_arm64)
    al_sum=401942f9c24ed71e4fe71b76c7d638f66d8633575c4016efd2977ce7c28317d0 al_os_arch=linux_arm64
    sc_sum=324a7e89de8fa2aed0d0c28f3dab59cf84c6d74264022c00c22af665ed1a09bb sc_os_arch=linux.aarch64
    ;;
  darwin_arm64)
    al_sum=2693315b9093aeacb4ebd91a993fea54fc215057bf0da2659056b4bc033873db al_os_arch=darwin_arm64
    sc_sum=bbd2f14826328eee7679da7221f2bc3afb011f6a928b848c80c321f6046ddf81 sc_os_arch=darwin.aarch64
    ;;
  *)
    echo "lint actions: no pinned actionlint for $(lint_platform); set LINT_USE_PATH=1" >&2
    exit 2
    ;;
esac

actionlint=$(lint_fetch actionlint "$ACTIONLINT_VERSION" \
  "https://github.com/rhysd/actionlint/releases/download/v$ACTIONLINT_VERSION/actionlint_${ACTIONLINT_VERSION}_$al_os_arch.tar.gz" \
  "$al_sum")
shellcheck=$(lint_fetch shellcheck "$SHELLCHECK_VERSION" \
  "https://github.com/koalaman/shellcheck/releases/download/v$SHELLCHECK_VERSION/shellcheck-v$SHELLCHECK_VERSION.$sc_os_arch.tar.xz" \
  "$sc_sum" "shellcheck-v$SHELLCHECK_VERSION/shellcheck")
PATH="$(dirname "$shellcheck"):$PATH"

files=()
while IFS= read -r file; do files+=("$file"); done < <(lint_files '^\.github/workflows/[^/]+\.ya?ml$')
if [ ${#files[@]} -eq 0 ]; then
  lint_report actions 0
  exit 0
fi

# findings prints the problems of the files, or returns 2 when actionlint could not run (see lint_run).
# actionlint exits 1 when it found problems, 2 on a bad option and 3 on a fatal error, such as a
# .github/actionlint.yaml it cannot parse.
findings() {
  # message ends in [rule]; the rule is "syntax-check", "expression", "shellcheck" and so on.
  lint_run actions 's/^([^:]+):[0-9]+:[0-9]+: (.*) \[([a-z0-9-]+)\]$/\1\t\3\t\2/p' 1 -- \
    "$actionlint" -oneline -no-color "${files[@]}" || return 2
}

found=$(findings) || exit 2
status=0
printf '%s\n' "$found" | lint_ratchet actions || status=1
lint_report actions "$status"
