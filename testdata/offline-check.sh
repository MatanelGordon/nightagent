#!/bin/sh
set -eu
archive=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
if [ "$(uname -s)" != Linux ]; then
  echo 'Linux is required to run the packaged binaries and installer.' >&2
  exit 1
fi
seed=$(printf '%s\n' "$archive" | cksum | awk '{print $1}')
: "${NIGHTAGENT_SMOKE_PORT:=$((18080 + seed % 1000))}"
: "${NIGHTAGENT_SMOKE_VLLM_PORT:=$((19080 + seed % 1000))}"
export NIGHTAGENT_SMOKE_PORT NIGHTAGENT_SMOKE_VLLM_PORT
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
test -d "$archive/npm-cache/_cacache" || { echo 'The development archive has no npm cache.' >&2; exit 1; }
test -s "$archive/src/web/dist/index.html" || { echo 'The development archive has no built UI.' >&2; exit 1; }
set --
if [ -n "${NIGHTAGENT_OFFLINE_PROGRAM:-}" ]; then set -- --program "$NIGHTAGENT_OFFLINE_PROGRAM"; fi
"$archive/install.sh" --prefix "$temp/install" --no-systemd "$@"
"$archive/install.sh" --prefix "$temp/install" --no-systemd "$@"
bin="$temp/install/bin"
[ ! -e "$bin/fake-claude" ] && [ ! -e "$bin/fake-vllm" ] || { echo 'The installer put stand-ins for Claude or vLLM in bin/.' >&2; exit 1; }
# The release carries no Claude and no vLLM. Their stand-ins are built from its source.
sh "$archive/dev.sh" sh -eu -c 'for fake in fake-claude fake-vllm; do go build -mod=vendor -trimpath -o "build/$fake" "./testdata/$fake"; done'
fakes="$archive/src/build"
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
  command: [$fakes/fake-claude, -p, '{prompt}']
  timeout: 10s
recurring:
  enabled: true
  scripts_enabled: true
  scan_interval: 1s
server:
  bind: 127.0.0.1
  port: ${NIGHTAGENT_SMOKE_PORT:-18080}
CFG
export VLLM_URL="http://127.0.0.1:${NIGHTAGENT_SMOKE_VLLM_PORT:-18991}"
export VLLM_MODEL=offline-test
export VLLM_TOKEN=''
export FAKE_CLAUDE_STATE="$temp"
"$fakes/fake-vllm" -address "${VLLM_URL#http://}" >"$temp/vllm.log" 2>&1 &
model=$!
sleep 1
"$bin/nightagent" -config "$config" doctor
share="$temp/install/config/share"
mkdir -p "$share/inbox" "$share/scheduled"
cp -R "$archive"/examples/scheduled/* "$share/scheduled/"
# The first occurrence is at most a minute after the service starts below.
"$bin/nightagent" -config "$config" schedule add minutely -cron '* * * * *' -timezone UTC -prompt 'A recurring prompt.'
"$bin/nightagent" -config "$config" schedule list | grep -q '^minutely  *enabled'
"$bin/nightagent" -config "$config" validate
cp "$archive"/testdata/sample-night/*.md "$temp/install/config/share/inbox/"
"$bin/nightagent" -config "$config" run-now
# run-now writes the log as the service does: its start, the run and its stop.
for event in service.started run.finished service.stopped; do
  grep -qs "\"event\":\"$event\"" "$share"/logs/nightagent-*.jsonl || { echo "logs/ has no $event record." >&2; exit 1; }
done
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
curl --noproxy '*' -fsS "http://127.0.0.1:${NIGHTAGENT_SMOKE_PORT:-18080}/" > "$temp/ui.html"
grep -q '<script type="module"' "$temp/ui.html" || { echo 'The rebuilt UI did not load.' >&2; exit 1; }
night=$(basename "$(dirname "$root"/responses/*/1a-budget.html)")
# The Activity page: the state of the log, and one range of the small night with its sessions.
logs="http://127.0.0.1:${NIGHTAGENT_SMOKE_PORT:-18080}/api/logs"
curl --noproxy '*' -fsS "$logs" > "$temp/logs.json"
grep -q '"writable":true' "$temp/logs.json" || { echo 'api/logs says the log cannot be written.' >&2; cat "$temp/logs.json" >&2; exit 1; }
oldest=$(sed -n 's/.*"oldest":"\([^"]*\)".*/\1/p' "$temp/logs.json")
[ -n "$oldest" ] || { echo 'api/logs names no oldest record.' >&2; exit 1; }
curl --noproxy '*' -fsS "$logs/range?from=$oldest&app=1&steps=all" > "$temp/range.jsonl"
for want in '"state":' '"event":"run.started"' "\"run\":\"$night\"" '"event":"run.finished"' '"event":"session.'; do
  grep -q "$want" "$temp/range.jsonl" || { echo "The range of the night has no $want." >&2; exit 1; }
done
tail -n 1 "$temp/range.jsonl" | grep -q '^{"end":true' || { echo 'The range of the night has no last line.' >&2; exit 1; }
for page in "$night/" "$night/index.html" "$night/1a-budget.html"; do
  curl --noproxy '*' -fsS -D "$temp/headers" -o /dev/null "http://127.0.0.1:${NIGHTAGENT_SMOKE_PORT:-18080}/responses/$page"
  grep -qi '^content-type: text/html' "$temp/headers"
done
base="http://127.0.0.1:${NIGHTAGENT_SMOKE_PORT:-18080}/api/schedules"
curl --noproxy '*' -fsS -H 'Content-Type: application/json' "$base/preview" \
  -d '{"timezone":"UTC","schedule":{"type":"script"},"script":"console.log(new Date(Date.parse(process.env.AFTER) + 60000).toISOString())"}' | grep -q '"occurrences"'
tries=0
until grep -qs '"schedule_id": "minutely"' "$root"/results/*/.state/run.json; do
  tries=$((tries + 1))
  [ "$tries" -lt 90 ] || { echo 'The recurring prompt did not run.' >&2; cat "$temp/nightagent.log" >&2; exit 1; }
  sleep 1
done
printf '%s\n' 'Offline install, repeat installation, doctor, simulated night, its log and range, rebuilt UI, report fonts and pages, HTTP health, and a recurring prompt passed.'
