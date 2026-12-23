#!/bin/sh
# Exercises the parallel runner against real compiled Go tests in a throwaway
# module. All cases share one invocation so the runner must continue after each
# kind of process failure.
set -eu

root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-test-runner.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM

mkdir "$work/scripts"
cp "$root/scripts/test-parallel.sh" "$work/scripts/test-parallel.sh"
cat >"$work/go.mod" <<'EOF'
module runnercheck

go 1.26
EOF
cat >"$work/runner_test.go" <<'EOF'
package runnercheck

import (
	"os"
	"testing"
)

func record(t *testing.T) {
	t.Helper()
	f, err := os.OpenFile(os.Getenv("RUNNER_LEDGER"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(t.Name() + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestPass(t *testing.T) { record(t) }
func TestFail(t *testing.T) { record(t); t.Fatal("intentional failure") }
func TestPanic(t *testing.T) { record(t); panic("intentional panic") }
func TestEarlyExit(t *testing.T) { record(t); os.Exit(0) }
EOF

ledger=$work/ledger
output=$work/output
if (cd "$work" && RUNNER_LEDGER=$ledger JOBS=2 sh scripts/test-parallel.sh) >"$output" 2>&1; then
	echo "parallel runner accepted failing processes" >&2
	exit 1
fi
for name in TestPass TestFail TestPanic TestEarlyExit; do
	if [ "$(grep -cx "$name" "$ledger" || true)" -ne 1 ]; then
		echo "$name did not run exactly once" >&2
		exit 1
	fi
done
grep -q 'failed tests:.*TestFail' "$output"
grep -q 'failed tests:.*TestPanic' "$output"
grep -q 'failed tests:.*TestEarlyExit' "$output"
grep -q 'expected 4 tests and verdicts' "$output"
