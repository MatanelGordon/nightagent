#!/usr/bin/env bash
# Lint (secrets): gitleaks over this run's files, or over the whole history with --all.
# A secret is never baselined, so this tool has no ratchet. Findings are printed
# redacted: the value of a secret never reaches the log.
# SECRETS_LOG_OPTS="base..head" scans only those commits (the security workflow uses it).
# shellcheck source=scripts/lint/lib.sh
. "$(dirname "$0")/lib.sh"

VERSION=8.30.1
case "$(lint_platform)" in
  linux_amd64) SUM=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb ARCH=linux_x64 ;;
  linux_arm64) SUM=e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080 ARCH=linux_arm64 ;;
  darwin_arm64) SUM=b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5 ARCH=darwin_arm64 ;;
  *)
    echo "lint secrets: no pinned gitleaks for $(lint_platform)" >&2
    exit 2
    ;;
esac
URL="https://github.com/gitleaks/gitleaks/releases/download/v$VERSION/gitleaks_${VERSION}_$ARCH.tar.gz"
GITLEAKS=$(lint_fetch gitleaks "$VERSION" "$URL" "$SUM")

common=(--config "$LINT_ROOT/.gitleaks.toml" --redact --no-banner --exit-code 1)

status=0
if [ "$LINT_ALL" = 1 ] || [ -n "${SECRETS_LOG_OPTS:-}" ]; then
  # Commits, not files: a secret that was removed later is still in the history.
  "$GITLEAKS" git "${common[@]}" --log-opts="${SECRETS_LOG_OPTS:---all}" "$LINT_ROOT" || status=$?
else
  files=$(lint_files '.')
  if [ -n "$files" ]; then
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    printf '%s\n' "$files" | tar -cf - -T - | tar -xf - -C "$tmp"
    "$GITLEAKS" dir "${common[@]}" "$tmp" || status=$?
  fi
fi
# gitleaks exits 1 on findings; any other failure means it could not run.
if [ "$status" -gt 1 ]; then
  echo "lint secrets: gitleaks failed to run (exit $status)" >&2
  exit 2
fi
lint_report secrets "$status"
