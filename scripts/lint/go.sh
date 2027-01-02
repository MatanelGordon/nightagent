#!/usr/bin/env bash
# Go: golangci-lint (govet, staticcheck, errcheck, ineffassign, unused, misspell)
# plus the gofmt and goimports formatters, configured in .golangci.yml.
#   scripts/lint/go.sh [--fix] [--all]
# Default: the packages holding this run's changed .go files. --all: ./...
# --fix formats changed files, except the ones the baseline already holds.
# shellcheck source=scripts/lint/lib.sh
source "$(dirname "$0")/lib.sh"

VERSION=2.16.0
BASE_URL="https://github.com/golangci/golangci-lint/releases/download/v$VERSION"
case "$(lint_platform)" in
  linux_amd64) SUM=9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758 ;;
  linux_arm64) SUM=528fd13315d32c624407cbd1f8e0193cbb469c3911ff5c998fbc5a40091e1066 ;;
  darwin_amd64) SUM=7710ab59de86192b35ec8426689c2f872a76ee4bd9bb32d1b5250a46bcdbe073 ;;
  darwin_arm64) SUM=8f3104e0d219eab74e020263cc3b7a19f5b8868bbf4778ccce2eaaa86bfe5bcf ;;
  *)
    echo "lint go: no pinned golangci-lint for $(lint_platform)" >&2
    exit 2
    ;;
esac
ARCHIVE="golangci-lint-$VERSION-$(lint_platform | tr _ -)"
BIN=$(lint_fetch golangci-lint "$VERSION" "$BASE_URL/$ARCHIVE.tar.gz" "$SUM" "$ARCHIVE/golangci-lint")

# The Makefile builds the same way: the local toolchain and the vendor tree.
export GOTOOLCHAIN=local GOFLAGS=-mod=vendor
files=()
while IFS= read -r file; do files+=("$file"); done < <(lint_files '\.go$')
if [ ${#files[@]} -eq 0 ]; then
  lint_report go 0
  exit
fi

# webassets.go embeds the built UI, so nothing here compiles without it.
if [ ! -f web/dist/index.html ]; then
  echo "lint go: web/dist is missing; run make ui first" >&2
  exit 2
fi

if [ "$LINT_FIX" = 1 ]; then
  fixable=()
  for file in "${files[@]}"; do
    lint_baselined go "$file" format || fixable+=("$file")
  done
  if [ ${#fixable[@]} -gt 0 ]; then "$BIN" fmt "${fixable[@]}"; fi
fi

if [ "$LINT_ALL" = 1 ]; then
  targets=(./...)
else
  targets=()
  while IFS= read -r dir; do targets+=("./$dir"); done < <(printf '%s\n' "${files[@]}" | xargs -n1 dirname | sort -u)
fi

# golangci-lint prints "path:line:col: message (linter)"; the ratchet wants
# "path<TAB>rule<TAB>message", and a formatter's finding is the rule "format".
status=0
out=$("$BIN" run --output.text.path=stdout --output.text.print-issued-lines=false \
  --output.text.colors=false "${targets[@]}" 2>&1) || status=$?
if [ "$status" -ge 2 ] && ! printf '%s\n' "$out" | grep -qE '^[^ :]+\.go:[0-9]+'; then
  printf '%s\n' "$out" >&2
  exit 2
fi
printf '%s\n' "$out" | sed -nE 's#^(\./)?([^ :]+\.go):[0-9]+(:[0-9]+)?: (.*) \(([a-z]+)\)$#\2\t\5\t\4#p' |
  awk -F'\t' 'BEGIN { OFS = "\t" } $2 == "gofmt" || $2 == "goimports" { $2 = "format"; $3 = "file is not formatted" } { print }' |
  sort -u | lint_ratchet go
lint_report go "${PIPESTATUS[2]}"
