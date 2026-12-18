#!/bin/sh
set -eu
archive=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
if [ "$(uname -s)" != Linux ]; then
  echo 'Linux is required to run the packaged binaries and installer.' >&2
  exit 1
fi
temp=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-offline.XXXXXX")
model=
agent=
cleanup() {
  [ -z "$agent" ] || kill "$agent" 2>/dev/null || :
  [ -z "$model" ] || kill "$model" 2>/dev/null || :
  wait 2>/dev/null || :
  rm -rf "$temp"
}
trap cleanup EXIT HUP INT TERM
"$archive/install.sh" --prefix "$temp/install" --no-systemd
"$archive/install.sh" --prefix "$temp/install" --no-systemd
bin="$temp/install/bin"
config="$temp/install/config/nightagent.yaml"
cat > "$config" <<CFG
schedule:
  days: []
  stop_after: ''
budget:
  retry_minutes: 0.005
  backoff: 30ms
  max_retries: 1
chains:
  max_parallel_chains: 3
harness:
  command: [$bin/fake-claude, -p, '{prompt}']
  timeout: 10s
server:
  bind: 127.0.0.1
  port: ${NIGHTAGENT_SMOKE_PORT:-18080}
CFG
export VLLM_URL="http://127.0.0.1:${NIGHTAGENT_SMOKE_VLLM_PORT:-18991}"
export VLLM_MODEL=offline-test
export VLLM_TOKEN=''
export FAKE_CLAUDE_STATE="$temp"
"$bin/fake-vllm" -address "${VLLM_URL#http://}" >"$temp/vllm.log" 2>&1 &
model=$!
sleep 1
"$bin/nightagent" -config "$config" doctor
mkdir -p "$temp/install/config/share/inbox"
cp "$archive"/testdata/sample-night/*.md "$temp/install/config/share/inbox/"
"$bin/nightagent" -config "$config" run-now
"$bin/nightagent" -config "$config" diagnostics > "$temp/diagnostics.json"
root="$temp/install/config/share"
find "$root/responses" -name 'index.html' | grep -q .
grep -q '"status": "skipped"' "$root"/results/*/.state/run.json
grep -q '"waits": 2' "$root"/results/*/.state/run.json
grep -q 'resuming: true' "$root"/results/*/.state/1a-budget.md.log
grep -q 'data:font/woff2;base64,' "$root"/responses/*/1a-budget.html
test -f "$root"/responses/*/1c-long.html
"$bin/nightagent" -config "$config" serve >"$temp/nightagent.log" 2>&1 &
agent=$!
sleep 1
curl --noproxy '*' -fsS "http://127.0.0.1:${NIGHTAGENT_SMOKE_PORT:-18080}/healthz" | grep -q '"ok"'
night=$(basename "$root"/responses/*)
for page in "$night/" "$night/index.html" "$night/1a-budget.html"; do
  curl --noproxy '*' -fsS -D "$temp/headers" -o /dev/null "http://127.0.0.1:${NIGHTAGENT_SMOKE_PORT:-18080}/responses/$page"
  grep -qi '^content-type: text/html' "$temp/headers"
done
printf '%s\n' 'Offline install, repeat installation, doctor, simulated night, report fonts, HTTP health, and report pages passed.'
