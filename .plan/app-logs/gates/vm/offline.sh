#!/bin/sh
# What make offline-check does, on Linux and without a network: in the VM, with
# its network cut off by a namespace of its own, unpacks the release and runs
# the release's own scripts/check-dist.sh from its src folder. That script
# checks the zip and ends with testdata/offline-check.sh. Run make dist first.
set -eu
. .plan/app-logs/gates/vm/lib.sh
host_setup
guest <<'GUEST'
trap 'rm -rf "$work"' EXIT
unpack "$new_zip" "$work/pkg"
mkdir -p "$work/pkg/src/dist" "$work/bin"
ln -s "$new_zip" "$work/pkg/src/dist/"
# check-dist.sh calls "unzip -q ZIP -d FOLDER". The VM has no unzip, so this
# one does the same with Python and keeps the modes.
cat > "$work/bin/unzip" <<'EOF'
#!/usr/bin/python3 -I
import os, sys, zipfile
args = [arg for arg in sys.argv[1:] if arg != "-q"]
folder = args[args.index("-d") + 1]
with zipfile.ZipFile(args[0]) as bundle:
    for entry in bundle.infolist():
        path = bundle.extract(entry, folder)
        mode = (entry.external_attr >> 16) & 0o777
        if mode and not entry.is_dir():
            os.chmod(path, mode)
EOF
chmod 755 "$work/bin/unzip"
chmod -R a+rX "$work"
say "release: $new_zip"
sudo unshare --net -- bash -euc '
  ip link set lo up
  test -z "$(ip route list default)"
  if curl -sS --max-time 5 -o /dev/null https://proxy.golang.org 2>/dev/null; then echo "The network is not cut off." >&2; exit 1; fi
  echo "network: only lo ($(ip -o link | wc -l) link), no default route, proxy.golang.org unreachable"
  exec runuser -u "$SUDO_USER" -- env PATH="$1/bin:$PATH" sh -euc "cd \"\$1/pkg/src\" && sh scripts/check-dist.sh" sh "$1"
' bash "$work"
say "PASS offline $(sha256sum "$new_zip" | cut -c 1-12): check-dist.sh and offline-check.sh of the release passed without a network"
GUEST
