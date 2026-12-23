#!/bin/sh
# Runs the Go tests whose names begin with the given words, such as
# TestFullNight. go test -run alone passes when a name fits no test, so every
# word has to fit at least one. -race as the first word adds the race detector.
set -eu

GO=${GO:-go}
TESTARGS=${TESTARGS:-}
race=
if [ "${1:-}" = "-race" ]; then
	race=-race
	shift
fi
if [ $# -eq 0 ]; then
	echo "Name the tests, such as: make test-only TESTS=\"TestFullNight\"" >&2
	exit 2
fi

names=$($GO test -mod=vendor $race -list '.*' . | grep -E '^(Test|Benchmark|Example|Fuzz)')
pattern=
benchmarks=
for word in "$@"; do
	case $word in
	*[!A-Za-z0-9_]*)
		echo "$word: a test name has only letters, digits and _" >&2
		exit 2
		;;
	esac
	if ! printf '%s\n' "$names" | grep -q "^$word"; then
		echo "$word: no test begins with this name" >&2
		exit 1
	fi
	pattern="$pattern${pattern:+|}$word"
	case $word in Benchmark*) benchmarks=yes ;; esac
done

if [ -n "$benchmarks" ]; then
	exec $GO test -mod=vendor -count=1 -v $race $TESTARGS -run "^($pattern)" -bench "^($pattern)" .
fi
exec $GO test -mod=vendor -count=1 -v $race $TESTARGS -run "^($pattern)" .
