#!/bin/sh
# Installs the release zip on the Lima VM with networking cut off and runs the
# claude-setup smoke test against the installed binary and templates.
set -eu
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
limactl shell "${NIGHTAGENT_VM:-nightagent-check}" bash -s -- "$PWD/dist/nightagent-$version.zip" "$PWD/.plan/claude-settings/gates/cli-smoke.sh" "$version" <<'GUEST'
set -euo pipefail
release=$(mktemp -d /tmp/nightagent-setup-check.XXXXXX)
trap 'rm -rf "$release"' EXIT
cp "$2" "$release/cli-smoke.sh"
python3 - "$1" "$release/pkg" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    bundle.extractall(sys.argv[2])
    for entry in bundle.infolist():
        if not entry.is_dir():
            os.chmod(os.path.join(sys.argv[2], entry.filename), (entry.external_attr >> 16) & 0o777)
PY
chmod -R a+rX "$release"
sudo unshare --net -- bash -euc '
  ip link set lo up
  test -z "$(ip route list default)"
  exec runuser -u "$SUDO_USER" -- bash -es -- "$1" "$2"
' bash "$release" "$3" <<'ISOLATED'
set -eu
test "$(id -u)" -ne 0
cd "$1/pkg"
./install.sh --prefix "$1/runtime" --no-systemd
"$1/runtime/bin/nightagent" version | grep -qx "NightAgent $2"
test -f "$1/runtime/config/templates/claude-settings.json"
test -f "$1/runtime/config/templates/claude-settings-merge.txt"
sh "$1/cli-smoke.sh" "$1/runtime/bin/nightagent" "$1/runtime/config/templates"
ISOLATED
GUEST
