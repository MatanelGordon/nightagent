#!/usr/bin/env bash
# The Codex adapter of the QA pass (docs/PR-QA.md):
#   scripts/pr-qa/agents/codex.sh BRIEF REPORT
# Runs codex exec on the brief in its workspace-write sandbox, in the pull request's files (PR_QA_SOURCE,
# default this checkout) with build/pr-qa writable for the screenshots, and writes its last message,
# the report, to REPORT. The sandbox needs network access only so that the browser helper reaches Chrome on
# 127.0.0.1 (Codex cannot allow loopback alone); the browser itself cannot reach other hosts. The
# commands Codex runs get only the basic variables (PATH, HOME and the like), never a credential.
# Credentials: OPENAI_API_KEY or CODEX_API_KEY (CI), or the local login of codex.
# PR_QA_MODEL picks the model, PR_QA_CODEX is the command (default codex).
set -euo pipefail

[ $# -eq 2 ] || {
  echo "usage: $0 BRIEF REPORT" >&2
  exit 2
}
brief=$1
report=$2
root=$(cd "$(dirname "$0")/../../.." && pwd)
state=$root/build/pr-qa
source_dir=${PR_QA_SOURCE:-$root}
codex=${PR_QA_CODEX:-codex}
command -v "$codex" >/dev/null || {
  echo "pr-qa: $codex is not installed (npm install --global @openai/codex)" >&2
  exit 2
}

# codex exec reads an API key from CODEX_API_KEY.
if [ -z "${CODEX_API_KEY:-}" ] && [ -n "${OPENAI_API_KEY:-}" ]; then
  export CODEX_API_KEY=$OPENAI_API_KEY
fi
unset OPENAI_API_KEY

args=(
  exec
  --cd "$source_dir"
  --add-dir "$state"
  --skip-git-repo-check
  --sandbox workspace-write
  --ephemeral
  --color never
  --output-last-message "$report"
  -c sandbox_workspace_write.network_access=true
  -c shell_environment_policy.inherit=core
)
if [ -n "${PR_QA_MODEL:-}" ]; then args+=(--model "$PR_QA_MODEL"); fi

rm -f "$report"
status=0
"$codex" "${args[@]}" - <"$brief" >"$state/agent.log" 2>&1 || status=$?
printf '{"version": "%s"}\n' "$("$codex" --version 2>/dev/null || echo codex)" >"$state/usage.json"
exit "$status"
