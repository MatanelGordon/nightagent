#!/bin/bash
# Usage: sudo .plan/sources/gates/reinstall.sh   (after `make build`)
# Proves with the real install.sh and uninstall.sh that a kept configuration folder keeps its
# sources and keys, and that the folder of a lost VM goes to the new service account.
# Everything runs in a throwaway root: a private mount, network and process namespace with an
# empty tmpfs as /, the programs of this host read-only in /usr, and its own /etc, /opt and
# accounts. Nothing of this host is written. systemctl is a stand-in.
# NIGHTAGENT_INSTALLER=FILE tries another install.sh.
set -euo pipefail

if [ "${1:-}" != inside ]; then
  [ "$(uname -s)" = Linux ] && [ "$(id -u)" = 0 ] || {
    echo 'Run this as root on Linux.' >&2
    exit 2
  }
  repo=$(cd "$(dirname "$0")/../../.." && pwd)
  cd "$repo"
  [ -x build/nightagent ] || {
    echo 'build/nightagent is missing. Run make build.' >&2
    exit 2
  }
  work=$(mktemp -d "${TMPDIR:-/tmp}/na-reinstall.XXXXXX")
  trap 'rm -rf --one-file-system "$work"' EXIT
  mkdir -p "$work/root" "$work/pkg/bin"
  case "$(uname -m)" in x86_64) arch=amd64 ;; *) arch=arm64 ;; esac
  cp build/nightagent "$work/pkg/bin/nightagent-linux-$arch"
  cp -R uninstall.sh nightagent.example.yaml templates claude docs systemd "$work/pkg/"
  cp "${NIGHTAGENT_INSTALLER:-install.sh}" "$work/pkg/install.sh"
  cp "$0" "$work/pkg/gate.sh"
  (cd "$work/pkg" && find . -type f | sort | xargs -d '\n' sha256sum >"$work/sums" && mv "$work/sums" SHA256SUMS)
  chmod -R a+rX "$work/pkg"
  unshare --mount --pid --fork --net --propagation private bash "$work/pkg/gate.sh" inside "$work"
  exit
fi

if [ -n "${2:-}" ]; then
  # In the namespaces, still with the files of the host: make the root and enter it.
  root=$2/root
  mount -t tmpfs -o mode=755 tmpfs "$root"
  mkdir -p "$root"/{usr,etc,opt,var/lib,var/tmp,root,home,run,tmp,proc,dev,pkg,stub,etc/systemd/system,etc/security}
  chmod 1777 "$root/tmp" "$root/var/tmp"
  for name in bin sbin lib lib64; do
    if [ -L "/$name" ]; then ln -s "$(readlink "/$name")" "$root/$name"; fi
  done
  mount --bind /usr "$root/usr"
  mount -o remount,bind,ro "$root/usr"
  mount --bind "$2/pkg" "$root/pkg"
  mount -o remount,bind,ro "$root/pkg"
  mount -t proc proc "$root/proc"
  for name in null zero urandom; do
    touch "$root/dev/$name"
    mount --bind "/dev/$name" "$root/dev/$name"
  done
  # Accounts of its own. Of the host's /etc only what programs need to run.
  echo 'root:x:0:0:root:/root:/bin/sh' >"$root/etc/passwd"
  echo 'root:x:0:' >"$root/etc/group"
  echo 'root:*:19000:0:99999:7:::' >"$root/etc/shadow"
  chmod 600 "$root/etc/shadow"
  printf 'passwd: files\ngroup: files\nshadow: files\n' >"$root/etc/nsswitch.conf"
  printf 'auth sufficient pam_rootok.so\naccount required pam_permit.so\nsession required pam_permit.so\n' >"$root/etc/pam.d.runuser"
  mkdir "$root/etc/pam.d" && mv "$root/etc/pam.d.runuser" "$root/etc/pam.d/runuser"
  cp "$root/etc/pam.d/runuser" "$root/etc/pam.d/other"
  for name in ld.so.cache login.defs alternatives; do
    if [ -e "/etc/$name" ]; then cp -a "/etc/$name" "$root/etc/"; fi
  done
  : >"$root/throwaway"
  exec env -i PATH=/stub:/usr/sbin:/usr/bin:/sbin:/bin HOME=/root chroot "$root" /bin/bash /pkg/gate.sh inside
fi

# In the throwaway root.
[ -f /throwaway ] && [ ! -e /etc/hostname ] || {
  echo 'This is not the throwaway root.' >&2
  exit 2
}
cd /
printf '#!/bin/sh\n' >/stub/systemctl
chmod 755 /stub/systemctl
config=/opt/nightagent/config
unit=/etc/systemd/system/nightagent.service
lost=64321 stranger=64322
case=start

die() {
  echo "FAIL $case: $*"
  cat /log
  exit 1
}
install_it() { sh /pkg/install.sh --no-import-claude "$@" >/log 2>&1 || die 'install.sh failed'; }
uninstall_it() { sh /pkg/uninstall.sh >/log 2>&1 || die 'uninstall.sh failed'; }
kept() { [ "$(cd "$config" && sha256sum nightagent.yaml nightagent.env && stat -c %a . nightagent.yaml nightagent.env)" = "$before" ] || die "$1 changed the settings, the keys or their modes"; }
remember() { before=$(cd "$config" && sha256sum nightagent.yaml nightagent.env && stat -c %a . nightagent.yaml nightagent.env); }
owner_is() { # ACCOUNT_OR_NUMBER FILE...
  local want=$1 file
  shift
  for file; do [ "$(stat -c %U "$file")" = "$want" ] || [ "$(stat -c %u "$file")" = "$want" ] || die "$file belongs to $(stat -c '%u (%U)' "$file"), not to $want"; done
}
handed() { [ "$(grep -c 'has no account here' /log || true)" = "$1" ] || die "expected $1 lines about files that changed hands"; }
service_reads_it() {
  runuser -u "${1:-nightagent}" -- /opt/nightagent/bin/nightagent -environment "$config/nightagent.env" -config "$config/nightagent.yaml" validate >/log 2>&1 || die 'the service cannot use its settings'
  grep -q 'Configuration and sources valid' /log || die 'the sources are gone'
}
# A new disk: no program, unit or account of the service. Only the configuration folder is back.
new_vm() {
  mv "$config" /kept
  rm -rf /opt/nightagent "$unit" "$unit.d" /var/lib/nightagent
  userdel nightagent 2>/dev/null
  mkdir -p /opt/nightagent
  mv /kept "$config"
}
passed() { echo "PASS $case"; }

case='install, uninstall, install'
install_it
mkdir -p /srv/team/inbox /srv/team/outputs "$unit.d"
chown -R nightagent: /srv/team
cat >>"$config/nightagent.yaml" <<'YAML'
sources:
  - id: team
    kind: folder
    path: /srv/team
  - id: bucket
    kind: s3
    region: us-east-1
    bucket: nightagent
    access_key_id: example
    secret_access_key: ''
  - id: old-bucket
    kind: s3
    region: us-east-1
    bucket: nightagent-old
    access_key_id: example
    secret_access_key: 'not a real key'
YAML
echo "NIGHTAGENT_SOURCE_BUCKET_SECRET_ACCESS_KEY='also not a real key'" >>"$config/nightagent.env"
printf '[Unit]\nRequiresMountsFor=%s\n' "$config" >"$unit.d/config-mount.conf"
cp "$unit.d/config-mount.conf" /mount.conf
remember
service_reads_it
install_it
kept 'the upgrade'
uninstall_it
[ ! -e "$unit" ] && [ ! -e /opt/nightagent/bin/nightagent ] || die 'the program or the unit is left'
kept 'uninstall.sh'
install_it
kept 'the new installation'
handed 0
cmp /mount.conf "$unit.d/config-mount.conf" || die 'the drop-in changed'
service_reads_it
passed

case='new VM, the owner has no account'
mkdir -p "$config/share/inbox"
touch "$config/share/inbox/mine.md" "$config/share/inbox/theirs.md" /outside
ln -s /outside "$config/share/link"
new_vm
chown -hR "$lost" "$config" /outside
chown "$stranger" "$config/share/inbox/theirs.md"
install_it
handed 1
grep -q "$lost" /log || die 'the line does not name the old number'
kept 'the installation'
owner_is nightagent "$config" "$config/nightagent.yaml" "$config/nightagent.env" "$config/templates" "$config/share/inbox/mine.md"
owner_is "$stranger" "$config/share/inbox/theirs.md"
owner_is "$lost" /outside
service_reads_it
install_it
handed 0
passed

case='new VM, a root folder with files of the lost account'
new_vm
chown -hR "$lost" "$config"
chown root "$config"
install_it
handed 1
kept 'the installation'
owner_is nightagent "$config" "$config/nightagent.yaml" "$config/nightagent.env"
service_reads_it
passed

case='new VM, the old number is another account'
useradd -m op
new_vm
chown -hR op "$config"
install_it
handed 0
kept 'the installation'
owner_is nightagent "$config" "$config/nightagent.yaml" "$config/nightagent.env"
passed

case='new VM, --user'
new_vm
chown -hR "$lost" "$config"
install_it --user op
handed 1
owner_is op "$config" "$config/nightagent.yaml" "$config/nightagent.env"
install_it --user nightagent
handed 0
owner_is nightagent "$config" "$config/nightagent.yaml" "$config/nightagent.env"
kept 'changing the account'
passed

case='upgrade, the folder is of somebody else'
useradd -m team
chown team "$config" "$config/templates"
touch "$config/share/team.md"
chown team "$config/share/team.md"
install_it
handed 0
owner_is team "$config" "$config/templates" "$config/share/team.md"
kept 'the upgrade'
passed

case='upgrade, the folder is of root'
chown root "$config" "$config/nightagent.yaml"
install_it
handed 0
owner_is nightagent "$config" "$config/nightagent.yaml"
kept 'the upgrade'
passed

echo 'A kept configuration folder keeps its sources and keys, and the service can read it.'
