#!/bin/sh
# Installs the release zip on the Lima VM and drives the real Claude Code,
# Codex, Copilot and Pi CLIs through it, side by side. Each one uses its recipe
# from docs/CONFIG.md word for word and talks to a loopback mock provider, so no
# account or key is involved. The CLIs are downloaded once to ~/harness-check.
set -eu
vm=${NIGHTAGENT_VM:-nightagent-harness}
release=$(python3 .plan/harness/gates/release-zip.py)
limactl shell --workdir /tmp "$vm" bash -s -- "$release" "$PWD/.plan/harness/gates" <<'GUEST'
set -euo pipefail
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

work=$(mktemp -d /tmp/nightagent-harness.XXXXXX)
trap 'kill $(jobs -p) 2>/dev/null || :; rm -rf "$work"' EXIT
python3 - "$1" "$work/pkg" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    for entry in bundle.infolist():
        if entry.is_dir():
            continue
        bundle.extract(entry, sys.argv[2])
        os.chmod(os.path.join(sys.argv[2], entry.filename), (entry.external_attr >> 16) & 0o777)
PY
cp "$2/mock-provider.py" "$2/vm-harness.py" "$work/"
"$work/pkg/install.sh" --prefix "$work/app" --no-systemd
pids=()
for name in claude codex copilot pi; do
  python3 "$work/vm-harness.py" "$name" "$work" "$tools" > "$work/$name.txt" 2>&1 & pids+=($!)
done
# Without its permission flag a harness must refuse the same work.
for name in claude codex copilot; do
  python3 "$work/vm-harness.py" "$name" "$work" "$tools" no-flags > "$work/$name-no-flags.txt" 2>&1 & pids+=($!)
done
failed=0
for pid in "${pids[@]}"; do wait "$pid" || failed=1; done
cat "$work"/{claude,codex,copilot,pi,claude-no-flags,codex-no-flags,copilot-no-flags}.txt
exit "$failed"
GUEST
