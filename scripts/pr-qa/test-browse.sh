#!/usr/bin/env bash
# Tests the browser helper on the planted pages in testdata/pr-qa/pages (docs/PR-QA.md):
#   scripts/pr-qa/test-browse.sh     (after scripts/pr-qa/run.sh --pr N --only setup)
# A clean page passes check. A page that scrolls sideways at 390 px fails it, and so does a page with a
# console error, a CSP violation, a failed request and a request to another host. click, type, wait,
# text and shot work on a small form, and open refuses other hosts.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
state=$root/build/pr-qa
pages_pid=""
failures=0

die() {
  echo "test-browse: $*" >&2
  exit 2
}

[ ! -f "$state/server.json" ] || die "a QA pass is using build/pr-qa; stop it first (scripts/pr-qa/run.sh --pr N --only stop)"
command -v python3 >/dev/null || die "python3 serves the planted pages; install it"
mkdir -p "$state"

cleanup() {
  node "$here/browse.cjs" stop >/dev/null 2>&1 || true
  if [ -n "$pages_pid" ]; then kill "$pages_pid" 2>/dev/null || true; fi
  rm -f "$state/server.json"
}
trap cleanup EXIT

browse() {
  node "$here/browse.cjs" "$@"
}

# expect STATUS PATTERN COMMAND... runs a browse command and checks its exit status and output.
expect() {
  local want=$1 pattern=$2 output status=0
  shift 2
  output=$(browse "$@" 2>&1) || status=$?
  if [ "$status" != "$want" ]; then
    echo "FAIL browse $*: exit status $status, wanted $want" >&2
    echo "$output" >&2
    failures=$((failures + 1))
  elif [ -n "$pattern" ] && ! grep -qE -- "$pattern" <<<"$output"; then
    echo "FAIL browse $*: the output does not match /$pattern/" >&2
    echo "$output" >&2
    failures=$((failures + 1))
  else
    echo "ok   browse $*"
  fi
}

# png_width FILE prints the width that the PNG header gives.
png_width() {
  od -An -tu1 -j16 -N4 "$1" | awk '{print $1 * 16777216 + $2 * 65536 + $3 * 256 + $4}'
}

port=$(node -e 'const s = require("node:net").createServer(); s.listen(0, "127.0.0.1", () => { process.stdout.write(String(s.address().port)); s.close(); });')
python3 -m http.server --bind 127.0.0.1 "$port" --directory "$root/testdata/pr-qa/pages" >"$state/pages.log" 2>&1 &
pages_pid=$!
for _ in $(seq 50); do
  if curl -fsS -o /dev/null "http://127.0.0.1:$port/clean.html" 2>/dev/null; then break; fi
  sleep 0.1
done
printf '{"url": "http://127.0.0.1:%s/"}\n' "$port" >"$state/server.json"

expect 0 'ready' start
expect 0 'title "Clean page"' open clean.html
expect 0 'no sideways scrolling' check

expect 0 '' open sideways.html
expect 1 'scrolls sideways at 390 px: it is 6[0-9]{2} px wide' check
expect 1 'div#too-wide ends at' check

expect 0 'new problem' open noisy.html
expect 1 'planted console error' check
expect 1 'CSP violation' check
expect 1 '404 GET http://127.0.0.1:[0-9]+/missing.json' check
expect 1 'request to another host' check
expect 1 'GET https://example.com/planted.png' check
expect 0 'planted console error' console

expect 0 'heading "Greeting"' open form.html
expect 0 'Filled input#name with 3' type 'Your name' 'Ada'
expect 0 'Clicked button#greet' click Greet
expect 0 'shows' wait 'Hello, Ada'
expect 0 '^Hello, Ada$' text '#out'
expect 0 'Saved build/pr-qa/shots/selftest-phone.png: 390x844' shot selftest-phone --width 390
expect 0 'Saved build/pr-qa/shots/selftest-desktop.png: 1440x900' shot selftest-desktop
expect 2 'lower-case letters' shot 'Bad Name'
expect 2 'pages of the app only' open https://example.com/
expect 1 'did not show within 1 s' wait 'Never shown' --timeout 1
expect 2 'Say which key' press

# refuses NAME ENV... checks that browse type refuses an argument that holds a credential, without
# printing the value, which is random and made here.
refuses() {
  local name=$1 value=$2 status=0 output
  shift 2
  output=$(env "$@" node "$here/browse.cjs" type 'Your name' "x $value" 2>&1) || status=$?
  if [ "$status" = 2 ] && grep -q 'holds a credential' <<<"$output"; then
    echo "ok   browse refuses $name"
  else
    echo "FAIL browse took $name: exit status $status" >&2
    failures=$((failures + 1))
  fi
}
fake=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
refuses "the value of a credential variable" "$fake" ANTHROPIC_API_KEY="$fake"
refuses "a value shaped like a key" "sk-""ant-$fake" -u ANTHROPIC_API_KEY

for name in selftest-phone:390 selftest-desktop:1440; do
  file=$state/shots/${name%:*}.png
  if [ -f "$file" ] && [ "$(png_width "$file")" = "${name#*:}" ]; then
    echo "ok   ${name%:*}.png is ${name#*:} px wide"
  else
    echo "FAIL ${name%:*}.png is missing or not ${name#*:} px wide" >&2
    failures=$((failures + 1))
  fi
done
rm -f "$state"/shots/selftest-*.png

expect 0 'closed' stop
if [ "$failures" -gt 0 ]; then
  echo "test-browse: $failures check(s) failed" >&2
  exit 1
fi
echo "test-browse: all checks passed"
