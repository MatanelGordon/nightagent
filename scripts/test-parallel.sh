#!/bin/sh
# Compiles this package's tests once, then runs each top-level test in the next
# available worker. A process per test isolates the package globals.
set -eu

GO=${GO:-go}
JOBS=${JOBS:-$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 1)}
TEST_FILTER=${TEST_FILTER:-.*}
TEST_TIMEOUT=${TEST_TIMEOUT:-10m}
TESTARGS=${TESTARGS:-}

case $JOBS in
	''|*[!0-9]*|0)
		echo "JOBS must be a positive integer" >&2
		exit 2
		;;
esac

work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-tests.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM
binary=$work/nightagent.test
listed=$work/listed
all=$work/all
queue=$work/queue
next=$work/next
results=$work/results
queue_lock=$work/queue.lock
output_lock=$work/output.lock

# Test any non-root packages normally. The root package is compiled below, with
# the vet checks that go test enables by default, without compiling it twice.
root_package=$($GO list -mod=vendor .)
other_packages=$($GO list -mod=vendor ./... | awk -v root="$root_package" '$0 != root')
if [ -n "$other_packages" ]; then
	$GO test -mod=vendor -count=1 -v $other_packages
fi
$GO test -mod=vendor -c -o "$binary" .

"$binary" -test.list '^(Test|Example|Fuzz)' >"$all"
grep -E '^(Test|Example|Fuzz)[A-Za-z0-9_]*$' "$all" |
	grep -E "$TEST_FILTER" >"$listed" || true
if [ ! -s "$listed" ]; then
	echo "no top-level test matches TEST_FILTER=$TEST_FILTER" >&2
	exit 1
fi
cp "$listed" "$queue"
printf '%s\n' 1 >"$next"
: >"$results"

lock() {
	lock_dir=$1
	while ! mkdir "$lock_dir" 2>/dev/null; do
		:
	done
}

unlock() {
	rmdir "$1"
}

worker() {
	while :; do
		lock "$queue_lock"
		line=$(sed -n '1p' "$next")
		name=$(sed -n "${line}p" "$queue")
		if [ -n "$name" ]; then
			printf '%s\n' "$((line + 1))" >"$next"
		fi
		unlock "$queue_lock"
		[ -n "$name" ] || return 0

		out=$work/output.$line
		set +e
		# TESTARGS accepts compiled-test flags such as -test.short. Selection and
		# the ten-minute process limit remain owned by this runner.
		"$binary" $TESTARGS -test.v -test.run "^${name}\$" -test.timeout="$TEST_TIMEOUT" >"$out" 2>&1
		rc=$?
		set -e
		verdicts=$(grep -Ec "^--- (PASS|FAIL): ${name}( |$)" "$out" || true)
		verdict=$(sed -n "s/^--- \(PASS\|FAIL\): ${name}\( .*\)\{0,1\}$/\1/p" "$out")
		[ "$verdicts" -eq 1 ] || verdict=MISSING

		lock "$output_lock"
		cat "$out"
		printf '%s\t%s\t%s\t%s\n' "$name" "$rc" "$verdicts" "$verdict" >>"$results"
		unlock "$output_lock"
	done
}

workers=0
pids=
while [ "$workers" -lt "$JOBS" ]; do
	worker &
	pids="$pids $!"
	workers=$((workers + 1))
done

worker_failed=0
for pid in $pids; do
	if ! wait "$pid"; then
		worker_failed=1
	fi
done

expected=$(wc -l <"$listed" | tr -d ' ')
completed=$(wc -l <"$results" | tr -d ' ')
verdicts=$(awk -F '\t' '{ total += $3 } END { print total + 0 }' "$results")
failed=$work/failed
awk -F '\t' '$2 != 0 || $3 != 1 || $4 != "PASS" { print $1 }' "$results" >"$failed"

echo "$completed tests run"
if [ "$worker_failed" -ne 0 ] || [ "$completed" -ne "$expected" ] || [ "$verdicts" -ne "$expected" ] || [ -s "$failed" ]; then
	if [ -s "$failed" ]; then
		echo "failed tests: $(tr '\n' ' ' <"$failed" | sed 's/ $//')" >&2
	fi
	if [ "$completed" -ne "$expected" ] || [ "$verdicts" -ne "$expected" ]; then
		echo "expected $expected tests and verdicts, got $completed completed and $verdicts verdicts" >&2
	fi
	exit 1
fi
