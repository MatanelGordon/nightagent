#!/usr/bin/env bash
# Tests the lint scripts themselves (CONTRIBUTING.md) in throwaway git repositories, so this checkout is
# left alone:
#   scripts/lint/test.sh       (make lint-test)
# - secrets.sh scans the commits of another repository with this checkout's .gitleaks.toml, and the
#   scanned repository's own .gitleaks.toml, .gitleaksignore and gitleaks:allow comments hide nothing;
#   commits that the repository does not have are an error, not a clean scan;
# - the allowlist of .gitleaks.toml lets the made-up keys of the tests through, and a real-shaped key in
#   the same files is found.
# The keys it plants are random and made here, and it prints none of them: gitleaks runs with --redact.
# run.sh does not run this file as a linter.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failures=0

pass() {
  echo "ok   $1"
}

fail() {
  echo "FAIL $1" >&2
  failures=$((failures + 1))
}

equals() {
  if [ "$2" = "$3" ]; then pass "$1"; else fail "$1: got $2, wanted $3"; fi
}

# has NAME PATTERN FILE checks that a line of FILE matches the extended regular expression.
has() {
  if grep -qE -- "$2" "$3"; then pass "$1"; else fail "$1: $(basename "$3") does not match /$2/"; fi
}

# commit DIR MESSAGE commits everything in the repository DIR.
commit() {
  git -C "$1" add -A
  git -C "$1" -c user.name=test -c user.email=test@example.com commit -q -m "$2"
}

# token prints a made-up token shaped like a GitHub one, which gitleaks finds.
token() {
  printf 'ghp_%s' "$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 36)"
}

# show FILE prints FILE after a failed check; gitleaks redacts every secret in it.
show() {
  echo "----- $(basename "$1")" >&2
  tail -n 20 "$1" >&2
}

# --- secrets.sh and a pull request's own scan policy
head=$work/head
git init -q "$head"
echo 'nothing to see' >"$head/README.md"
commit "$head" base
base_sha=$(git -C "$head" rev-parse HEAD)
key=$(token)
printf 'key = "%s"\n' "$key" >"$head/leak.txt"
printf 'key = "%s" # gitleaks:allow\n' "$key" >"$head/inline.txt"
# What a pull request could add to wave its key through a scanner that trusted the pull request.
printf '[extend]\nuseDefault = true\n\n[allowlist]\npaths = [%s]\n' "'''.*'''" >"$head/.gitleaks.toml"
commit "$head" 'add a key'
head_sha=$(git -C "$head" rev-parse HEAD)
printf '%s:leak.txt:github-pat:1\n%s:inline.txt:github-pat:1\n' "$head_sha" "$head_sha" >"$head/.gitleaksignore"
commit "$head" 'ignore the key'
head_sha=$(git -C "$head" rev-parse HEAD)
status=0
(cd "$root" && SECRETS_REPO=$head SECRETS_LOG_OPTS="$base_sha..$head_sha" LINT_BASE=HEAD \
  "$here/secrets.sh") >"$work/secrets.log" 2>&1 || status=$?
equals "secrets.sh finds a key in another repository's commits" "$status" 1
has "the scanned repository's .gitleaks.toml, .gitleaksignore and gitleaks:allow hide neither key" \
  'leaks found: 2([^0-9]|$)' "$work/secrets.log"
if [ "$status" != 1 ]; then show "$work/secrets.log"; fi
status=0
(cd "$root" && SECRETS_REPO=$head SECRETS_LOG_OPTS="$base_sha..0000000000000000000000000000000000000001" \
  LINT_BASE=HEAD "$here/secrets.sh") >"$work/secrets.log" 2>&1 || status=$?
equals "secrets.sh cannot run on commits that the repository does not have" "$status" 2
has "secrets.sh says which commits it could not read" 'cannot read the commits' "$work/secrets.log"

# --- the allowlist of .gitleaks.toml: the planted values only
# FAKES lists the files that plant made-up keys on purpose, as .gitleaks.toml says.
FAKES=(scrub_test.go logssecrets_test.go logsdownload_test.go logsdownload_keys_test.go logsread_test.go
  logsread_follow_test.go logsread_keystate_test.go logsread_raw_secrets_test.go
  .plan/app-logs/reviews/round2-security.md)
fakes=$work/fakes
git init -q "$fakes"
for file in "${FAKES[@]}"; do
  mkdir -p "$fakes/$(dirname "$file")"
  cp "$root/$file" "$fakes/$file"
done
commit "$fakes" 'the planted keys'
# scan_fakes STATUS LEAKS NAME scans every commit of the copies with this checkout's .gitleaks.toml.
scan_fakes() {
  local status=0
  (cd "$root" && SECRETS_REPO=$fakes SECRETS_LOG_OPTS=--all LINT_BASE=HEAD "$here/secrets.sh") \
    >"$work/fakes.log" 2>&1 || status=$?
  equals "$3" "$status" "$1"
  has "$3: gitleaks counts $2" "$2" "$work/fakes.log"
  if [ "$status" != "$1" ]; then show "$work/fakes.log"; fi
}
scan_fakes 0 'no leaks found' "the made-up keys of the tests pass the scan"
# Real-shaped keys, random and made here, in three of those files.
printf '\nconst plantedToken = "%s"\n' "$(token)" >>"$fakes/logssecrets_test.go"
printf '\nconst apiSecret = "%s"\n' "$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 40)" >>"$fakes/logsread_raw_secrets_test.go"
# The markers are put together here, so this file holds no key block of its own.
dashes=-----
{
  printf '\n/*\n%sBEGIN OPENSSH PRIVATE KEY%s\n' "$dashes" "$dashes"
  head -c 280 /dev/urandom | base64 | tr -d '\n' | fold -w 70
  printf '\n%sEND OPENSSH PRIVATE KEY%s\n*/\n' "$dashes" "$dashes"
} >>"$fakes/scrub_test.go"
commit "$fakes" 'real-shaped keys beside the planted ones'
scan_fakes 1 'leaks found: 3([^0-9]|$)' "a real-shaped key beside the made-up ones is found"

if [ "$failures" -gt 0 ]; then
  echo "lint test: $failures check(s) failed" >&2
  exit 1
fi
echo "lint test: all checks passed"
