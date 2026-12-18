#!/bin/sh
# Proves on the Lima VM that Claude keeps its offline settings through every way of installing.
# The installers run in a throwaway overlay of the VM's root, and the unit they leave runs under
# the VM's real systemd with that root and no route out. The VM's own NightAgent is not touched.
# Needs the 0.1.1 zip (NIGHTAGENT_OLD_ZIP), this branch's zip from `make dist`, and the native
# Claude CLI at ~/pages-check/cli/claude in the VM. The VM needs a `nightagent` account, because its
# systemd looks the service's account up there and not in the overlay.
set -eu
vm=${NIGHTAGENT_VM:-nightagent-check}
version=$(sed -n 's/^const version = "\([^"]*\)"$/\1/p' config.go)
old=${NIGHTAGENT_OLD_ZIP:-$(git worktree list --porcelain | sed -n '1s/^worktree //p')/dist/nightagent-0.1.1.zip}
limactl shell --workdir /tmp "$vm" bash -s -- "$old" "$PWD/dist/nightagent-$version.zip" "$PWD/.plan/response-pages/gates/gateway.py" "${NIGHTAGENT_PORT:-26260}" "$PWD/.plan/response-pages/gates/install-paths.sh" <<'GUEST'
set -euo pipefail
id nightagent >/dev/null 2>&1 || { echo 'This VM has no nightagent account: sudo useradd --system --home-dir /var/lib/nightagent --shell /usr/sbin/nologin nightagent' >&2; exit 1; }
port=$4 gateway=$(($4 + 1)) name=nightagent-pages-check
work=$(mktemp -d /var/tmp/na-install.XXXXXX)
root=$work/root
cleanup() {
  status=$?
  [ $status = 0 ] || { echo "--- journal"; sudo journalctl -u $name -n 15 --no-pager -o cat || true; }
  sudo systemctl stop $name 2>/dev/null || true
  sudo rm -rf /run/systemd/system/$name.service /run/systemd/system/$name.service.d; sudo systemctl daemon-reload
  [ -z "${gw:-}" ] || kill "$gw" 2>/dev/null || true
  sudo umount -R "$root" 2>/dev/null || true; sudo umount "$work/layer" 2>/dev/null || true
  mountpoint -q "$root" && { echo "left mounted: $root" >&2; exit 1; }
  sudo rm -rf --one-file-system "$work"
}
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
python3 - "$1" "$work/old" "$2" "$work/new" <<'PY'
import os, sys, zipfile
for archive, target in (sys.argv[1:3], sys.argv[3:5]):
    with zipfile.ZipFile(archive) as bundle:
        for entry in bundle.infolist():
            if not entry.is_dir():
                bundle.extract(entry, target)
                os.chmod(os.path.join(target, entry.filename), (entry.external_attr >> 16) & 0o777)
PY
chmod -R a+rX "$work"; chmod 755 "$work"
python3 "$3" "$gateway" "$work/gateway.log" & gw=$!
mkdir -p "$work/layer" "$root"
sudo mount -t tmpfs tmpfs "$work/layer"; sudo mkdir "$work/layer/up" "$work/layer/work"
sudo mount -t overlay overlay -o "lowerdir=/,upperdir=$work/layer/up,workdir=$work/layer/work" "$root"
inside() { sudo chroot "$root" /bin/bash -euc "$1"; }
inside 'rm -rf /opt/nightagent /var/lib/nightagent /etc/systemd/system/nightagent.service*; mkdir -p /pkg/old /pkg/new /stub
  printf "#!/bin/sh\necho \"\$@\" >> /stub/calls\n" > /stub/systemctl; chmod 755 /stub/systemctl
  touch /usr/local/bin/claude'
# systemd looks accounts up in the VM, so op takes the uid of the VM's own user.
inside "sed -i '/^$(id -un):/d' /etc/passwd /etc/shadow; sed -i 's/^$(id -gn):/op:/' /etc/group /etc/gshadow; useradd -m -s /bin/bash -u $(id -u) -g $(id -g) op"
for d in old new; do sudo mount --bind -o ro "$work/$d" "$root/pkg/$d"; done
for d in proc dev; do sudo mount --rbind --make-rslave "/$d" "$root/$d"; done
sudo mount --bind ~/pages-check/cli/claude "$root/usr/local/bin/claude"
inside "install -d -o op -g op -m 700 /home/op/.claude
  echo '{\"model\":\"internal-sonnet\",\"env\":{\"ANTHROPIC_BASE_URL\":\"http://127.0.0.1:$gateway\",\"ANTHROPIC_AUTH_TOKEN\":\"op-secret\"},\"permissions\":{\"allow\":[\"Bash(ls:*)\"]}}' > /home/op/.claude/settings.json
  chown op:op /home/op/.claude/settings.json; chmod 600 /home/op/.claude/settings.json
  echo \"export ANTHROPIC_CUSTOM_HEADERS='X-Site: closed-net'\" >> /home/op/.profile"
original=$(sudo sha256sum "$root/home/op/.claude/settings.json" | cut -d' ' -f1)
install_from() { inside "cd / && PATH=/stub:\$PATH SUDO_USER=op sh /pkg/$1/install.sh ${2:-}"; }

# Starts the unit the installer left, under the real systemd, inside the overlay and offline.
serve() {
  sudo systemctl stop $name 2>/dev/null || true
  sudo rm -rf /run/systemd/system/$name.service.d; sudo mkdir -p /run/systemd/system/$name.service.d
  sudo cp "$root/etc/systemd/system/nightagent.service" /run/systemd/system/$name.service
  sudo sh -c "cp $root/etc/systemd/system/nightagent.service.d/*.conf /run/systemd/system/$name.service.d/ 2>/dev/null" || true
  sudo systemctl daemon-reload; user=$(systemctl show -p User --value $name)
  sudo tee /run/systemd/system/$name.service.d/zzz-check.conf >/dev/null <<UNIT
[Service]
RootDirectory=$root
MountAPIVFS=yes
User=$(inside "id -u $user")
Group=$(inside "id -g $user")
EnvironmentFile=
EnvironmentFile=-$root/opt/nightagent/config/nightagent.env
Environment=NIGHTAGENT_SERVER_PORT=$port NIGHTAGENT_SERVER_BIND=127.0.0.1
IPAddressDeny=any
IPAddressAllow=localhost
UNIT
  sudo systemctl daemon-reload; sudo systemctl start $name
  for _ in $(seq 50); do curl -fsS --noproxy '*' "http://127.0.0.1:$port/healthz" >/dev/null 2>&1 && return; sleep .1; done
  fail 'the service did not start'
}
ask() { : > "$work/gateway.log"; curl -sS --noproxy '*' -m 55 -H 'Content-Type: application/json' -d '{}' "http://127.0.0.1:$port/api/test/claude"; echo; }
reaches_gateway() {
  reply=$(ask); echo "  $reply"; echo "$reply" | grep -q GATEWAY_OK || fail "$1: Claude did not answer through the gateway"
  grep -q '"auth": "Bearer op-secret", "site": "closed-net", "model": "internal-sonnet"' "$work/gateway.log" || fail "$1: $(cat "$work/gateway.log")"
  sudo sha256sum "$root/home/op/.claude/settings.json" | grep -q "^$original" || fail "$1: the operator's settings changed"
  [ "$(inside 'stat -c %U:%a /home/op/.claude/settings.json')" = op:600 ] || fail "$1: the operator's settings changed hands"
  echo "PASS $1"
}

echo '== 0.1.1 as shipped'
install_from old; serve
reply=$(NA=1 ask); echo "  $reply"; [ ! -s "$work/gateway.log" ] || fail 'expected 0.1.1 to miss the gateway'
echo 'REPRODUCED: the 0.1.1 service never reaches the gateway'
echo '== upgrade that installation'
install_from new; serve; reaches_gateway 'upgrade from 0.1.1'
before=$(inside 'cd /; cat /var/lib/nightagent/.claude/settings.json /opt/nightagent/config/nightagent.env | sha256sum')
install_from new >/dev/null; [ "$before" = "$(inside 'cd /; cat /var/lib/nightagent/.claude/settings.json /opt/nightagent/config/nightagent.env | sha256sum')" ] || fail 'a repeated install changed the settings'
grep -q '"site": "closed-net"' "$work/gateway.log"
[ "$(inside 'stat -c %U:%a /var/lib/nightagent/.claude/settings.json')" = nightagent:600 ] || fail 'service settings are not private'
echo 'PASS repeated install changes nothing'
echo '== upgrade a unit the operator edited'
inside 'sed -i "s/^User=.*/User=op/; s#^Environment=HOME=.*#Environment=HOME=/home/op#" /etc/systemd/system/nightagent.service; chown -R op:op /opt/nightagent/config; cp /etc/systemd/system/nightagent.service /edited'
install_from new | grep 'Kept your edited'; inside 'cmp /edited /etc/systemd/system/nightagent.service'
serve; reaches_gateway 'edited unit'
echo '== fresh install as the operator, with Claude only in ~/.local/bin'
sudo systemctl stop $name; sudo umount "$root/usr/local/bin/claude"
inside 'rm -rf /opt/nightagent /etc/systemd/system/nightagent.service* /usr/local/bin/claude; install -d -o op -g op /home/op/.local /home/op/.local/bin; touch /home/op/.local/bin/claude'
sudo mount --bind ~/pages-check/cli/claude "$root/home/op/.local/bin/claude"
inside 'install -d /etc/systemd/system/nightagent.service.d; printf "[Service]\nUser=nobody\n" > /etc/systemd/system/nightagent.service.d/override.conf' # as systemctl edit does
install_from new '--user op'; serve; [ "$user" = op ] || fail "the service runs as $user"
reaches_gateway 'install.sh --user op'
echo '== sudo claude-setup on the operator settings'
inside "cd /; HOME=/root ANTHROPIC_BASE_URL=http://127.0.0.1:$gateway ANTHROPIC_AUTH_TOKEN=root-secret PATH=/home/op/.local/bin:\$PATH /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml claude-setup -settings /home/op/.claude/settings.json"
[ "$(inside 'stat -c %U:%G:%a /home/op/.claude/settings.json')" = op:op:600 ] || fail 'claude-setup took the settings file over'
inside 'cd /; stat -c %U /home/op/.claude/settings.json.nightagent-backup-*' | grep -qx op || fail 'the backup is not readable by its owner'
original=$(sudo sha256sum "$root/home/op/.claude/settings.json" | cut -d' ' -f1)
serve; reaches_gateway 'after sudo claude-setup'
inside 'cd /; runuser -u op -- env HOME=/home/op PATH=/home/op/.local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml doctor' | grep -E '^(OK|NOTE|FAIL) Claude'
echo '== every other way to install'
sudo systemctl stop $name
inside 'umount /home/op/.local/bin/claude 2>/dev/null || true; userdel op; rm -rf /home/op; useradd -m -s /bin/bash op'
sudo cp "$5" "$root/install-paths.sh"; inside 'cd / && THROWAWAY_ROOT=1 bash /install-paths.sh /pkg/old /pkg/new'
echo 'All install paths keep Claude on the operator gateway.'
GUEST
