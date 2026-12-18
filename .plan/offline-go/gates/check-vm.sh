#!/bin/sh
set -eu
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
limactl shell nightagent-check bash -s -- "$PWD/dist/nightagent-$version.zip" <<'GUEST'
set -euo pipefail
release=$(mktemp -d /tmp/nightagent-toolchain-check.XXXXXX)
trap 'rm -rf "$release"' EXIT
python3 - "$1" "$release" <<'PY'
import os, sys, zipfile
with zipfile.ZipFile(sys.argv[1]) as bundle:
    bundle.extractall(sys.argv[2])
    for entry in bundle.infolist():
        if not entry.is_dir():
            os.chmod(os.path.join(sys.argv[2], entry.filename), (entry.external_attr >> 16) & 0o777)
PY
sudo unshare --net -- bash -euc '
  ip link set lo up
  ip -brief link
  test "$(ip -brief link | wc -l)" -eq 1
  test -z "$(ip route list default)"
  exec runuser -u "$SUDO_USER" -- bash -es -- "$1"
' bash "$release" <<'ISOLATED'
set -eu
test "$(id -u)" -ne 0
cd "$1"
./install.sh --prefix "$1/runtime" --no-systemd
"$1/runtime/bin/nightagent" version
test ! -d "$1/toolchain/installed"

mkdir restricted-path empty-home
for program in awk dirname gzip mkdir mktemp mv rm sha256sum sh tar uname; do
  ln -s "$(command -v "$program")" "restricted-path/$program"
done
env -i PATH="$1/restricted-path" HOME="$1/empty-home" /bin/sh -euc '
  for tool in go make gcc; do
    if command -v "$tool"; then exit 1; fi
  done
  sh ./rebuild.sh
  first_go=$(sh ./install-go.sh)
  second_go=$(sh ./install-go.sh)
  test -x "$first_go"
  test "$first_go" = "$second_go"
  ./src/build/nightagent version
'
sdk="$1/toolchain/installed/go1.26.11/bin/go"
"$sdk" version
(
  cd src
  GOENV=off GOFLAGS= GOWORK=off GOTOOLCHAIN=local GOSUMDB=off GOPROXY=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 GOCACHE="$1/src/build/go-cache" "$sdk" build -mod=vendor -trimpath -buildvcs=false -o build/nightagent-amd64 .
  file build/nightagent-amd64 | grep -E "x86-64.*statically linked"
)
sh testdata/offline-check.sh
ISOLATED
GUEST
