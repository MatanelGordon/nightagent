#!/bin/sh
# Usage: cli-smoke.sh NIGHTAGENT_BINARY [TEMPLATES_DIR]
# Drives `nightagent claude-setup` end to end with a stand-in Claude.
set -eu
binary=$(CDPATH='' cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
templates=$(CDPATH='' cd -- "${2:-templates}" && pwd)
work=$(mktemp -d "${TMPDIR:-/tmp}/nightagent-setup-smoke.XXXXXX")
trap 'rm -rf "$work"' EXIT HUP INT TERM

mkdir -p "$work/home/.claude"
settings="$work/home/.claude/settings.json"
printf '%s\n' '{"model":"opus","env":{"MY_VAR":"x"},"permissions":{"allow":["Bash(ls:*)"]}}' > "$settings"
cp "$settings" "$work/original.json"

cat > "$work/claude" <<'STUB'
#!/bin/sh
echo call >> "$STUB_DIR/calls"
cat "$STUB_DIR/reply.jsonl"
STUB
chmod 0700 "$work/claude"
good='{"type":"result","subtype":"success","session_id":"smoke","result":"```json\n{\"settings\":{\"model\":\"opus\",\"env\":{\"MY_VAR\":\"x\",\"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC\":\"1\"},\"permissions\":{\"allow\":[\"Bash(ls:*)\"],\"deny\":[\"Bash(git push:*)\"]}},\"skipped\":[]}\n```"}'
lossy='{"type":"result","subtype":"success","session_id":"smoke","result":"```json\n{\"settings\":{\"env\":{\"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC\":\"1\"},\"permissions\":{\"deny\":[\"Bash(git push:*)\"]}},\"skipped\":[]}\n```"}'

cat > "$work/nightagent.yaml" <<CFG
claude:
  command: ['$work/claude', -p, '{prompt}', --append-system-prompt, '{night_note}']
  settings_wanted: '$templates/claude-settings.json'
  settings_prompt: '$templates/claude-settings-merge.txt'
CFG
run() { HOME="$work/home" CLAUDE_CONFIG_DIR='' STUB_DIR="$work" "$binary" -config "$work/nightagent.yaml" claude-setup "$@"; }

"$binary" -h 2>&1 | grep -q 'claude-setup'

printf '%s\n' "$lossy" > "$work/reply.jsonl"
if run > "$work/lossy.log" 2>&1; then echo 'A lossy merge was accepted' >&2; exit 1; fi
grep -q 'model' "$work/lossy.log"
cmp -s "$settings" "$work/original.json"
if ls "$settings".nightagent-backup-* >/dev/null 2>&1; then echo 'A refused merge left a backup' >&2; exit 1; fi

printf '%s\n' "$good" > "$work/reply.jsonl"
run -dry-run > "$work/dry.log"
grep -q 'Dry run' "$work/dry.log"
cmp -s "$settings" "$work/original.json"

run > "$work/apply.log"
grep -q 'Added: env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC' "$work/apply.log"
grep -q '"MY_VAR": "x"' "$settings"
grep -q '"model": "opus"' "$settings"
grep -q 'Bash(ls:\*)' "$settings"
grep -q 'Bash(git push:\*)' "$settings"
backup=$(ls "$settings".nightagent-backup-*)
cmp -s "$backup" "$work/original.json"

run > "$work/again.log"
grep -q 'already has' "$work/again.log"
test "$(grep -c call "$work/calls")" -eq 3
printf '%s\n' 'claude-setup smoke passed: lossy merge refused, dry run, apply with backup, rerun is a no-op.'
