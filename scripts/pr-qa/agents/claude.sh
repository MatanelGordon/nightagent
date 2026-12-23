#!/usr/bin/env bash
# The Claude Code adapter of the QA pass (docs/PR-QA.md):
#   scripts/pr-qa/agents/claude.sh BRIEF REPORT
# Runs claude -p on the brief and writes its last message, the report, to REPORT. Claude gets Bash for
# this checkout's browser helper, by its full path, and nothing else, plus Read, Glob and Grep confined
# to the pull request's files (PR_QA_SOURCE, default this checkout) and build/pr-qa; it cannot edit
# files or reach the web, and it is denied whatever would need a permission. No credential reaches the
# commands it runs.
# Credentials: ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN (CI), or the local login of claude.
# PR_QA_MODEL picks the model, PR_QA_MAX_BUDGET_USD caps the cost (default 5), PR_QA_CLAUDE is the
# command: by default the CLI that scripts/pr-qa/agent-cli locks, once installed as CI installs it
# (npm ci --prefix scripts/pr-qa/agent-cli --ignore-scripts), else claude on PATH.
set -euo pipefail

[ $# -eq 2 ] || {
  echo "usage: $0 BRIEF REPORT" >&2
  exit 2
}
brief=$1
report=$2
scripts=$(cd "$(dirname "$0")/.." && pwd)
root=$(cd "$scripts/../.." && pwd)
state=$root/build/pr-qa
source_dir=${PR_QA_SOURCE:-$root}
# Without its install script the CLI's own bin/claude.exe stays a stub, so the native binary of this
# platform's package runs, as it came in the package that the lock file checked against its hash.
locked=("$scripts"/agent-cli/node_modules/@anthropic-ai/claude-code-*/claude)
if [ -n "${PR_QA_CLAUDE:-}" ]; then
  claude=$PR_QA_CLAUDE
elif [ ${#locked[@]} = 1 ] && [ -x "${locked[0]}" ]; then
  claude=${locked[0]}
else
  claude=claude
fi
# A permission rule cannot hold a path with spaces.
case $scripts in *[[:space:]]*)
  echo "pr-qa: the path of the checkout holds a space, which the permission rule for the helper cannot" >&2
  exit 2
  ;;
esac
command -v "$claude" >/dev/null || {
  echo "pr-qa: $claude is not installed (npm ci --prefix scripts/pr-qa/agent-cli --ignore-scripts)" >&2
  exit 2
}

# An empty variable is not a credential; leave it out so the other one, or the login, is used.
for name in ANTHROPIC_API_KEY CLAUDE_CODE_OAUTH_TOKEN; do
  if [ -z "${!name:-}" ]; then unset "$name"; fi
done
# Claude Code keeps the credential for its own requests and strips it from the commands it runs, the
# helper among them. On Linux those commands also run in their own PID namespace, so they cannot read it
# from /proc/PID/environ of Claude Code or of this script. scripts/pr-qa/test-agent.sh tests both.
# With the scrub Claude Code runs in its default permission mode, which in --print denies, as dontAsk
# does, every command that the allowed tools below do not name.
export CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1
# No CLAUDE.md, CLAUDE.local.md, .claude/rules or files they import: instructions in the pull request's
# files would outrank the brief, which treats its description as data. --restricted keeps them out
# too, but only this switch documents it. scripts/pr-qa/test-agent.sh plants such files.
export CLAUDE_CODE_DISABLE_CLAUDE_MDS=1

args=(
  --print
  --output-format stream-json
  --verbose
  # No settings, hooks or MCP servers of the machine or the pull request; the file tools stay in the
  # working folders: the pull request's files and the QA state with the diff and the screenshots.
  --restricted
  --strict-mcp-config
  --no-session-persistence
  --add-dir "$state"
  --tools 'Bash,Read,Glob,Grep'
  --allowedTools "Bash(node $scripts/browse.cjs *)" Read Glob Grep
  --permission-mode dontAsk
  --max-budget-usd "${PR_QA_MAX_BUDGET_USD:-5}"
)
if [ -n "${PR_QA_MODEL:-}" ]; then args+=(--model "$PR_QA_MODEL"); fi

cd "$source_dir"
status=0
"$claude" "${args[@]}" <"$brief" >"$state/agent.jsonl" 2>"$state/agent.log" || status=$?

# The stream ends with a result message: the report, the turns and the cost. Why there is no report
# goes to agent.log, which run.sh scrubs before it shows any of it.
node - "$state/agent.jsonl" "$report" "$state/usage.json" "$("$claude" --version 2>/dev/null || true)" "$state/agent.log" <<'JS'
const {appendFileSync, readFileSync, writeFileSync} = require('node:fs');
const [log, report, usage, version, errors] = process.argv.slice(2);
const messages = readFileSync(log, 'utf8').split('\n').filter(Boolean).flatMap(line => {
  try { return [JSON.parse(line)]; } catch { return []; }
});
const result = messages.findLast(message => message.type === 'result');
writeFileSync(usage, JSON.stringify({version: 'Claude Code ' + version.split(' ')[0], turns: result?.num_turns, cost_usd: result?.total_cost_usd}) + '\n');
if (result && !result.is_error && result.result) writeFileSync(report, result.result.trim() + '\n');
else appendFileSync(errors, 'pr-qa: Claude Code ended without a report: ' + String(result?.result || result?.subtype || 'no result message').slice(0, 300) + '\n');
JS
exit "$status"
