#!/usr/bin/env bash
# Builds NightAgent and serves it for the QA pass (docs/PR-QA.md), the way an install runs it, but in a
# sandbox: the repository's fakes are its harness (testdata/fake-claude) and report model
# (testdata/fake-vllm), its share is a temporary folder with a few sample prompts, and it serves /night/
# behind a login whose password is made for this run.
#   scripts/pr-qa/serve.sh build   build this checkout into build/pr-qa/app (programs, templates, prompts)
#   scripts/pr-qa/serve.sh start   serve build/pr-qa/app, wait until it answers, write build/pr-qa/server.json
#   scripts/pr-qa/serve.sh stop    stop it and remove its temporary folder
# PR_QA_SANDBOX picks where the app runs:
#   host    (default) on this machine, on 127.0.0.1, with an empty environment
#   docker  in two containers on a Docker network without internet access, as the uid of the caller,
#           with no capabilities and a read-only system. CI runs the app of a pull request like this,
#           in the job that holds the agent's credential, so that the app can neither read nor send it.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
state=$root/build/pr-qa
app=$state/app
server_file=$state/server.json
pids_file=$state/server.pids
dir_file=$state/server.dir
containers_file=$state/server.containers
sandbox=${PR_QA_SANDBOX:-host}
BASE_PATH=/night
USERNAME=qa
READY_SECONDS=20
STOP_SECONDS=5
PROGRAMS=(nightagent fake-claude fake-vllm)
# Node runs NightAgent's recurring scripts. Pinned by digest; update it with a run on a pull request.
IMAGE=node:24-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202
# Inside the containers, which share one network namespace.
APP_PORT=8080
MODEL_PORT=8081

die() {
  echo "pr-qa serve: $*" >&2
  exit 2
}

build() {
  mkdir -p "$state"
  echo "pr-qa serve: building NightAgent and the fakes"
  if ! make -C "$root" build fixtures >"$state/build.log" 2>&1; then
    tail -n 40 "$state/build.log" >&2
    die "the build failed; see build/pr-qa/build.log"
  fi
  rm -rf "$app"
  mkdir -p "$app/bin" "$app/inbox"
  for program in "${PROGRAMS[@]}"; do cp "$root/build/$program" "$app/bin/"; done
  cp -R "$root/templates" "$app/templates"
  cp "$root"/testdata/pr-qa/inbox/*.md "$app/inbox/"
  echo "pr-qa serve: built into build/pr-qa/app"
}

# check_app makes sure that the app folder, which CI downloads from the pull request's run, holds the
# programs and nothing that points elsewhere. Its programs only ever run in the sandbox.
check_app() {
  [ -d "$app" ] || die "build/pr-qa/app is missing; run scripts/pr-qa/serve.sh build first"
  if [ -n "$(find "$app" -type l -print -quit)" ]; then die "build/pr-qa/app holds a symbolic link"; fi
  for program in "${PROGRAMS[@]}"; do
    [ -f "$app/bin/$program" ] || die "build/pr-qa/app/bin/$program is missing"
    chmod 0755 "$app/bin/$program" # an artifact does not keep the mode
  done
  [ -d "$app/templates" ] || die "build/pr-qa/app/templates is missing"
}

free_port() {
  node -e 'const s = require("node:net").createServer(); s.listen(0, "127.0.0.1", () => { process.stdout.write(String(s.address().port)); s.close(); });'
}

# launch NAME COMMAND... starts a program of the sandbox on this machine in the background with only
# the variables it needs, and records its process id.
launch() {
  local name=$1
  shift
  env -i PATH="$PATH" HOME="$dir/home" TMPDIR="$dir/tmp" LANG=C.UTF-8 FAKE_CLAUDE_STATE="$dir/fake-claude" \
    nohup "$@" >"$state/$name.log" 2>&1 </dev/null &
  echo $! >>"$pids_file"
}

# contain NAME NETWORK COMMAND... starts a program of the sandbox in a container, and records it.
contain() {
  local name=$1 network=$2
  shift 2
  echo "$name" >>"$containers_file"
  docker run --detach --init --name "$name" --network "$network" \
    --user "$(id -u):$(id -g)" --read-only --cap-drop ALL --security-opt no-new-privileges \
    --pids-limit 512 --memory 2g \
    --env HOME="$dir/home" --env TMPDIR="$dir/tmp" --env LANG=C.UTF-8 --env FAKE_CLAUDE_STATE="$dir/fake-claude" \
    --volume "$dir:$dir" --volume "$app:$app:ro" --workdir "$dir" \
    "$IMAGE" "$@" >/dev/null
}

# config prints the settings file. JSON is YAML, so the service reads it as it is.
config() {
  local bind=$1 port=$2 model_port=$3 password=$4
  cat <<EOF
{
  "schedule": {"days": [], "stop_after": ""},
  "recurring": {"enabled": true, "scripts_enabled": true, "scan_interval": "1s"},
  "budget": {"retry_minutes": 0.005, "max_retries": 0},
  "harness": {"command": ["$app/bin/fake-claude", "-p", "{prompt}"], "timeout": "30s"},
  "report": {"url": "http://127.0.0.1:$model_port", "model": "qa-model", "retry_interval": "250ms"},
  "server": {"bind": "$bind", "port": $port, "base_path": "$BASE_PATH", "username": "$USERNAME", "password": "$password"}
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

# serve_host starts the app on this machine and prints its address.
serve_host() {
  local password=$1 port model_port
  port=$(free_port)
  model_port=$(free_port)
  (umask 077 && config 127.0.0.1 "$port" "$model_port" "$password" >"$dir/nightagent.yaml")
  launch fake-vllm "$app/bin/fake-vllm" -address "127.0.0.1:$model_port"
  launch nightagent "$app/bin/nightagent" -config "$dir/nightagent.yaml" serve
  echo "127.0.0.1:$port"
}

# serve_docker starts the app in containers and prints its address, the first container's on the
# network: an internal network has no published ports, and no way out.
serve_docker() {
  local password=$1 name network address
  command -v docker >/dev/null || die "docker is not installed (PR_QA_SANDBOX=docker)"
  name=$(basename "$dir" | tr 'A-Z.' 'a-z-')
  network=$name
  docker pull --quiet "$IMAGE" >/dev/null
  echo "$network" >"$state/server.network"
  docker network create --internal "$network" >/dev/null
  (umask 077 && config 0.0.0.0 "$APP_PORT" "$MODEL_PORT" "$password" >"$dir/nightagent.yaml")
  # Readable by the containers, which run as the same uid, and by nobody else.
  chmod 0700 "$dir"
  contain "$name-model" "$network" "$app/bin/fake-vllm" -address "127.0.0.1:$MODEL_PORT"
  contain "$name-app" "container:$name-model" "$app/bin/nightagent" -config "$dir/nightagent.yaml" serve
  address=$(docker inspect --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name-model")
  [ -n "$address" ] || die "the app's container has no address"
  echo "$address:$APP_PORT"
}

start() {
  if [ -f "$pids_file" ] || [ -f "$containers_file" ]; then
    die "NightAgent is already running for QA; run scripts/pr-qa/serve.sh stop first"
  fi
  case $sandbox in host | docker) ;; *) die "PR_QA_SANDBOX must be host or docker" ;; esac
  command -v node >/dev/null || die "node is not installed"
  check_app
  dir=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-qa.XXXXXX")
  echo "$dir" >"$dir_file"
  mkdir -p "$dir/share/inbox" "$dir/home" "$dir/tmp" "$dir/fake-claude"
  # Next to the settings, as installed, so Settings shows no path of this machine for them.
  cp -R "$app/templates" "$dir/templates"
  if compgen -G "$app/inbox/*.md" >/dev/null; then
    cp "$app"/inbox/*.md "$dir/share/inbox/"
  else
    echo "pr-qa serve: warning: build/pr-qa/app/inbox holds no sample prompts" >&2
  fi
  # Not a secret: a throwaway login for a server that lives as long as this run, in the sandbox.
  local password address
  password=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
  address=$("serve_$sandbox" "$password")
  if ! wait_until_ready "http://$address/healthz"; then
    logs
    tail -n 40 "$state/nightagent.log" >&2
    stop >/dev/null
    die "NightAgent did not answer within $READY_SECONDS s; see build/pr-qa/nightagent.log"
  fi
  (umask 077 && printf '{"url": "http://%s%s/", "username": "%s", "password": "%s"}\n' \
    "$address" "$BASE_PATH" "$USERNAME" "$password" >"$server_file")
  echo "pr-qa serve: NightAgent answers at http://$address$BASE_PATH/ ($sandbox)"
}

# logs copies what the containers printed into the logs that the host sandbox writes.
logs() {
  [ -f "$containers_file" ] || return 0
  local name
  while read -r name; do
    docker logs "$name" >"$state/${name##*-}.log" 2>&1 || true
  done <"$containers_file"
  [ ! -f "$state/app.log" ] || mv "$state/app.log" "$state/nightagent.log"
  [ ! -f "$state/model.log" ] || mv "$state/model.log" "$state/fake-vllm.log"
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
  if [ -f "$containers_file" ]; then
    logs
    while read -r name; do docker rm --force "$name" >/dev/null 2>&1 || true; done <"$containers_file"
    rm -f "$containers_file"
  fi
  if [ -f "$state/server.network" ]; then
    docker network rm "$(cat "$state/server.network")" >/dev/null 2>&1 || true
    rm -f "$state/server.network"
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
  build) build ;;
  start) start ;;
  stop) stop ;;
  *) die "usage: scripts/pr-qa/serve.sh build|start|stop" ;;
esac
