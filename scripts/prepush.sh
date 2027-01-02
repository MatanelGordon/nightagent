#!/usr/bin/env bash
# The fast checks before a push: `make prepush`, and the pre-push hook of `make hooks`.
# They are the ones that failed most often in CI and take under a minute together:
#   lint          the linters of scripts/lint on the changed files, without Go
#   lint-go       golangci-lint, when Go changed
#   go            gofmt, go vet, the event registry and settings tests, and the first
#                 20 tests that scripts/changed-tests.sh finds for the change
#   web           the type check of web/, when web/ changed
#   settings-page the test that every setting of config.go has a place in Settings
#   e2e-list      the tests of the browser test runner, its shards and time limits
# A change of documents only runs the linters. Everything else is left to CI.
#   scripts/prepush.sh              checks what is not pushed yet
#   scripts/prepush.sh --plan       prints the steps for the file names on stdin
set -euo pipefail
# A hook gets GIT_DIR from git, and the tests make repositories of their own.
# shellcheck disable=SC2046
unset $(git rev-parse --local-env-vars)
cd "$(git rev-parse --show-toplevel)"

GO=${GO:-go}
TEST_LIMIT=20
KEY_TESTS='TestEvent(Registry|Docs|sCovered|sUsed)|TestEveryEvent[A-Za-z]*|TestFoldKey|TestLogChatBudget|Test[A-Za-z]*Settings[A-Za-z]*'

# plan prints the steps for the changed files on stdin, the slowest first.
plan() {
  local files go=0 web=0 page=0 e2e=0
  files=$(cat)
  has() { grep -qE -- "$1" <<<"$files"; }
  if has '\.go$|^go\.(mod|sum)$|^(vendor|templates|testdata)/|^docs/EVENTS\.md$'; then go=1; fi
  if has '^web/'; then web=1 page=1; fi
  if has '^config\.go$'; then page=1; fi
  if has '^scripts/(e2e|logs)-|^tools/e2e/|^Makefile$|^\.github/workflows/tests\.yml$'; then e2e=1; fi
  if [ $go = 1 ]; then echo lint-go; fi
  if [ $web = 1 ]; then echo web; fi
  if [ -n "$files" ]; then echo lint; fi
  if [ $go = 1 ]; then echo go; fi
  if [ $page = 1 ]; then echo settings-page; fi
  if [ $e2e = 1 ]; then echo e2e-list; fi
}

# base is the commit that the change starts from: the branch as it was pushed last, or
# else where it left origin/main.
base() {
  local pushed
  pushed="refs/remotes/origin/$(git branch --show-current)"
  if git merge-base --is-ancestor "$pushed" HEAD 2>/dev/null; then
    git rev-parse "$pushed"
  elif ! git merge-base HEAD origin/main 2>/dev/null; then
    echo "prepush: no merge base with origin/main; run git fetch origin" >&2
    return 2
  fi
}

go_step() {
  local files unformatted changed names
  files=$(grep -E '\.go$' "$PREPUSH_WORK/files" | grep -v '^vendor/' || true)
  if [ -n "$files" ]; then
    unformatted=$(printf '%s\n' "$files" | xargs gofmt -l)
    if [ -n "$unformatted" ]; then
      printf 'not formatted by gofmt (run make fmt):\n%s\n' "$unformatted"
      return 1
    fi
  fi
  "$GO" vet -mod=vendor ./... || return 1
  changed=$(GO="$GO" sh scripts/changed-tests.sh "$PREPUSH_BASE") || return 1
  names=$(sed -n "1,${TEST_LIMIT}p" <<<"$changed" | paste -sd '|' -)
  TEST_FILTER="^($KEY_TESTS${names:+|$names})\$" GO="$GO" sh scripts/test-parallel.sh
}

run_step() {
  case $1 in
    lint) LINT_BASE=$PREPUSH_BASE scripts/lint/run.sh actions docker js lock python secrets shell ;;
    # The slowest step. Collecting garbage less often makes it a fifth faster.
    lint-go) GOGC=400 LINT_BASE=$PREPUSH_BASE scripts/lint/run.sh go ;;
    go) go_step ;;
    web) npm --prefix web run check ;;
    settings-page) (cd web && npx --no-install vitest run src/pages/settings/SettingsPage.test.ts) ;;
    e2e-list) make --no-print-directory test-e2e-target ;;
    *) echo "prepush: no step called $1" >&2 && return 2 ;;
  esac
}

case ${1:-} in
  --plan)
    plan
    exit
    ;;
  --step) # one step, started by the xargs below
    began=$SECONDS
    if run_step "$2" >"$PREPUSH_WORK/$2.log" 2>&1; then
      echo "ok   $2 ($((SECONDS - began)) s)"
    else
      echo "$2" >>"$PREPUSH_WORK/failed"
      echo "FAIL $2 ($((SECONDS - began)) s)"
    fi
    exit
    ;;
esac

began=$SECONDS
PREPUSH_WORK=$PWD/build/prepush
PREPUSH_BASE=$(base)
export PREPUSH_WORK PREPUSH_BASE
rm -rf "$PREPUSH_WORK"
mkdir -p "$PREPUSH_WORK"
{
  git diff --name-only "$PREPUSH_BASE"
  git ls-files --others --exclude-standard
} | sort -u >"$PREPUSH_WORK/files"
steps=$(plan <"$PREPUSH_WORK/files")
if [ -z "$steps" ]; then
  echo "prepush: nothing changed since the last push"
  exit 0
fi

# What the steps share is made before they start, because they run side by side.
if grep -qE '^(web|settings-page)$' <<<"$steps" || { grep -q '^go$' <<<"$steps" && [ ! -f web/dist/index.html ]; }; then
  if [ ! -d web/node_modules ] || [ web/package-lock.json -nt web/node_modules/.package-lock.json ]; then
    npm --prefix web ci --no-audit --no-fund
  fi
fi
if grep -q '^go$' <<<"$steps"; then
  make --no-print-directory web/dist/index.html fixtures >"$PREPUSH_WORK/build.log" 2>&1 || {
    cat "$PREPUSH_WORK/build.log" >&2
    exit 1
  }
fi

printf '%s\n' "$steps" | xargs -P "${JOBS:-$(getconf _NPROCESSORS_ONLN)}" -n 1 bash scripts/prepush.sh --step

if [ -s "$PREPUSH_WORK/failed" ]; then
  while IFS= read -r step; do
    printf '\n--- %s: the end of build/prepush/%s.log\n' "$step" "$step" >&2
    tail -n 40 "$PREPUSH_WORK/$step.log" >&2
  done <"$PREPUSH_WORK/failed"
  echo >&2
  echo "prepush: failed: $(paste -sd ' ' "$PREPUSH_WORK/failed")" >&2
  exit 1
fi
echo "prepush: all passed in $((SECONDS - began)) s"
