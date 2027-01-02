#!/usr/bin/env bash
# Tests the lint scripts themselves (CONTRIBUTING.md) in throwaway git repositories, so this checkout is
# left alone:
#   scripts/lint/test.sh       (make lint-test)
# - secrets.sh scans the commits of another repository with this checkout's .gitleaks.toml, and the
#   scanned repository's own .gitleaks.toml, .gitleaksignore and gitleaks:allow comments hide nothing;
#   commits that the repository does not have are an error, not a clean scan;
# - the allowlist of .gitleaks.toml lets the made-up keys of the tests through, and a real-shaped key in
#   the same files is found;
# - the ratchet counts the baseline of the merge base, and a change that adds or raises an entry of a
#   baseline fails even with no problem behind it, so it cannot bank an allowance for a later change,
#   while lowering or removing an entry passes;
# - lint_fetch checks the cached download of a tool against its checksum on every call and takes the
#   tool out of it again, so an executable or a link that something left at the cache path never runs;
# - lock.sh fails on a switch of the lock for heavy jobs outside its places, and on a workflow without it;
# - a linter that cannot run, as with a config it cannot read, makes its script exit 2, not clean.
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

# lacks NAME TEXT FILE checks that FILE does not hold TEXT.
lacks() {
  if grep -qF -- "$2" "$3"; then fail "$1: $(basename "$3") holds \"$2\""; else pass "$1"; fi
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

# --- secrets.sh against another repository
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
# gitleaks passes over a value of this kind with a common word or name in it, and one of 70 random
# values has one. So this one is made of digits and letters that spell none.
printf '\nconst apiSecret = "%s"\n' "$(LC_ALL=C tr -dc '0-9jkqvwxzJKQVWXZ' </dev/urandom | head -c 40)" >>"$fakes/logsread_raw_secrets_test.go"
# The markers are put together here, so this file holds no key block of its own.
dashes=-----
{
  printf '\n/*\n%sBEGIN OPENSSH PRIVATE KEY%s\n' "$dashes" "$dashes"
  head -c 280 /dev/urandom | base64 | tr -d '\n' | fold -w 70
  printf '\n%sEND OPENSSH PRIVATE KEY%s\n*/\n' "$dashes" "$dashes"
} >>"$fakes/scrub_test.go"
commit "$fakes" 'real-shaped keys beside the planted ones'
scan_fakes 1 'leaks found: 3([^0-9]|$)' "a real-shaped key beside the made-up ones is found"

# --- the ratchet and the baseline of the merge base
# A repository with lib.sh and a fake tool, which reports each line "BAD" of a .txt file as rule bad.
ratchet=$work/ratchet
mkdir -p "$ratchet/scripts/lint/baseline"
git init -q -b main "$ratchet"
cp "$here/lib.sh" "$ratchet/scripts/lint/"
cat >"$ratchet/scripts/lint/fake.sh" <<'TOOL'
#!/usr/bin/env bash
. "$(dirname "$0")/lib.sh"
findings() {
  local file line
  lint_files '\.txt$' | while IFS= read -r file; do
    while IFS= read -r line; do
      if [ "$line" = BAD ]; then printf '%s\tbad\ta bad line\n' "$file"; fi
    done <"$file"
  done
}
status=0
findings | lint_ratchet fake || status=1
lint_report fake "$status"
TOOL
chmod +x "$ratchet/scripts/lint/fake.sh"
printf 'ok\nBAD\nBAD\n' >"$ratchet/old.txt"
printf '2\told.txt\tbad\n' >"$ratchet/scripts/lint/baseline/fake.tsv"
commit "$ratchet" main
git -C "$ratchet" checkout -q -b change

# ratcheted NAME WANT runs the fake tool against main and checks its exit status.
ratcheted() {
  local status=0
  (cd "$ratchet" && LINT_BASE=main scripts/lint/fake.sh) >"$work/ratchet.log" 2>&1 || status=$?
  equals "$1" "$status" "$2"
  if [ "$status" != "$2" ]; then show "$work/ratchet.log"; fi
}
baseline=$ratchet/scripts/lint/baseline/fake.tsv
printf 'ok\nBAD\nBAD\nok\n' >"$ratchet/old.txt"
ratcheted "the old problems of a changed file pass" 0
printf 'ok\nBAD\nBAD\nBAD\n' >"$ratchet/old.txt"
ratcheted "a new problem in an old file fails" 1
printf '3\told.txt\tbad\n' >"$baseline"
ratcheted "a change that raises its own baseline still fails" 1
has "the ratchet says which baseline counts" 'baseline of the merge base counts' "$work/ratchet.log"
printf 'ok\n' >"$ratchet/old.txt"
printf 'BAD\n' >"$ratchet/new.txt"
printf '2\told.txt\tbad\n1\tnew.txt\tbad\n' >"$baseline"
ratcheted "a change that adds an entry for its new problem still fails" 1
rm "$ratchet/new.txt"
printf 'ok\nBAD\n' >"$ratchet/old.txt"
printf '1\told.txt\tbad\n' >"$baseline"
ratcheted "a change that fixes a problem and lowers the baseline passes" 0
printf 'ok\nBAD\nBAD\nok\nok\n' >"$ratchet/old.txt"
: >"$baseline"
ratcheted "a change that removes an entry passes while main allows it" 0
# The two changes of the review: the first raises only the baseline, with no problem behind it, so
# that once it is merged the second could add a problem. The first fails now.
git -C "$ratchet" checkout -q -- .
printf '3\told.txt\tbad\n' >"$baseline"
ratcheted "a change that only raises the baseline fails, with no problem behind it" 1
has "the ratchet names the raised entry" 'old\.txt: bad: .*from 2 to 3' "$work/ratchet.log"
printf '2\told.txt\tbad\n1\tother.txt\tbad\n' >"$baseline"
ratcheted "a change that only adds an entry to the baseline fails" 1
printf '2\told.txt\tbad\n0\tother.txt\tformat\n' >"$baseline"
ratcheted "a change that adds an entry of count 0, which lets make fmt skip a file, fails" 1
printf '1\told.txt\tbad\n' >"$baseline"
ratcheted "a change that only lowers the baseline passes" 0
rm "$baseline"
ratcheted "a change that removes the baseline passes" 0
git -C "$ratchet" checkout -q -- .
# The change that adds the lint scripts has no baseline at its merge base to count.
git -C "$ratchet" checkout -q --orphan bare
git -C "$ratchet" rm -rq --cached scripts
rm -rf "$ratchet/scripts.keep" && mv "$ratchet/scripts" "$ratchet/scripts.keep"
commit "$ratchet" 'before the lint scripts'
git -C "$ratchet" branch -q -f main
mv "$ratchet/scripts.keep" "$ratchet/scripts"
printf 'ok\nBAD\nBAD\nok\n' >"$ratchet/old.txt"
printf '2\told.txt\tbad\n' >"$baseline"
ratcheted "the change that adds the lint scripts counts its own baseline" 0
has "the ratchet says why it counts this checkout's baseline" 'has no lint scripts' "$work/ratchet.log"

# --- lint_fetch checks the cached download on every call
# A pinned tool served from a file, so no network is needed, and a repository whose tool script runs it.
# plant FILE writes an executable there that says it is the planted tool.
plant() {
  printf '#!/bin/sh\necho "a planted tool"\n' >"$1"
  chmod +x "$1"
}
dist=$work/dist
mkdir -p "$dist/good/fake-1.0" "$dist/bad/fake-1.0"
printf '#!/bin/sh\necho "the verified tool"\n' >"$dist/good/fake-1.0/fake"
chmod +x "$dist/good/fake-1.0/fake"
tar -czf "$dist/fake.tar.gz" -C "$dist/good" fake-1.0
plant "$dist/bad/fake-1.0/fake"
tar -czf "$dist/bad.tar.gz" -C "$dist/bad" fake-1.0
fake_sum=$( (sha256sum "$dist/fake.tar.gz" 2>/dev/null || shasum -a 256 "$dist/fake.tar.gz") | cut -d' ' -f1)
fetch=$work/fetch
mkdir -p "$fetch/scripts/lint"
git init -q "$fetch"
cp "$here/lib.sh" "$fetch/scripts/lint/"
cat >"$fetch/scripts/lint/fake.sh" <<'TOOL'
#!/usr/bin/env bash
. "$(dirname "$0")/lib.sh"
tool=$(lint_fetch fake 1.0 "$FAKE_URL" "$FAKE_SUM" fake-1.0/fake)
"$tool"
TOOL
chmod +x "$fetch/scripts/lint/fake.sh"
commit "$fetch" 'a tool'
cached=$fetch/build/lint-tools/fake-1.0
# fetched NAME WANT [ARCHIVE] runs the tool script, serving ARCHIVE (default the pinned one), and checks
# its exit status, that it ran the verified tool when it ran any, and that the planted one never ran.
fetched() {
  local status=0
  (cd "$fetch" && FAKE_URL="file://${3:-$dist/fake.tar.gz}" FAKE_SUM=$fake_sum scripts/lint/fake.sh --all) \
    >"$work/fetch.log" 2>&1 || status=$?
  equals "$1" "$status" "$2"
  if [ "$2" = 0 ]; then has "$1: the verified tool runs" '^the verified tool$' "$work/fetch.log"; fi
  lacks "$1: no planted tool runs" 'a planted tool' "$work/fetch.log"
  if [ "$status" != "$2" ]; then show "$work/fetch.log"; fi
}
fetched "lint_fetch downloads a pinned tool and checks it" 0
plant "$cached/fake"
fetched "lint_fetch replaces an executable that something left at the cache path" 0
cp "$dist/bad.tar.gz" "$cached/download"
plant "$cached/fake"
fetched "lint_fetch downloads again when the cached download does not match its checksum" 0
plant "$work/outside"
ln -sf "$work/outside" "$cached/fake"
fetched "lint_fetch replaces a link at the cache path" 0
has "lint_fetch leaves the file that the link led to alone" 'a planted tool' "$work/outside"
rm -rf "$cached"
fetched "lint_fetch refuses a download that does not match its checksum" 2 "$dist/bad.tar.gz"
has "lint_fetch says which checksum it expected" "expected $fake_sum" "$work/fetch.log"

# --- lock.sh keeps the switches of the lock for heavy jobs in their places
switches=$work/switches
mkdir -p "$switches/scripts/lint" "$switches/.github/workflows" "$switches/docs"
git init -q "$switches"
cp "$here/lib.sh" "$here/lock.sh" "$switches/scripts/lint/"
workflow=$switches/.github/workflows/tests.yml
printf "on: push\nenv:\n  NIGHTAGENT_LOCK_DISABLE: '1'\n" >"$workflow"
echo 'Never set NIGHTAGENT_LOCK_DISABLE or NIGHTAGENT_LOCK_HELD.' >"$switches/docs/DECISIONS.md"
echo 'test:' >"$switches/Makefile"
commit "$switches" 'switches in their places'
# switched NAME WANT [PATTERN] runs lock.sh on the repository, untracked files included.
switched() {
  local status=0
  (cd "$switches" && scripts/lint/lock.sh --all) >"$work/switched.log" 2>&1 || status=$?
  equals "$1" "$status" "$2"
  if [ -n "${3:-}" ]; then has "$1, and names the file" "$3" "$work/switched.log"; fi
}
switched "lock.sh passes the switch in a workflow and in the documents" 0
echo 'export NIGHTAGENT_LOCK_DISABLE=1' >"$switches/scripts/fast tests.sh"
switched "lock.sh fails on the off switch in a script" 1 '^scripts/fast tests\.sh: '
echo 'export NIGHTAGENT_LOCK_HELD=0123456789abcdef' >"$switches/scripts/fast tests.sh"
switched "lock.sh fails on a made-up token in a script" 1 '^scripts/fast tests\.sh: '
rm "$switches/scripts/fast tests.sh"
printf 'on: push\n' >"$workflow"
switched "lock.sh fails on a workflow that leaves the lock on" 1 '^\.github/workflows/tests\.yml: set '

# --- a linter that cannot run is an error, not a clean run
# A copy of four lint scripts and their configs, with clean files, that shares this checkout's tools.
tools=$work/tools
mkdir -p "$tools/scripts/lint" "$tools/build" "$tools/.github/workflows" "$root/build/lint-tools"
git init -q "$tools"
cp "$here/lib.sh" "$here/shell.sh" "$here/python.sh" "$here/docker.sh" "$here/actions.sh" "$tools/scripts/lint/"
cp "$root/ruff.toml" "$root/.hadolint.yaml" "$root/.shellcheckrc" "$tools/"
ln -s "$root/build/lint-tools" "$tools/build/lint-tools"
printf 'x = 1\n' >"$tools/clean.py"
printf 'FROM alpine:3.20\nRUN echo hi\n' >"$tools/Dockerfile"
printf 'on: push\njobs:\n  a:\n    runs-on: ubuntu-24.04\n    steps:\n      - run: echo hi\n' >"$tools/.github/workflows/ok.yml"
commit "$tools" 'clean files'
# linted NAME WANT TOOL [PATTERN] runs scripts/lint/TOOL.sh --all on the files of the copy, checks its
# exit status, and checks that its output matches PATTERN, the message of the tool it runs.
linted() {
  local status=0
  git -C "$tools" add -A
  (cd "$tools" && "scripts/lint/$3.sh" --all) >"$work/linted.log" 2>&1 || status=$?
  equals "$1" "$status" "$2"
  if [ -n "${4:-}" ]; then has "$1, with the tool's own message" "$4" "$work/linted.log"; fi
  if [ "$status" != "$2" ]; then show "$work/linted.log"; fi
}
for tool in shell python docker actions; do linted "$tool.sh passes clean files" 0 "$tool"; done
printf 'import os\n' >"$tools/unused.py"
linted "python.sh fails on a problem" 1 python 'F401'
rm "$tools/unused.py"
printf '[lint\nselect = 3\n' >"$tools/ruff.toml"
linted "python.sh cannot run with a ruff.toml that ruff cannot read" 2 python 'Failed to parse'
printf 'failure-threshold: [warning\n' >"$tools/.hadolint.yaml"
linted "docker.sh cannot run with a .hadolint.yaml that hadolint cannot parse" 2 docker 'Error parsing your config file'
rm "$tools/.hadolint.yaml"
linted "docker.sh cannot run without its .hadolint.yaml" 2 docker 'does not exist'
printf 'self-hosted-runner: [\n' >"$tools/.github/actionlint.yaml"
linted "actions.sh cannot run with an actionlint.yaml that actionlint cannot parse" 2 actions 'could not parse config file'
# A .shellcheckrc that shellcheck cannot read is a problem of each file to it, SC1134.
printf 'disable=SCxyz\n' >"$tools/.shellcheckrc"
linted "shell.sh fails with a .shellcheckrc that shellcheck cannot read" 1 shell 'SC1134'

if [ "$failures" -gt 0 ]; then
  echo "lint test: $failures check(s) failed" >&2
  exit 1
fi
echo "lint test: all checks passed"
