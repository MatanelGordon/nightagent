#!/bin/sh
# On the Lima VM, runs the packaged smoke test from the release zip with every route out cut off:
# install, doctor, a simulated night, the service, its reports and night overview.
set -eu
vm=${NIGHTAGENT_VM:-nightagent-check}
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
limactl shell --workdir /tmp "$vm" bash -s -- "$PWD/dist/nightagent-$version.zip" "${NIGHTAGENT_PORT:-26262}" <<'GUEST'
set -euo pipefail
work=$(mktemp -d /var/tmp/na-app.XXXXXX); trap 'rm -rf "$work"' EXIT
python3 - "$1" "$work/pkg" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    for entry in bundle.infolist():
        if not entry.is_dir():
            bundle.extract(entry, sys.argv[2])
            os.chmod(os.path.join(sys.argv[2], entry.filename), (entry.external_attr >> 16) & 0o777)
PY
sudo unshare --net -- bash -euc '
  ip link set lo up
  test -z "$(ip route list default)"
  exec runuser -u "$SUDO_USER" -- env NIGHTAGENT_SMOKE_PORT="$2" NIGHTAGENT_SMOKE_VLLM_PORT="$(($2 + 1))" sh "$1/pkg/testdata/offline-check.sh"
' bash "$work" "$2"
GUEST
