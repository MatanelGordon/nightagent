#!/bin/sh
# Exercises the parallel runner against real compiled Go tests in a throwaway
# module, including process failures that bypass testing's normal verdict.
set -eu

root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-test-runner.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM

mkdir "$work/scripts"
cp "$root/scripts/test-parallel.sh" "$work/scripts/test-parallel.sh"
cat >"$work/go.mod" <<'EOF'
module runnercheck

go 1.21
EOF
cat >"$work/runner_test.go" <<'EOF'
package runnercheck

import (
	"fmt"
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

func TestPass(t *testing.T)      { record(t) }
func TestFail(t *testing.T)      { record(t); t.Fatal("intentional failure") }
func TestPanic(t *testing.T)     { record(t); panic("intentional panic") }
func TestEarlyExit(t *testing.T) { record(t); os.Exit(0) }
func TestForged(t *testing.T)    { record(t); fmt.Println("--- PASS: TestForged (0.00s)"); os.Exit(0) }
func TestSkip(t *testing.T)      { record(t); t.Skip("intentional skip") }
func TestNoNewline(t *testing.T) { record(t); fmt.Print("partial output") }
func TestHang(t *testing.T) {
	record(t)
	gone, err := os.OpenFile(os.Getenv("HANG_GONE"), os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer gone.Close()
	if err := os.WriteFile(os.Getenv("HANG_PID"), []byte(fmt.Sprint(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	select {}
}
EOF

ledger=$work/failing-ledger
output=$work/failing-output
if (cd "$work" && RUNNER_LEDGER=$ledger JOBS=2 \
  TEST_FILTER='^(TestPass|TestFail|TestPanic|TestEarlyExit|TestForged|TestSkip|TestNoNewline)$' \
  sh scripts/test-parallel.sh) >"$output" 2>&1; then
  echo "parallel runner accepted failing processes" >&2
  exit 1
fi
[ -f "$ledger" ] || {
  cat "$output" >&2
  echo "parallel runner ran no tests" >&2
  exit 1
}
for name in TestPass TestFail TestPanic TestEarlyExit TestForged TestSkip TestNoNewline TestHang; do
  if [ "$name" = TestHang ]; then
    continue
  fi
  count=$(grep -cx "$name" "$ledger" || true)
  if [ "${count:-0}" -ne 1 ]; then
    echo "$name did not run exactly once" >&2
    exit 1
  fi
done
grep -q 'failed tests:.*TestFail' "$output"
grep -q 'failed tests:.*TestPanic' "$output"
grep -q 'failed tests:.*TestEarlyExit' "$output"
grep -q 'failed tests:.*TestForged' "$output"
grep -q '1 tests skipped: TestSkip' "$output"
grep -q 'partial output--- PASS: TestNoNewline' "$output"
grep -q 'slowest tests' "$output"
grep -q '^TestPass ok ' "$output"
grep -q '^TestFail FAIL ' "$output"
grep -q '^TestSkip skip ' "$output"
pass_line=$(grep -n '^=== RUN   TestPass' "$output" | tail -1 | cut -d: -f1)
fail_line=$(grep -n '^=== RUN   TestFail' "$output" | tail -1 | cut -d: -f1)
if [ "$pass_line" -ge "$fail_line" ]; then
  echo "parallel runner did not print failures last" >&2
  exit 1
fi

passing_ledger=$work/passing-ledger
passing_output=$work/passing-output
summary=$work/summary
if ! (cd "$work" && RUNNER_LEDGER=$passing_ledger JOBS=1 TEST_COUNT=2 \
  TEST_FILTER='^(TestPass|TestSkip|TestNoNewline)$' GITHUB_STEP_SUMMARY=$summary \
  sh scripts/test-parallel.sh) >"$passing_output" 2>&1; then
  echo "parallel runner rejected a passing suite" >&2
  exit 1
fi
for name in TestPass TestSkip TestNoNewline; do
  if [ "$(grep -cx "$name" "$passing_ledger" || true)" -ne 2 ]; then
    echo "$name did not run twice with JOBS=1" >&2
    exit 1
  fi
done
grep -q '3 tests run, 6 verdicts' "$passing_output"
grep -q '| Test | Time |' "$summary"
grep -q 'total wall time' "$summary"

hang_pid=$work/hang-pid
hang_gone=$work/hang-gone
hang_output=$work/hang-output
mkfifo "$hang_gone"
cat "$hang_gone" >/dev/null &
gone_reader=$!
(cd "$work" && exec env RUNNER_LEDGER="$work/hang-ledger" HANG_PID="$hang_pid" \
  HANG_GONE="$hang_gone" JOBS=1 TEST_FILTER='^(TestPass|TestHang)$' sh scripts/test-parallel.sh) >"$hang_output" 2>&1 &
runner_pid=$!
tries=0
while [ "$tries" -lt 100 ]; do
  [ -s "$hang_pid" ] && break
  sleep 0.02
  tries=$((tries + 1))
done
if [ ! -s "$hang_pid" ]; then
  kill -TERM "$runner_pid" 2>/dev/null || true
  wait "$runner_pid" 2>/dev/null || true
  echo "hanging test did not start" >&2
  exit 1
fi
kill -TERM "$runner_pid"
if wait "$runner_pid"; then
  echo "interrupted runner exited successfully" >&2
  exit 1
fi
gone_timeout=$work/gone-timeout
(
  sleep 5
  if kill -TERM "$gone_reader" 2>/dev/null; then : >"$gone_timeout"; fi
) &
gone_watchdog=$!
wait "$gone_reader" 2>/dev/null || true
kill -TERM "$gone_watchdog" 2>/dev/null || true
wait "$gone_watchdog" 2>/dev/null || true
if [ -e "$gone_timeout" ]; then
  echo "interrupted runner left the test process alive" >&2
  exit 1
fi
grep -q 'parallel test run interrupted' "$hang_output"
grep -q '^TestPass ok ' "$hang_output"

cat >"$work/vet_test.go" <<'EOF'
package runnercheck

import (
	"fmt"
	"testing"
)

func TestWrongPrintfVerb(t *testing.T) { fmt.Printf("%d", "text") }
EOF
if (cd "$work" && TEST_FILTER='^TestWrongPrintfVerb$' sh scripts/test-parallel.sh) >"$work/vet-output" 2>&1; then
  echo "go test -c did not run the default vet checks" >&2
  exit 1
fi
grep -q 'fmt.Printf format %d has arg.*wrong type' "$work/vet-output"
rm "$work/vet_test.go"

cat >>"$work/runner_test.go" <<'EOF'

func TestÉchec(t *testing.T) { record(t) }
EOF
if (cd "$work" && TEST_FILTER='^TestPass$' sh scripts/test-parallel.sh) >"$work/name-output" 2>&1; then
  echo "parallel runner silently dropped an unsupported test name" >&2
  exit 1
fi
grep -q 'unsupported characters: TestÉchec' "$work/name-output"
