#!/bin/sh
# On the Lima VM with networking cut off, runs three independent checks against
# the release zip: the packaged smoke test, an installation that still has a
# configuration from 0.1.1, and the Go suite built with the packaged toolchain.
set -eu
vm=${NIGHTAGENT_VM:-nightagent-harness}
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
shared=$(mktemp -d "$PWD/build/vm-offline.XXXXXX")
trap 'rm -rf "$shared"' EXIT
git show 75a9412:nightagent.example.yaml > "$shared/old.yaml"
cp .plan/claude-settings/gates/cli-smoke.sh "$shared/"
limactl shell --workdir /tmp "$vm" bash -s -- "$PWD/dist/nightagent-$version.zip" "$shared" <<'GUEST'
set -euo pipefail
work=$(mktemp -d /tmp/nightagent-offline-check.XXXXXX)
trap 'rm -rf "$work"' EXIT
python3 - "$1" "$work/pkg" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    for entry in bundle.infolist():
        if entry.is_dir():
            continue
        bundle.extract(entry, sys.argv[2])
        os.chmod(os.path.join(sys.argv[2], entry.filename), (entry.external_attr >> 16) & 0o777)
PY
cp "$2"/* "$work/"
sudo unshare --net -- bash -euc '
  ip link set lo up
  test -z "$(ip route list default)"
  exec runuser -u "$SUDO_USER" -- bash -s -- "$1"
' bash "$work" <<'ISOLATED'
set -eu
cd "$1"
smoke() { sh pkg/testdata/offline-check.sh; }
upgrade() {
  mkdir -p app/config
  sed -e "s|command: \[claude,|command: [$1/app/bin/fake-claude,|" -e 's|^  days: .*|  days: []|' -e "s|^  stop_after: .*|  stop_after: ''|" \
    -e 's|^  retry_minutes: .*|  retry_minutes: 0.005|' old.yaml > app/config/nightagent.yaml
  cp app/config/nightagent.yaml before.yaml
  pkg/install.sh --prefix "$1/app" --no-systemd
  cmp app/config/nightagent.yaml before.yaml
  grep -q '^claude:' before.yaml
  mkdir -p app/config/share/inbox state
  printf '[BUDGET:2] Old configuration' > app/config/share/inbox/1a-old.md
  export FAKE_CLAUDE_STATE="$1/state" NIGHTAGENT_CLAUDE_EXTRA_ARGS='[--dangerously-skip-permissions]'
  app/bin/nightagent -config app/config/nightagent.yaml doctor | tee doctor.txt
  grep -q 'saved session: .*--dangerously-skip-permissions --resume {session_id}' doctor.txt
  app/bin/nightagent -config app/config/nightagent.yaml run-now
  grep -q '"waits": 2' app/config/share/results/*/.state/run.json
  grep -q '"status": "done"' app/config/share/results/*/.state/run.json
  sh cli-smoke.sh app/bin/nightagent app/config/templates
  echo 'A 0.1.1 configuration runs unchanged.'
}
suite() {
  go=$(sh pkg/install-go.sh)
  cd pkg/src
  export GOENV=off GOFLAGS=-mod=vendor GOWORK=off GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off CGO_ENABLED=0 GOCACHE="$1/go-cache"
  mkdir -p build
  "$go" version
  "$go" vet .
  for fake in fake-claude fake-vllm; do "$go" build -o "build/$fake" "./testdata/$fake"; done
  "$go" test -count=1 .
}
pids=
for check in smoke upgrade suite; do
  ( "$check" "$1" ) > "$check.txt" 2>&1 & pids="$pids $!"
done
failed=0
for pid in $pids; do wait "$pid" || failed=1; done
tail -n 12 smoke.txt upgrade.txt suite.txt
exit "$failed"
ISOLATED
GUEST
