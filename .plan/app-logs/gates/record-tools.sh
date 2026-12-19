#!/bin/sh
# Records the real Claude Code, Codex, Copilot and Pi CLIs making one tool call
# that works and one that fails, against the loopback mock provider, then writes
# testdata/harness/<program>-tools.jsonl from the recordings. See record-tools.md.
# Run from the root of the worktree. NIGHTAGENT_VM names the Lima VM.
set -eu
vm=${NIGHTAGENT_VM:-nightagent-logs}
recordings=/tmp/lima/recordings
limactl shell --workdir /tmp "$vm" bash -s -- "$PWD" "$recordings" <<'GUEST'
set -euo pipefail
# The same installation as .plan/harness/gates/check-vm.sh, shared with it.
tools=$HOME/harness-check
mkdir -p "$tools"
if [ ! -x "$tools/node/bin/node" ]; then
  cd "$tools"
  curl -fsSL https://nodejs.org/dist/latest-v24.x/SHASUMS256.txt | grep "linux-$(uname -m | sed 's/aarch64/arm64/;s/x86_64/x64/').tar.gz" > node.sum
  archive=$(awk '{print $2}' node.sum)
  curl -fsSLO "https://nodejs.org/dist/latest-v24.x/$archive"
  sha256sum -c --quiet node.sum
  mkdir -p node && tar -xzf "$archive" -C node --strip-components=1 && rm "$archive"
fi
export PATH="$tools/node/bin:$PATH"
installs=()
for entry in claude=@anthropic-ai/claude-code codex=@openai/codex copilot=@github/copilot pi=@earendil-works/pi-coding-agent; do
  name=${entry%%=*}
  [ -x "$tools/$name/node_modules/.bin/$name" ] && continue
  mkdir -p "$tools/$name"
  npm install --prefix "$tools/$name" --no-audit --no-fund --loglevel=error "${entry#*=}" >/dev/null & installs+=($!)
done
for pid in "${installs[@]}"; do wait "$pid"; done
python3 "$1/.plan/app-logs/gates/record-tools.py" record "$tools" "$1" "$2"
GUEST
python3 .plan/app-logs/gates/record-tools.py clean "$recordings" testdata/harness
