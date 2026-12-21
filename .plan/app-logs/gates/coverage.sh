#!/bin/sh
# Statement coverage of the Go files that app-logs adds, from one run of all tests.
# Usage: sh .plan/app-logs/gates/coverage.sh [minimum percent, default 85]
set -eu
min=${1:-85}
# Every Go file (not a test) that this work added since the base of the branch.
files=$(git diff --name-only --diff-filter=A d9df07d..HEAD -- '*.go' ':!*_test.go' ':!vendor' ':!testdata' | tr '\n' ' ')
profile=$(mktemp)
trap 'rm -f "$profile"' EXIT
make fixtures >/dev/null
GOCACHE=${GOCACHE:-$PWD/build/go-cache} GOPROXY=off GOTOOLCHAIN=local \
  go test -mod=vendor -count=1 -coverprofile="$profile" . >/dev/null
awk -v files="$files" -v min="$min" '
  BEGIN { n = split(files, list, " "); for (i = 1; i <= n; i++) want["nightagent/" list[i]] = 1 }
  NR == 1 { next }
  {
    split($1, where, ":"); file = where[1]
    if (!(file in want)) next
    key = $1; stmts[key] = $2; if ($3 > 0) hit[key] = 1; seen[file] = 1
  }
  END {
    for (k in stmts) { split(k, w, ":"); f = w[1]; total[f] += stmts[k]; all += stmts[k]
      if (k in hit) { covered[f] += stmts[k]; done += stmts[k] } }
    for (f in want) if (!(f in seen)) { printf "MISSING %s\n", f; bad = 1 }
    for (f in total) printf "%5.1f%%  %s\n", 100 * covered[f] / total[f], f
    pct = all ? 100 * done / all : 0
    printf "%5.1f%%  all new files (minimum %d%%)\n", pct, min
    exit (bad || pct < min) ? 1 : 0
  }' "$profile"
