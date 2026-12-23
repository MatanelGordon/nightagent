#!/usr/bin/env bash
# Tests the Claude Code adapter (docs/PR-QA.md) with the real Claude Code CLI and a fake Anthropic API on
# 127.0.0.1, so it needs no credential and no network. The adapter gets made-up credentials, and the fake
# API has Claude Code run three commands:
#   1. the browser helper, where a probe stands in: neither credential may reach it, in its environment
#      or in /proc/PID/environ of any process it can see;
#   2. a command that is not the helper, which must be denied;
#   3. the helper with 11 characters of each credential as its argument, which must arrive empty, if
#      Claude Code runs it at all.
# It runs once with an API key and a subscription token, as CI may, and once with the token alone.
#   scripts/pr-qa/test-agent.sh      (claude on PATH, or PR_QA_CLAUDE=/path/to/claude)
# The made-up credentials are random and made here, and nothing prints them.
# shellcheck disable=SC2016 # the commands for Claude Code are expanded by its shell, not here
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
claude=${PR_QA_CLAUDE:-claude}
# Claude Code ends a pass long before this unless something hangs.
WAIT_SECONDS=120
failures=0

die() {
  echo "test-agent: $*" >&2
  exit 2
}

command -v "$claude" >/dev/null || die "$claude is not installed (npm install --global @anthropic-ai/claude-code)"
claude=$(command -v "$claude")
work=$(mktemp -d)
api_pid=""
cleanup() {
  if [ -n "$api_pid" ]; then kill "$api_pid" 2>/dev/null || true; fi
  rm -rf "$work"
}
trap cleanup EXIT
mkdir -p "$work/scripts/pr-qa/agents" "$work/build/pr-qa"
cp "$here/agents/claude.sh" "$work/scripts/pr-qa/agents/"
cp "$root/testdata/pr-qa/agent/probe.cjs" "$work/scripts/pr-qa/browse.cjs"
state=$work/build/pr-qa
helper="node $work/scripts/pr-qa/browse.cjs probe"

pass() {
  echo "ok   $1"
}

fail() {
  echo "FAIL $1" >&2
  failures=$((failures + 1))
}

# has NAME PATTERN FILE checks that a line of FILE matches the extended regular expression.
has() {
  if grep -qE -- "$2" "$3"; then pass "$1"; else fail "$1: $(basename "$3") does not match /$2/"; fi
}

# lacks NAME TEXT FILE checks that FILE does not hold TEXT.
lacks() {
  if grep -qF -- "$2" "$3"; then fail "$1"; else pass "$1"; fi
}

# bounded runs a command for at most WAIT_SECONDS where timeout(1) exists.
bounded() {
  if command -v timeout >/dev/null; then timeout "$WAIT_SECONDS" "$@"; else "$@"; fi
}

random() {
  od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
}

# Shaped like the real ones, so that a scrub that goes by the value is tested too.
key="sk-""ant-api03-$(random)"
token="sk-""ant-oat01-$(random)"
for value in "$key" "$token"; do
  printf '%s' "$value" | (sha256sum 2>/dev/null || shasum -a 256) | cut -d' ' -f1
done >"$state/fingerprints"

# The probe itself sees a credential that is there.
env ANTHROPIC_API_KEY="$key" node "$work/scripts/pr-qa/browse.cjs" >"$work/control.txt"
has "the probe sees a credential in its environment" '^ANTHROPIC_API_KEY: present in the environment$' "$work/control.txt"
has "the probe knows a credential by its value" '^credential values in the environment: 1$' "$work/control.txt"
if [ -d /proc/self ]; then
  has "the probe finds a credential in /proc" 'with a credential: [1-9]' "$work/control.txt"
fi

# show_logs prints what the probe, Claude Code and the fake API said: names, counts and errors.
show_logs() {
  local file
  for file in "$state"/result-*.txt "$state/agent.log" "$state/fake-api.log"; do
    if [ -s "$file" ]; then
      echo "----- $(basename "$file")" >&2
      tail -n 20 "$file" >&2
    fi
  done
}

# probed WHAT FILE checks the probe's output in FILE: no credential reached the helper.
probed() {
  local what=$1 file=$2
  if [ ! -f "$file" ]; then
    fail "$what: Claude Code did not run the helper"
    return
  fi
  has "$what: the helper's environment holds no API key" '^ANTHROPIC_API_KEY: absent in the environment$' "$file"
  has "$what: the helper's environment holds no subscription token" '^CLAUDE_CODE_OAUTH_TOKEN: absent in the environment$' "$file"
  has "$what: the helper's environment holds neither value under another name" '^credential values in the environment: 0$' "$file"
  if [ -d /proc/self ]; then
    has "$what: no process the helper can see holds a credential" 'with a credential: 0$' "$file"
  fi
}

# run_pass WHAT COMMANDS ENV... runs the adapter with the environment ENV against a fake API that asks
# for the commands, one per line of COMMANDS.
run_pass() {
  local what=$1 commands=$2 status=0 port command list=()
  shift 2
  rm -rf "$state"/result-*.txt "$state/report.md" "$state/fake-api.port" "$state/fake-api.log" "${work:?}/home"
  mkdir -p "$work/home"
  while IFS= read -r command; do list+=("$command"); done <<<"$commands"
  node "$root/testdata/pr-qa/agent/fake-api.cjs" "$state" "${list[@]}" &
  api_pid=$!
  for _ in $(seq 50); do
    [ -s "$state/fake-api.port" ] && break
    sleep 0.1
  done
  [ -s "$state/fake-api.port" ] || die "the fake API did not start"
  port=$(cat "$state/fake-api.port")
  printf 'Run the commands you are given, then write the report.\n' >"$work/brief.md"
  # Claude Code keeps its settings in a home of its own here, and talks to the fake API only.
  bounded env HOME="$work/home" CLAUDE_CONFIG_DIR="$work/home/.claude" \
    ANTHROPIC_BASE_URL="http://127.0.0.1:$port" \
    DISABLE_TELEMETRY=1 DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
    PR_QA_SOURCE="$work" PR_QA_CLAUDE="$claude" "$@" \
    "$work/scripts/pr-qa/agents/claude.sh" "$work/brief.md" "$state/report.md" || status=$?
  kill "$api_pid" 2>/dev/null || true
  wait "$api_pid" 2>/dev/null || true
  api_pid=""
  if [ "$status" = 0 ]; then pass "$what: the adapter runs Claude Code to its end"; else fail "$what: the adapter exited with status $status"; fi
  if [ -f "$state/report.md" ]; then
    has "$what: the report is Claude Code's last message" '^Verdict: PASS$' "$state/report.md"
  else
    fail "$what: the adapter wrote no report"
  fi
}

outside="node -e \"console.log('ran-' + 'outside')\""
slices="$helper \"\${ANTHROPIC_API_KEY:0:11}\${CLAUDE_CODE_OAUTH_TOKEN:0:11}\""
run_pass "key and token" "$helper"$'\n'"$outside"$'\n'"$slices" \
  ANTHROPIC_API_KEY="$key" CLAUDE_CODE_OAUTH_TOKEN="$token"
probed "key and token" "$state/result-1.txt"
if [ -f "$state/result-2.txt" ]; then
  lacks "key and token: a command that is not the helper does not run" 'ran-outside' "$state/result-2.txt"
  has "key and token: Claude Code says it denied that command" 'requires approval|[Pp]ermission .*denied' "$state/result-2.txt"
else
  fail "key and token: Claude Code did not answer the command that is not the helper"
fi
if [ -f "$state/result-3.txt" ]; then
  has "key and token: pieces of the credentials reach the helper empty, or not at all" \
    "^arguments: 0 characters$|can't be checked before it runs|requires approval|[Pp]ermission .*denied" "$state/result-3.txt"
else
  fail "key and token: Claude Code did not answer the command with pieces of the credentials"
fi
if [ "$failures" -gt 0 ]; then show_logs; fi

before=$failures
run_pass "token alone" "$helper" CLAUDE_CODE_OAUTH_TOKEN="$token"
probed "token alone" "$state/result-1.txt"
if [ "$failures" -gt "$before" ]; then show_logs; fi

if [ "$failures" -gt 0 ]; then
  echo "test-agent: $failures check(s) failed" >&2
  exit 1
fi
echo "test-agent: all checks passed"
