#!/usr/bin/env bash
# Tests the browser helper on the planted pages in testdata/pr-qa/pages (docs/PR-QA.md):
#   scripts/pr-qa/test-browse.sh     (after scripts/pr-qa/run.sh --pr N --only setup)
# A clean page passes check. A page that scrolls sideways at 390 px fails it, and so does a page with a
# console error, a CSP violation, a failed request and a request to another host. A page that fetches
# from an IP literal and opens a WebSocket to one reaches nothing, and check reports both. click, type,
# wait, text and shot work on a small form, open refuses other hosts, and the helper refuses a
# credential, or a piece of one, in an argument.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
state=$root/build/pr-qa
pages_pid=""
leak_pid=""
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
  if [ -n "$leak_pid" ]; then kill "$leak_pid" 2>/dev/null || true; fi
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

# serve ADDRESS LOG serves the planted pages on ADDRESS and a free port, and leaves the port in
# served_port and the server's process id in served_pid.
serve() {
  local address=$1 log=$2 port
  port=$(node -e 'const s = require("node:net").createServer(); s.listen(0, process.argv[1], () => { process.stdout.write(String(s.address().port)); s.close(); });' "$address")
  python3 -m http.server --bind "$address" "$port" --directory "$root/testdata/pr-qa/pages" >"$log" 2>&1 &
  served_pid=$!
  for _ in $(seq 50); do
    if curl -fsS -o /dev/null "http://$address:$port/clean.html" 2>/dev/null; then
      served_port=$port
      return 0
    fi
    sleep 0.1
  done
  die "python3 does not serve the planted pages on $address"
}

serve 127.0.0.1 "$state/pages.log"
port=$served_port pages_pid=$served_pid
# Another loopback address, which the browser could reach if it were not kept in: the escape page aims
# at it, and its log must show none of the page's requests.
serve 127.0.0.2 "$state/leak.log"
leak_port=$served_port leak_pid=$served_pid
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

expect 0 'title "Escape page"' open "escape.html?target=127.0.0.2:$leak_port"
expect 0 'shows' wait 'fetch: blocked'
expect 0 'shows' wait 'socket: blocked'
expect 0 'shows' wait 'remote: blocked'
expect 1 "GET http://127.0.0.2:$leak_port/leak.txt" check
expect 1 "WebSocket ws://127.0.0.2:$leak_port/socket" check
expect 1 'GET http://203.0.113.5/leak.txt' check
if grep -qE 'leak\.txt|/socket' "$state/leak.log"; then
  echo "FAIL the escape page reached 127.0.0.2:" >&2
  grep -E 'leak\.txt|/socket' "$state/leak.log" >&2
  failures=$((failures + 1))
else
  echo "ok   the escape page reached no other host"
fi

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

# typed STATUS NAME VALUE ENV... types VALUE into the form with the environment ENV and checks the exit
# status: 2 for a refusal, 0 for text that went in. It never prints VALUE, which is random and made here.
typed() {
  local want=$1 name=$2 value=$3 status=0 output verb=takes
  shift 3
  output=$(env "$@" node "$here/browse.cjs" type 'Your name' "x $value" 2>&1) || status=$?
  if [ "$want" = 2 ]; then verb=refuses; fi
  if [ "$status" = "$want" ] && { [ "$want" != 2 ] || grep -q 'holds a credential' <<<"$output"; }; then
    echo "ok   browse $verb $name"
  else
    echo "FAIL browse type $name: exit status $status, wanted $want" >&2
    failures=$((failures + 1))
  fi
}
fake=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
typed 2 "the value of a credential variable" "$fake" ANTHROPIC_API_KEY="$fake"
typed 2 "a value shaped like a key" "sk-""ant-$fake" -u ANTHROPIC_API_KEY
typed 2 "the end of a credential" "${fake:7}" ANTHROPIC_API_KEY="$fake"
typed 2 "12 characters from the middle of a credential" "${fake:20:12}" ANTHROPIC_API_KEY="$fake"
typed 0 "ordinary text beside a credential" "the night shift" ANTHROPIC_API_KEY="$fake"
typed 0 "11 characters that a credential shares" "${fake:20:11}" ANTHROPIC_API_KEY="$fake"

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
