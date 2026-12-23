#!/bin/sh
# Compiles this package's tests once, then runs each top-level test in the next
# available process. A process per test isolates the package globals.
set -eu
# Trap handlers are called indirectly by the shell.
# shellcheck disable=SC2317

if [ "${1:-}" = "--single-test" ]; then
  name=$2
  index=$3
  out=$TEST_PARALLEL_WORK/output.$index
  meta=$TEST_PARALLEL_WORK/meta.$index
  pidfile=$TEST_PARALLEL_WORK/pid.$index
  stop_single() {
    trap - HUP INT TERM
    if [ -f "$pidfile" ]; then
      pid=$(sed -n '1p' "$pidfile")
      kill -TERM "$pid" 2>/dev/null || true
      wait "$pid" 2>/dev/null || true
    fi
    exit 130
  }
  trap 'stop_single' HUP INT TERM
  set +e
  # TESTARGS accepts compiled-test flags such as -test.short. Selection and
  # the process time limit remain owned by this runner.
  # shellcheck disable=SC2086
  "$TEST_PARALLEL_BINARY" $TESTARGS -test.v -test.run "^${name}\$" \
    -test.count="$TEST_COUNT" -test.timeout="$TEST_TIMEOUT" >"$out" 2>&1 &
  pid=$!
  printf '%s\n' "$pid" >"$pidfile"
  wait "$pid"
  rc=$?
  set -e
  rm -f "$pidfile"
  stats=$(awk -v name="$name" '
		function verdict(kind, prefix, at, rest) {
			prefix = "--- " kind ": " name
			at = index($0, prefix)
			if (!at) return 0
			rest = substr($0, at + length(prefix))
			if (rest != "" && substr(rest, 1, 1) != " ") return 0
			count++
			if (kind == "FAIL") failed++
			if (kind == "SKIP") skipped++
			if (match(rest, /\([0-9.]+s\)/)) {
				seconds = substr(rest, RSTART + 1, RLENGTH - 3)
				total += seconds
			}
			return 1
		}
		{ if (!verdict("PASS") && !verdict("FAIL")) verdict("SKIP") }
		END { printf "%d\t%d\t%d\t%.6f", count + 0, failed + 0, skipped + 0, total + 0 }
	' "$out")
  package_pass=0
  if [ "$rc" -ne 0 ] || [ "$(tail -n 1 "$out")" = PASS ]; then
    package_pass=1
  fi
  printf '%s\t%s\t%s\t%s\n' "$name" "$rc" "$stats" "$package_pass" >"$meta"
  progress=$(awk -F '\t' -v count="$TEST_COUNT" '
	{
		state = "ok"
		if ($2 != 0 || $3 != count || $4 != 0 || $7 != 1) state = "FAIL"
		else if ($5 == count) state = "skip"
		printf "%s %s %.2fs", $1, state, $6
	}
  ' "$meta")
  printf '%s\n' "$progress"
  exit 0
fi

GO=${GO:-go}
JOBS=${JOBS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 1)}
TEST_FILTER=${TEST_FILTER:-.*}
TEST_TIMEOUT=${TEST_TIMEOUT:-10m}
TEST_COUNT=${TEST_COUNT:-1}
TESTARGS=${TESTARGS:-}
TEST_COMPILE_FLAGS=${TEST_COMPILE_FLAGS:-}

case $JOBS:$TEST_COUNT in
  *[!0-9:]* | 0:* | *:0 | :* | *:)
    echo "JOBS and TEST_COUNT must be positive integers" >&2
    exit 2
    ;;
esac

work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-tests.XXXXXX")
xargs_pid=
# Called by the EXIT trap.
# shellcheck disable=SC2317
cleanup() { rm -rf "$work"; }
# Called by the signal traps.
# shellcheck disable=SC2317
stop_all() {
  trap - HUP INT TERM
  echo "parallel test run interrupted" >&2
  if [ -n "$xargs_pid" ]; then
    kill -TERM "$xargs_pid" 2>/dev/null || true
  fi
  for pidfile in "$work"/pid.*; do
    [ -f "$pidfile" ] || continue
    pid=$(sed -n '1p' "$pidfile")
    kill -TERM "$pid" 2>/dev/null || true
  done
  if [ -n "$xargs_pid" ]; then
    wait "$xargs_pid" 2>/dev/null || true
  fi
  exit 130
}
trap 'cleanup' EXIT
trap 'stop_all' HUP INT TERM

binary=$work/nightagent.test
listed=$work/listed
all=$work/all
top=$work/top
rejected=$work/rejected
results=$work/results
start=$(date +%s)

# Test any non-root packages normally. The root package is compiled below, with
# the vet checks that go test enables by default, without compiling it twice.
root_package=$($GO list -mod=vendor .)
other_packages=$($GO list -mod=vendor ./... | awk -v root="$root_package" '$0 != root')
if [ -n "$other_packages" ]; then
  # Package paths are newline-separated Go import paths without spaces.
  # shellcheck disable=SC2086
  $GO test -mod=vendor -count=1 -v $other_packages
fi
# TEST_COMPILE_FLAGS is a list of go test flags, currently -race or empty.
# shellcheck disable=SC2086
$GO test -mod=vendor $TEST_COMPILE_FLAGS -c -o "$binary" .

"$binary" -test.list '^(Test|Example|Fuzz)' >"$all"
grep -E '^(Test|Example|Fuzz)' "$all" >"$top" || true
grep -Ev '^(Test|Example|Fuzz)[A-Za-z0-9_]*$' "$top" >"$rejected" || true
if [ -s "$rejected" ]; then
  echo "top-level test names contain unsupported characters: $(tr '\n' ' ' <"$rejected" | sed 's/ $//')" >&2
  exit 2
fi
grep -E "$TEST_FILTER" "$top" >"$listed" || true
if [ ! -s "$listed" ]; then
  echo "no top-level test matches TEST_FILTER=$TEST_FILTER" >&2
  exit 1
fi
expected=$(wc -l <"$listed" | tr -d ' ')
echo "running $expected top-level tests in $JOBS processes"

TEST_PARALLEL_WORK=$work
TEST_PARALLEL_BINARY=$binary
export TEST_PARALLEL_WORK TEST_PARALLEL_BINARY TESTARGS TEST_COUNT TEST_TIMEOUT
script=$0
set +e
awk '{ print $0, NR }' "$listed" | xargs -P "$JOBS" -n 2 sh "$script" --single-test &
xargs_pid=$!
wait "$xargs_pid"
xargs_rc=$?
xargs_pid=
set -e

: >"$results"
passed_order=$work/passed-order
failed_order=$work/failed-order
missing=$work/missing
: >"$passed_order"
: >"$failed_order"
: >"$missing"
line=1
while IFS= read -r name; do
  if [ -f "$work/meta.$line" ]; then
    cat "$work/meta.$line" >>"$results"
    if awk -F '\t' -v count="$TEST_COUNT" '$2 != 0 || $3 != count || $4 != 0 || $7 != 1 { exit 0 } { exit 1 }' "$work/meta.$line"; then
      printf '%s\n' "$line" >>"$failed_order"
    else
      printf '%s\n' "$line" >>"$passed_order"
    fi
  else
    printf '%s\n' "$line" >>"$failed_order"
    printf '%s\n' "$name" >>"$missing"
  fi
  line=$((line + 1))
done <"$listed"

# Keep each test's full output together. Passing and skipped output comes first,
# with failures last so the useful diagnostics remain close to the summary.
for order in "$passed_order" "$failed_order"; do
  while IFS= read -r index; do
    if [ -f "$work/output.$index" ]; then
      cat "$work/output.$index"
    fi
  done <"$order"
done

completed=$(wc -l <"$results" | tr -d ' ')
verdicts=$(awk -F '\t' '{ total += $3 } END { print total + 0 }' "$results")
expected_verdicts=$((expected * TEST_COUNT))
failed=$work/failed
awk -F '\t' -v count="$TEST_COUNT" '$2 != 0 || $3 != count || $4 != 0 || $7 != 1 { print $1 }' "$results" >"$failed"
cat "$missing" >>"$failed"
skipped=$work/skipped
awk -F '\t' '$5 != 0 { print $1 }' "$results" >"$skipped"
skipped_count=$(wc -l <"$skipped" | tr -d ' ')

echo "$completed tests run, $verdicts verdicts"
if [ "$skipped_count" -eq 0 ]; then
  echo "0 tests skipped"
else
  echo "$skipped_count tests skipped: $(tr '\n' ' ' <"$skipped" | sed 's/ $//')"
fi

slowest=$work/slowest
slowest_all=$work/slowest-all
awk -F '\t' '{ printf "%.6f\t%s\n", $6, $1 }' "$results" | sort -nr >"$slowest_all"
sed -n '1,20p' "$slowest_all" >"$slowest"
echo "slowest tests"
awk -F '\t' '{ printf "%.2fs %s\n", $1, $2 }' "$slowest"
end=$(date +%s)
wall=$((end - start))

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "## slowest tests"
    echo
    echo "| Test | Time |"
    echo "| --- | ---: |"
    awk -F '\t' '{ printf "| %s | %.2fs |\n", $2, $1 }' "$slowest"
    echo
    echo "$expected top-level tests, $TEST_COUNT run(s) each; total wall time ${wall}s."
  } >>"$GITHUB_STEP_SUMMARY"
fi

status=0
if [ "$xargs_rc" -ne 0 ] || [ "$completed" -ne "$expected" ] || [ "$verdicts" -ne "$expected_verdicts" ] || [ -s "$failed" ]; then
  status=1
  if [ -s "$failed" ]; then
    echo "failed tests: $(tr '\n' ' ' <"$failed" | sed 's/ $//')" >&2
  fi
  if [ "$completed" -ne "$expected" ] || [ "$verdicts" -ne "$expected_verdicts" ]; then
    echo "expected $expected tests and $expected_verdicts verdicts, got $completed completed and $verdicts verdicts" >&2
  fi
fi
exit "$status"
