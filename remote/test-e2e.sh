#!/bin/sh
# End-to-end test of the Docker image and remote/nightagent-ssh.
#
# It builds the image, starts a throwaway SSH server with a fake Claude Code
# (remote/testdata), runs prompts through NightAgent's API and checks what
# arrived where. It needs Docker and curl, and network access for the first
# build. It removes the containers, network, volumes and images it made; set
# NIGHTAGENT_E2E_KEEP_IMAGES=1 to keep the images for a faster second run.
#
#   sh remote/test-e2e.sh
set -eu

cd "$(dirname "$0")/.."
name=nightagent-e2e-$$
image=$name:app
remote_image=$name:remote
network=$name
app=$name-app
remote=$name-remote
share=$name-share
config=$name-config
keys=$name-keys
APP_UID=10001        # the user the image runs as
MAX_IMAGE_MB=100     # the image must stay smaller than this
STEP_TIMEOUT=90      # seconds a step may take
POLL=0.5             # seconds between checks
REMOTE_HOME=/home/agent
tmp=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-e2e.XXXXXX")
checks=0

pass() {
	checks=$((checks + 1))
	printf 'ok   %s\n' "$*"
}
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}
cleanup() {
	status=$?
	trap - EXIT INT TERM
	if [ "$status" -ne 0 ] && docker container inspect "$app" >/dev/null 2>&1; then
		printf -- '--- last lines of the NightAgent container log\n' >&2
		docker logs "$app" 2>&1 | tail -n 40 >&2
	fi
	# Best effort: some of these may never have been created.
	docker rm -f "$app" "$remote" >/dev/null 2>&1 || :
	docker network rm "$network" >/dev/null 2>&1 || :
	docker volume rm "$share" "$config" "$keys" >/dev/null 2>&1 || :
	if [ "${NIGHTAGENT_E2E_KEEP_IMAGES:-}" != 1 ]; then
		docker image rm "$image" "$remote_image" >/dev/null 2>&1 || :
	fi
	rm -rf "$tmp"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

build() { # build LOG ARGS...: docker build, with its output only on failure
	log=$tmp/$1
	shift
	docker build "$@" >"$log" 2>&1 || {
		cat "$log" >&2
		die "docker build $*"
	}
}
api() { # api METHOD PATH: call NightAgent's API
	curl -fsS -X "$1" -H 'Content-Type: application/json' -d '{}' "$base$2"
}
get() { curl -fsS "$base$1"; }
in_app() { docker exec -i "$app" "$@"; }
in_remote() { docker exec -i "$remote" "$@"; }
contains() { # contains TEXT PART
	case $1 in *"$2"*) return 0 ;; esac
	return 1
}

# step_status NAME prints the status of a step of the run.
step_status() {
	json=$(get "/api/runs/$run")
	rest=${json#*"\"name\":\"$1\""}
	if [ "$rest" = "$json" ]; then
		echo missing
		return
	fi
	rest=${rest#*\"status\":\"}
	printf '%s\n' "${rest%%\"*}"
}

# wait_until DESCRIPTION COMMAND...: retry COMMAND until it succeeds.
wait_until() {
	what=$1
	shift
	tries=0
	until "$@"; do
		tries=$((tries + 1))
		[ "$tries" -lt $((STEP_TIMEOUT * 2)) ] || die "timed out waiting until $what"
		sleep "$POLL"
	done
}
step_is() { # step_is NAME STATUS
	state=$(step_status "$1")
	[ "$state" = "$2" ] && return 0
	case $state in done | failed | skipped | not_started | canceled) die "$1 ended as $state, not $2" ;; esac
	return 1
}

echo "Building the image"
# The daemon knows no nice, so the build gets the limit of scripts/heavy-lock.sh as an argument.
build image.log ${NIGHTAGENT_JOBS:+--build-arg "GOMAXPROCS=$NIGHTAGENT_JOBS"} -t "$image" .
size=$(docker image inspect -f '{{.Size}}' "$image")
[ "$((size / 1000000))" -lt "$MAX_IMAGE_MB" ] || die "the image is $((size / 1000000)) MB"
pass "the image is $((size / 1000000)) MB"
docker run --rm --entrypoint sh "$image" -c '
	for tool in claude codex copilot pi node npm npx; do
		if command -v "$tool"; then exit 1; fi
	done' || die "the image contains a harness or Node"
pass "the image has no harness and no Node"
[ "$(docker run --rm --entrypoint id "$image" -u)" = "$APP_UID" ] || die "the image does not run as user $APP_UID"
pass "the image runs as user $APP_UID"
if docker compose version >/dev/null 2>&1; then
	NIGHTAGENT_SSH_TARGET=agent@example.invalid docker compose -f docker-compose.yml config -q || die "docker-compose.yml is not valid"
	pass "docker-compose.yml is valid"
else
	echo "note docker compose is not installed, so docker-compose.yml was not checked"
fi

echo "Starting the remote machine"
build remote.log -t "$remote_image" -f remote/testdata/sshd.Dockerfile remote/testdata
docker network create "$network" >/dev/null
docker run -d --name "$remote" --network "$network" --network-alias remote "$remote_image" >/dev/null
in_remote ssh-keygen -q -t ed25519 -N '' -C nightagent-e2e -f /tmp/client
in_remote sh -c 'install -m 600 -o agent -g agent /tmp/client.pub /home/agent/.ssh/authorized_keys'
in_remote cat /tmp/client >"$tmp/id_ed25519"
in_remote rm /tmp/client /tmp/client.pub
printf '[remote]:2222 %s\n' "$(in_remote cat /etc/ssh/ssh_host_ed25519_key.pub)" >"$tmp/known_hosts"
docker volume create "$keys" >/dev/null
docker run --rm -i --user 0 --entrypoint sh -v "$keys:/ssh" "$image" \
	-c "cat >/ssh/id_ed25519 && chown $APP_UID:$APP_UID /ssh/id_ed25519 && chmod 600 /ssh/id_ed25519" <"$tmp/id_ed25519"
docker run --rm -i --user 0 --entrypoint sh -v "$keys:/ssh" "$image" \
	-c 'cat >/ssh/known_hosts && chmod 644 /ssh/known_hosts' <"$tmp/known_hosts"

echo "Starting NightAgent"
docker run -d --name "$app" --network "$network" -p 127.0.0.1::8080 \
	--cap-drop ALL --security-opt no-new-privileges \
	-v "$share:/share" -v "$config:/config" -v "$keys:/ssh:ro" \
	-e NIGHTAGENT_SSH_TARGET=agent@remote \
	-e NIGHTAGENT_SSH_PORT=2222 \
	-e NIGHTAGENT_SSH_IDENTITY=/ssh/id_ed25519 \
	-e NIGHTAGENT_SSH_KNOWN_HOSTS=/ssh/known_hosts \
	-e NIGHTAGENT_SCHEDULE_DAYS='[]' \
	-e NIGHTAGENT_CHAINS_MAX_PARALLEL_CHAINS=3 \
	"$image" >/dev/null
port=$(docker port "$app" 8080/tcp | head -n 1)
base=http://127.0.0.1:${port##*:}
healthy() { get /healthz >/dev/null 2>&1; }
wait_until "NightAgent answers" healthy
pass "NightAgent started with the image's own configuration"
in_app sh -c 'cd /config/templates && [ -s settings_assistant.txt ] && [ -s logs-chat.txt ]' || die "a new /config volume has no templates"
pass "a new /config volume has the templates of the image"

test_answer=$(api POST /api/test/harness)
contains "$test_answer" E2E-FINAL-ANSWER || die "Test harness answered: $test_answer"
[ -n "$(in_remote ls "$REMOTE_HOME/nightagent/manual")" ] || die "Test harness did not use a manual folder"
pass "Test harness works through SSH without a run"

name_a="1a-quote's \$HOME.md"
folder_a="1a-quote's \$HOME"
cat >"$tmp/prompt-a" <<'EOF'
Keep "double" and 'single' quotes, $HOME, ${PATH}, `uname -a` and $(id) as they are.
A second line with a backslash \, a tab	, Unicode שלום 🌙 and a trailing space
- a line that starts with a dash
EOF
printf -- '---\nmax_retries: 0\n---\n[FAIL] This step fails on the remote machine.\n' >"$tmp/prompt-b"
printf -- '---\nmax_retries: 0\n---\n[HANG] This step runs until it is canceled.\n' >"$tmp/prompt-c"
in_app sh -c 'cat >"/share/inbox/$1"' sh "$name_a" <"$tmp/prompt-a"
in_app sh -c 'cat >/share/inbox/1b-fail.md' <"$tmp/prompt-b"
in_app sh -c 'cat >/share/inbox/1c-hang.md' <"$tmp/prompt-c"

echo "Running three prompts"
created=$(api POST /api/runs)
run=${created#*\"id\":\"}
run=${run%%\"*}
[ -n "$run" ] && [ "$run" != "$created" ] || die "no run was created: $created"
pass "run $run started through the API"

wait_until "$name_a is done" step_is "$name_a" "done"
in_remote cat "$REMOTE_HOME/nightagent/$run/$folder_a/received-prompt.txt" >"$tmp/received-a"
cmp "$tmp/prompt-a" "$tmp/received-a" || die "the remote harness received another prompt"
pass "the remote harness received the prompt byte for byte"
[ "$(in_remote cat "$REMOTE_HOME/nightagent/$run/$folder_a/working-folder.txt")" = "$REMOTE_HOME/nightagent/$run/$folder_a" ] ||
	die "the remote harness did not run in its step folder"
pass "the remote harness ran in its own step folder"
contains "$(in_app cat "/share/results/$run/.state/$name_a.log")" FAKE-REMOTE-SESSION-OUTPUT || die "the session output is not in the step log"
[ "$(in_app cat "/share/results/$run/$folder_a.md")" = E2E-FINAL-ANSWER ] || die "the answer is not in results"
pass "the session output reached the step log and the answer"
results_a=/share/results/$run/$folder_a
[ "$(in_app cat "$results_a/notes/made-by-agent.txt")" = 'made by the fake harness' ] || die "the agent's file is not in the results folder"
in_app cat "$results_a/received-prompt.txt" >"$tmp/copied-a"
cmp "$tmp/prompt-a" "$tmp/copied-a" || die "a copied file changed on the way back"
pass "the files the agent made are in $results_a"
in_app sh -c '[ ! -e "$1" ] && [ ! -L "$1" ]' sh "$results_a/outside-link" || die "a symbolic link was copied back"
in_app sh -c '[ -d "$1" ] && [ -w "$1" ] && [ ! -e "$1/link" ] && [ ! -L "$1/link" ]' sh "$results_a/locked" ||
	die "a link in a read-only folder was copied back, or the folder stayed read-only"
pass "symbolic links are not copied back, also from a read-only folder"
in_app sh -c '[ -z "$(find "$1" -name ".nightagent-ssh.*")" ]' sh "/share/results/$run" || die "a temporary folder was left in results"
pass "copying back leaves no temporary folder"

wait_until "1b-fail.md has failed" step_is 1b-fail.md failed
log_b=$(in_app cat "/share/results/$run/.state/1b-fail.md.log")
contains "$log_b" 'exit status 7' || die "the remote exit code is not in the step log"
contains "$log_b" '[stderr] the fake harness fails on purpose' || die "the remote error output is not in the step log"
pass "a remote exit code of 7 failed the step"
[ "$(in_app cat "/share/results/$run/1b-fail/notes/made-by-agent.txt")" = 'made by the fake harness' ] ||
	die "the files of the failed step were not copied back"
pass "the files of the failed step came back too"

hanging() { in_remote pgrep -f 'runs until it is canceled' >/dev/null; }
wait_until "1c-hang.md runs on the remote machine" hanging
log_c() { contains "$(in_app cat "/share/results/$run/.state/1c-hang.md.log")" FAKE-REMOTE-SESSION-OUTPUT; }
wait_until "the output of the running step streams in" log_c
pass "the output of a running step streams into the step log"
api POST "/api/runs/$run/1c-hang.md/cancel" >/dev/null
wait_until "1c-hang.md is canceled" step_is 1c-hang.md canceled
remote_idle() { ! in_remote pgrep -u agent >/dev/null; }
wait_until "nothing runs on the remote machine" remote_idle
pass "canceling the step stopped the remote harness"

echo "e2e passed: $checks checks"
