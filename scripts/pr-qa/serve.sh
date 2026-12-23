#!/usr/bin/env bash
# Builds NightAgent from this checkout and serves it for the QA pass (docs/PR-QA.md), the way an install
# runs it, but in a sandbox: the repository's fakes are its harness (testdata/fake-claude) and report model
# (testdata/fake-vllm), its share is a temporary folder with a few sample prompts, and it listens on
# 127.0.0.1 only, under /night/, behind a login whose password is made for this run.
#   scripts/pr-qa/serve.sh start   build, start, wait until it answers, write build/pr-qa/server.json
#   scripts/pr-qa/serve.sh stop    stop it and remove its temporary folder
# The app starts with an empty environment, so no credential of the caller reaches it.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
state=$root/build/pr-qa
server_file=$state/server.json
pids_file=$state/server.pids
dir_file=$state/server.dir
BASE_PATH=/night
USERNAME=qa
READY_SECONDS=20
STOP_SECONDS=5

die() {
  echo "pr-qa serve: $*" >&2
  exit 2
}

free_port() {
  node -e 'const s = require("node:net").createServer(); s.listen(0, "127.0.0.1", () => { process.stdout.write(String(s.address().port)); s.close(); });'
}

# launch NAME COMMAND... starts a program of the sandbox in the background with only the variables it
# needs, and records its process id.
launch() {
  local name=$1
  shift
  env -i PATH="$PATH" HOME="$dir/home" TMPDIR="$dir/tmp" LANG=C.UTF-8 FAKE_CLAUDE_STATE="$dir/fake-claude" \
    nohup "$@" >"$state/$name.log" 2>&1 </dev/null &
  echo $! >>"$pids_file"
}

# config prints the settings file. JSON is YAML, so the service reads it as it is.
config() {
  local port=$1 model_port=$2 password=$3
  cat <<EOF
{
  "schedule": {"days": [], "stop_after": ""},
  "recurring": {"enabled": true, "scripts_enabled": true, "scan_interval": "1s"},
  "budget": {"retry_minutes": 0.005, "max_retries": 0},
  "harness": {"command": ["$root/build/fake-claude", "-p", "{prompt}"], "timeout": "30s"},
  "report": {"url": "http://127.0.0.1:$model_port", "model": "qa-model", "retry_interval": "250ms"},
  "server": {"bind": "127.0.0.1", "port": $port, "base_path": "$BASE_PATH", "username": "$USERNAME", "password": "$password"}
}
EOF
}

wait_until_ready() {
  local url=$1 tries=$((READY_SECONDS * 10))
  while [ "$tries" -gt 0 ]; do
    if curl -fsS -o /dev/null "$url" 2>/dev/null; then return 0; fi
    sleep 0.1
    tries=$((tries - 1))
  done
  return 1
}

start() {
  [ ! -f "$pids_file" ] || die "NightAgent is already running for QA; run scripts/pr-qa/serve.sh stop first"
  command -v node >/dev/null || die "node is not installed"
  mkdir -p "$state"
  echo "pr-qa serve: building NightAgent and the fakes"
  if ! make -C "$root" build fixtures >"$state/build.log" 2>&1; then
    tail -n 40 "$state/build.log" >&2
    die "the build failed; see build/pr-qa/build.log"
  fi
  dir=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-qa.XXXXXX")
  echo "$dir" >"$dir_file"
  mkdir -p "$dir/share/inbox" "$dir/home" "$dir/tmp" "$dir/fake-claude"
  # Next to the settings, as installed, so Settings shows no path of this machine for them.
  cp -R "$root/templates" "$dir/templates"
  cp "$root"/testdata/pr-qa/inbox/*.md "$dir/share/inbox/"
  local port model_port password
  port=$(free_port)
  model_port=$(free_port)
  # Not a secret: a throwaway login for a server that lives as long as this run, on 127.0.0.1.
  password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
  (umask 077 && config "$port" "$model_port" "$password" >"$dir/nightagent.yaml")
  launch fake-vllm "$root/build/fake-vllm" -address "127.0.0.1:$model_port"
  launch nightagent "$root/build/nightagent" -config "$dir/nightagent.yaml" serve
  if ! wait_until_ready "http://127.0.0.1:$port/healthz"; then
    tail -n 40 "$state/nightagent.log" >&2
    stop >/dev/null
    die "NightAgent did not answer within $READY_SECONDS s; see build/pr-qa/nightagent.log"
  fi
  (umask 077 && printf '{"url": "http://127.0.0.1:%s%s/", "username": "%s", "password": "%s"}\n' \
    "$port" "$BASE_PATH" "$USERNAME" "$password" >"$server_file")
  echo "pr-qa serve: NightAgent answers at http://127.0.0.1:$port$BASE_PATH/"
}

stop_pid() {
  local pid=$1 tries=$((STOP_SECONDS * 10))
  kill "$pid" 2>/dev/null || return 0
  while kill -0 "$pid" 2>/dev/null && [ "$tries" -gt 0 ]; do
    sleep 0.1
    tries=$((tries - 1))
  done
  kill -9 "$pid" 2>/dev/null || true
}

stop() {
  if [ -f "$pids_file" ]; then
    while read -r pid; do stop_pid "$pid"; done <"$pids_file"
    rm -f "$pids_file"
  fi
  if [ -f "$dir_file" ]; then
    local dir
    dir=$(cat "$dir_file")
    # Only the folder that start made.
    case $dir in */nightagent-qa.*) rm -rf "$dir" ;; esac
    rm -f "$dir_file"
  fi
  rm -f "$server_file"
  echo "pr-qa serve: stopped"
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  *) die "usage: scripts/pr-qa/serve.sh start|stop" ;;
esac
