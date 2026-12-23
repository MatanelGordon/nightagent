#!/usr/bin/env bash
# The Claude Code adapter of the QA pass (docs/PR-QA.md):
#   scripts/pr-qa/agents/claude.sh BRIEF REPORT
# Runs claude -p on the brief and writes its last message, the report, to REPORT. Claude gets Bash for
# the browser helper and nothing else, plus Read, Glob and Grep confined to the repository; it cannot
# edit files or reach the web, and it is denied whatever would need a permission.
# Credentials: ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN (CI), or the local login of claude.
# PR_QA_MODEL picks the model, PR_QA_MAX_BUDGET_USD caps the cost (default 5), PR_QA_CLAUDE is the
# command (default claude).
set -euo pipefail

[ $# -eq 2 ] || {
  echo "usage: $0 BRIEF REPORT" >&2
  exit 2
}
brief=$1
report=$2
root=$(cd "$(dirname "$0")/../../.." && pwd)
state=$root/build/pr-qa
claude=${PR_QA_CLAUDE:-claude}
command -v "$claude" >/dev/null || {
  echo "pr-qa: $claude is not installed (npm install --global @anthropic-ai/claude-code)" >&2
  exit 2
}

# An empty variable is not a credential; leave it out so the other one, or the login, is used.
for name in ANTHROPIC_API_KEY CLAUDE_CODE_OAUTH_TOKEN; do
  if [ -z "${!name:-}" ]; then unset "$name"; fi
done

args=(
  --print
  --output-format stream-json
  --verbose
  # No settings, hooks or MCP servers of the machine or the checkout; file tools stay in the repository.
  --restricted
  --strict-mcp-config
  --no-session-persistence
  --tools 'Bash,Read,Glob,Grep'
  --allowedTools 'Bash(node scripts/pr-qa/browse.cjs *)' Read Glob Grep
  --permission-mode dontAsk
  --max-budget-usd "${PR_QA_MAX_BUDGET_USD:-5}"
)
if [ -n "${PR_QA_MODEL:-}" ]; then args+=(--model "$PR_QA_MODEL"); fi

cd "$root"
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
