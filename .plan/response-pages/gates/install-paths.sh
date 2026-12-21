#!/bin/bash
# Usage: THROWAWAY_ROOT=1 install-paths.sh OLD_PACKAGE NEW_PACKAGE
# Goes through the ways to install, upgrade and uninstall, and checks what Claude would see.
# It replaces /opt/nightagent and accounts, so it only runs as root in a container or an overlay.
# check-install-paths.sh and check-vm-install.sh start it. systemctl is a stand-in.
set -euo pipefail
[ "${THROWAWAY_ROOT:-}" = 1 ] && [ "$(id -u)" = 0 ] || { echo 'Run this only in a throwaway root.' >&2; exit 2; }
old=$1 new=$2
app=/opt/nightagent config=/opt/nightagent/config env=/opt/nightagent/config/nightagent.env
unit=/etc/systemd/system/nightagent.service home=/var/lib/nightagent settings=/var/lib/nightagent/.claude/settings.json
cd /
mkdir -p /stub /etc/systemd/system; printf '#!/bin/sh\n' > /stub/systemctl; chmod 755 /stub/systemctl
export PATH=/stub:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin SUDO_USER=op
for account in op team; do id $account >/dev/null 2>&1 || useradd -m -s /bin/bash $account; done
rm -f /home/op/.bash_profile # bash would read it and not .profile
[ -x /usr/local/bin/claude ] || { printf '#!/usr/bin/env node\n' > /usr/local/bin/claude; chmod 755 /usr/local/bin/claude; }
install -d -o op -g op -m 700 /home/op/.claude
echo '{"model":"internal-sonnet","env":{"ANTHROPIC_BASE_URL":"http://gateway","ANTHROPIC_AUTH_TOKEN":"op-secret"},"permissions":{"defaultMode":"plan"},"hooks":{"Stop":[]}}' > /home/op/.claude/settings.json
chown op: /home/op/.claude/settings.json; chmod 600 /home/op/.claude/settings.json
echo "export ANTHROPIC_CUSTOM_HEADERS='X-Site: closed-net'" > /home/op/.profile; chown op: /home/op/.profile
cp -p /home/op/.profile /profile
state() { stat -c '%U:%G:%a:%Y' /home/op/.claude /home/op/.claude/settings.json; ls -A /home/op/.claude; sha256sum /home/op/.claude/settings.json; }
operator=$(state)

case=''
check() { echo "== $1"; case=$1; rm -rf $app $home/.claude $unit*; cp -p /profile /home/op/.profile; : > /log; }
die() { echo "FAIL $case: $*"; tail -25 /log; exit 1; }
run() { sh "$@" >> /log 2>&1 || die "$* failed"; }
says() { grep -q -- "$1" /log || die "no message: $1"; }
imported() { grep -q op-secret $settings && grep -q internal-sonnet $settings && grep -q closed-net $env || die 'the service lacks the settings of the operator'; }
# Runs the new installer over a service that works and expects it to stay exactly as it is.
untouched() {
  local before; before=$(cat $env; cat $settings 2>/dev/null || true)
  run $new/install.sh; says "${1:-its own}"
  [ "$before" = "$(cat $env; cat $settings 2>/dev/null || true)" ] || die 'the service was changed'
}
trap '[ $? = 0 ] || echo "stopped in: $case"; [ "$operator" = "$(state)" ] || { echo "FAIL $case: the files of the operator changed"; exit 1; }' EXIT

check 'fresh install'; run $new/install.sh; imported; says 'claude-setup -dry-run'
! grep -q 'hooks\|permissions' $settings || die 'hooks or permissions were copied'
says 'Left out, because they change what Claude does: hooks, permissions'
[ "$(stat -c %U:%a $settings $env | sort -u)" = nightagent:600 ] || die 'the copies are not private'
grep -q op-secret /log && die 'a value was printed'
untouched
check 'upgrade from 0.1.1'; run $old/install.sh; run $new/install.sh; imported
check 'options'; run $new/install.sh --no-import-claude; [ ! -e $settings ] && cmp $new/systemd/nightagent.env.example $env || die 'something was copied'
run $new/install.sh --import-claude; imported

check 'uninstall and install again'; run $new/install.sh; echo '# mine' >> $unit; rm -rf $home/.claude; cp $new/systemd/nightagent.env.example $env
run $new/uninstall.sh; grep -qx '# mine' $app/nightagent.service.old || die 'the edited unit was lost'
[ -z "$(ls -d $unit* 2>/dev/null)" ] || die 'unit files are left'
run $new/install.sh; imported

check 'own gateway in nightagent.env'; run $old/install.sh; echo ANTHROPIC_BASE_URL=http://night >> $env; chmod 2770 $config/share; untouched
[ "$(stat -c %a $config/share)" = 2770 ] || die 'the mode of share changed'
check 'only the token'; run $old/install.sh; echo ANTHROPIC_AUTH_TOKEN=op-secret >> $env; untouched; says 'It lacks what the operator has: ANTHROPIC_BASE_URL, ANTHROPIC_CUSTOM_HEADERS, model'
run $new/install.sh --import-claude; grep -q internal-sonnet $settings && grep -q http://gateway $settings && grep -q closed-net $env || die 'the gaps were not filled'
check 'own gateway on a continued line'; run $old/install.sh; sed -i 's|^Environment=PATH=.*|Environment=PATH=/usr/bin:/bin \\\n  "ANTHROPIC_BASE_URL=http://night"|' $unit; untouched
check 'own gateway in another file'; run $old/install.sh; echo 'ANTHROPIC_BASE_URL="http://night"' > /etc/claude.env; sed -i 's|^EnvironmentFile=.*|EnvironmentFile=-/etc/claude.env|' $unit; untouched; says 'does not read'
check 'own sign-in'; run $old/install.sh; install -d -o nightagent $home/.claude; echo '{}' > $home/.claude/.credentials.json; untouched
check 'own wrapper'; run $old/install.sh; printf '#!/bin/sh\nexport ANTHROPIC_BASE_URL=http://night\n' > /usr/local/bin/run-claude; chmod 755 /usr/local/bin/run-claude
sed -i 's|command: \[claude,|command: [/usr/local/bin/run-claude,|' $config/nightagent.yaml; untouched
check 'wrapper named in the environment'; run $old/install.sh; echo "NIGHTAGENT_CLAUDE_COMMAND='[/usr/local/bin/run-claude, -p, \"{prompt}\"]'" >> $env; untouched
check 'password in the environment'; run $old/install.sh; sed -i "s|^  username: .*|  username: op|" $config/nightagent.yaml; grep -q '^  username: op' $config/nightagent.yaml || die 'no username'; echo NIGHTAGENT_SERVER_PASSWORD=secret >> $env; run $new/install.sh; imported
check 'settings file in extra_args'; run $new/install.sh --no-import-claude; sed -i 's|^  extra_args: .*|  extra_args: [--settings, /etc/site-claude.json]|' $config/nightagent.yaml; untouched
check 'wrapper that starts another program'; run $old/install.sh; printf '#!/bin/sh\nexec /opt/site/launch claude "$@"\n' > /usr/local/bin/run-claude; sed -i 's|command: \[claude,|command: [/usr/local/bin/run-claude,|' $config/nightagent.yaml; untouched
check 'another harness'; run $new/install.sh --no-import-claude; echo "NIGHTAGENT_HARNESS_COMMAND=[codex, exec, '{prompt}']" >> $env; untouched 'runs codex, not Claude Code'
says 'cannot run the program in harness.command'; grep -q 'may not reach\|runs Claude from' /log && die 'a warning about Claude'
run $new/install.sh --import-claude; [ ! -e $settings ] || die 'Claude settings were copied for codex'
check 'settings copied by root'; run $new/install.sh --no-import-claude; install -d -o nightagent $home/.claude; install -m 600 /home/op/.claude/settings.json $settings; run $new/install.sh; says "Fix: sudo chown -R nightagent $settings"
check 'settings folder made by root'; run $new/install.sh --no-import-claude; install -d -m 755 $home/.claude; run $new/install.sh; says "nothing was copied. Fix: sudo chown -R nightagent $home/.claude"; grep -q 'Copied to' /log && die 'it looks copied'
$(sed -n 's/.*Fix: sudo \(chown .*\)/\1/p' /log | tail -n 1); run $new/install.sh; imported
check 'settings folder that only root opens'; run $new/install.sh --no-import-claude; install -d -m 700 $home/.claude; install -m 600 /home/op/.claude/settings.json $settings; run $new/install.sh; says "Fix: sudo chown -R nightagent $home/.claude"
check 'settings that others can read'; run $new/install.sh --no-import-claude; install -d -o nightagent -m 755 $home/.claude; echo '{"theme":"dark"}' > $settings; chown nightagent: $settings; chmod 644 $settings; run $new/install.sh; imported; grep -q dark $settings && [ "$(stat -c %a $settings)" = 600 ] || die "the token is open: $(stat -c %a $settings)"
check 'settings linked to the operator'; run $new/install.sh --no-import-claude; install -d -o nightagent $home/.claude; ln -s /home/op/.claude/settings.json $settings; run $new/install.sh; says 'with install.sh --user'; grep -q 'sudo ch' /log && die 'the advice takes the settings away from op'
check 'launcher in Node'; run $old/install.sh; printf '#!/usr/bin/env node\nprocess.env.ANTHROPIC_BASE_URL = "http://night"\n' > /usr/local/bin/run-claude; sed -i 's|command: \[claude,|command: [/usr/local/bin/run-claude,|' $config/nightagent.yaml; untouched 'its own connection in /usr/local/bin/run-claude'
check 'wrapper of the operator'; install -d -o team /home/team/.claude /home/team/bin; echo '{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret"}}' > /home/team/.claude/settings.json; chown team: /home/team/.claude/settings.json
printf '#!/bin/sh\nexport ANTHROPIC_BASE_URL=http://op\n' > /home/team/bin/claude; chmod 755 /home/team/bin/claude; echo 'export PATH=/home/team/bin:$PATH' > /home/team/.profile
SUDO_USER=team run $new/install.sh; says 'Check: /home/team/bin/claude is a script that can set a gateway'
echo '{"env":{"ANTHROPIC_AUTH_TOKEN":"op-secret","ANTHROPIC_BASE_URL":"http://op"}}' > /home/team/.claude/settings.json; rm -rf $home/.claude; : > /log; SUDO_USER=team run $new/install.sh; grep -q 'Check: /home/team/bin' /log && die 'team has a gateway outside the script'; rm -rf /home/team/.claude /home/team/bin /home/team/.profile
check 'command that is not there'; run $new/install.sh; grep -q 'cannot run the program' /log && die 'a warning although claude is there'; sed -i 's|^  command: .*|  command:\n    - no-such-claude\n    - "{prompt}"|' $config/nightagent.yaml; run $new/install.sh; says 'nightagent cannot run the program in harness.command'
check 'own gateway in the claude script'; run $old/install.sh; mkdir -p /opt/site
printf '#!/bin/sh\nexport ANTHROPIC_BASE_URL=http://night\n' > /opt/site/claude; chmod 755 /opt/site/claude; sed -i 's|^Environment=PATH=.*|Environment=PATH=/opt/site:/usr/bin:/bin|' $unit; untouched 'its own connection in /opt/site/claude'
check 'own start script'; run $old/install.sh; sed -i 's|^ExecStart=|ExecStart=/opt/start.sh |' $unit; untouched 'starts NightAgent in its own way'
check 'another configuration file'; run $old/install.sh; sed -i 's|-config [^ ]*|-config /etc/site.yaml|' $unit; untouched 'starts NightAgent in its own way'

check 'run as the operator'; run $new/install.sh
install -d $unit.d; printf '[Service]\nUser=nobody\n' > $unit.d/override.conf # as systemctl edit does
install -d -o nightagent $config/share/inbox; touch $config/share/team.md; chown team:team $config/share/team.md
run $new/install.sh --user op; [ "$(cat $unit $unit.d/* | sed -n 's/^User=//p' | tail -n 1)" = op ] || die 'another account wins'
[ "$(stat -c %U $config $env $config/share/inbox | sort -u)" = op ] || die 'op cannot use the config'
[ "$(stat -c %U:%G $config/share/team.md)" = team:team ] || die 'a file of someone else changed hands'
grep -q closed-net $env || die 'the exported variable is missing'
echo 'export CLAUDE_CONFIG_DIR=/home/op/.claude' >> /home/op/.profile; run $new/install.sh --user op; grep -q 'CLAUDE_CONFIG_DIR=/home/op/.claude' $unit.d/zz-* || die 'the settings folder is missing'
echo 'exec true' >> /home/op/.profile; cp $unit.d/zz-* /before; run $new/install.sh --user op; cmp /before $unit.d/zz-* || die 'an unreadable profile changed the unit'; says 'could not be read'
cp -p /profile /home/op/.profile; rm -rf $home/.claude; cp $new/systemd/nightagent.env.example $env; run $new/install.sh --user nightagent; imported
! grep -q /home/op $unit.d/zz-* || die 'the service still uses the home of op'

check 'PATH of --user'; run $new/install.sh; mkdir -p /home/op/npm/bin /opt/node/bin; printf '#!/usr/bin/env node\n' > /home/op/npm/bin/claude; chmod 755 /home/op/npm/bin/claude
sed -i 's|^Environment=PATH=.*|Environment=PATH=/opt/git/bin:/usr/local/bin:/usr/bin:/bin|' $unit; echo 'export PATH=/home/op/npm/bin:/opt/node/bin:$PATH' >> /home/op/.profile
run $new/install.sh --user op; grep -q '^Environment="PATH=/opt/git/bin:/home/op/npm/bin:/opt/node/bin:.*/usr/bin:/bin[:"]' $unit.d/zz-* || die "$(grep PATH $unit.d/zz-*)"
cp $unit.d/zz-* /before; run $new/install.sh --user op; cmp /before $unit.d/zz-* || die 'PATH grows with every installation'
rm -rf /home/op/npm
check 'share out of reach'; run $new/install.sh; rm -rf /data; install -d -o nightagent -m 750 /data; sed -i 's|^  share: share|  share: /data|' $config/nightagent.yaml; run $new/install.sh --user op; says 'FAIL share folders'; says 'op cannot use every folder'
check 'share out of reach, named in the environment'; run $new/install.sh; echo NIGHTAGENT_FOLDERS_SHARE=/data >> $env; run $new/install.sh --user op; says 'op cannot use every folder'
check 'host without Node'; command -v node && die 'this check needs a host without Node'; run $new/install.sh; says 'found no working Node here, so Node v24'
sed -i '/^recurring:/,/scripts_enabled:/s|enabled: false|enabled: true|' $config/nightagent.yaml
runuser -u nightagent -- env PATH=/usr/bin:/bin $app/bin/nightagent -config $config/nightagent.yaml doctor > /doctor 2>&1 || true; grep -qx 'OK schedule scripts' /doctor || die "$(grep 'schedule scripts' /doctor)"
run $new/uninstall.sh; [ ! -e $app/bin/nightagent-node ] || die 'node is left'
check 'no room for Node'; (ulimit -f 60000; run $new/install.sh); imported; says 'could not be installed'; [ -z "$(find $app/bin -name 'nightagent-node*')" ] || die 'half a Node is left'
host_node() { printf '#!/bin/sh\n%s\n' "$1" > /usr/local/bin/node; chmod 755 /usr/local/bin/node; }
check 'host with Node'; run $new/install.sh; [ -e $app/bin/nightagent-node ] || die 'no Node'; host_node 'echo v22.0.0'; run $new/install.sh; [ ! -e $app/bin/nightagent-node ] || die 'the Node of the host is ignored'
check 'host with a Node that does not run'; host_node 'exit 126'; run $new/install.sh; says 'found no working Node here'
sed -i '/^recurring:/,/scripts_enabled:/s|enabled: false|enabled: true|' $config/nightagent.yaml
runuser -u nightagent -- env PATH=/usr/local/bin:/usr/bin:/bin $app/bin/nightagent -config $config/nightagent.yaml doctor > /doctor 2>&1 || true; grep -qx 'OK schedule scripts' /doctor || die "$(grep 'schedule scripts' /doctor)"
check 'standalone in a folder with a Node'; rm /usr/local/bin/node; mkdir -p /srv/tools/bin; echo 'the Node of the host' > /srv/tools/bin/node
run $new/install.sh --prefix /srv/tools --no-systemd; [ -x /srv/tools/bin/nightagent-node ] || die 'no Node'; grep -qx 'the Node of the host' /srv/tools/bin/node || die 'the Node of the host was replaced'
run $new/uninstall.sh --prefix /srv/tools; [ ! -e /srv/tools/bin/nightagent-node ] || die 'node is left'; grep -qx 'the Node of the host' /srv/tools/bin/node || die 'the Node of the host was removed'
check 'scheduled folder out of reach'; run $new/install.sh; rm -rf /data; install -d -o nightagent -m 750 /data; sed -i 's|^  scheduled: .*|  scheduled: /data|; /^recurring:/,/enabled:/s|enabled: false|enabled: true|' $config/nightagent.yaml
run $new/install.sh --user op; says 'FAIL scheduled folder'; says 'op cannot use every folder'
check 'config of someone else'; run $new/install.sh; chown -R team $config; chown nightagent $env $config/nightagent.yaml; chmod -R g+rX $config; rm $config/templates/map.txt; touch $config/share/team.md; chown team:team $config/share/team.md
run $new/install.sh; says 'cannot write'; [ "$(stat -c %U $config/share/team.md $config | sort -u)" = team ] || die 'an upgrade took the files over'
check 'unit that is hard to read'; run $old/install.sh; install -d $unit.d; printf '[Service]\nEnvironment="BROKEN=1\nEnvironment=ANTHROPIC_BASE_URL=http://night' > $unit.d/a.conf; printf '[Service]\nUser=nightagent' > $unit.d/b.conf; untouched
check 'environment file reset'; run $old/install.sh; install -d $unit.d; printf '[Service]\nEnvironmentFile=\n' > $unit.d/a.conf; run $new/install.sh; says 'does not read'
check 'settings folder out of reach'; run $new/install.sh --no-import-claude; echo CLAUDE_CONFIG_DIR=/home/op/.claude >> $env; run $new/install.sh; says 'which nightagent cannot use'
check 'edited unit of the operator'; run $old/install.sh; sed -i 's/^User=.*/User=op/; s|^Environment=HOME=.*|Environment=HOME=/home/op|' $unit; cp $unit /before
echo 'export CLAUDE_CONFIG_DIR=/home/op/.claude' >> /home/op/.profile
run $new/install.sh; cmp /before $unit || die 'the unit was replaced'; says 'Kept your edited'; grep -q closed-net $env && grep -q CLAUDE_CONFIG_DIR $env || die 'variables are missing'
for edit in 's/^User=.*/User=root/' '/^User=/d'; do # systemd runs a unit without a user as root
check "unit that runs as root ($edit)"; run $new/install.sh; sed -i "$edit" $unit; touch $config/share/team.md; chown team:team $config/share/team.md; run $new/install.sh; says 'runs as root'
[ "$(stat -c %U:%G $config/share $config/share/team.md | tr '\n' ' ')" = 'nightagent:nightagent team:team ' ] || die 'the share changed hands'
done

check 'share of root and a team'; run $new/install.sh; chown root:team $config/share; chmod 2770 $config/share; run $new/install.sh
[ "$(stat -c %U:%G:%a $config/share)" = nightagent:team:2770 ] || die "the team lost the share: $(stat -c %U:%G:%a $config/share)"
check 'unreadable profile'; echo 'exec true' >> /home/op/.profile; run $new/install.sh; says 'could not be read'; grep -q op-secret $settings || die 'the settings file was not copied'
cp -p /profile /home/op/.profile; run $new/install.sh --import-claude; imported
check 'login variables of the host'; cp -p /etc/environment /before 2>/dev/null || : > /before; echo 'NO_PROXY=".site"' >> /etc/environment; run $new/install.sh; cp -p /before /etc/environment; grep -q "NO_PROXY='.site'" $env || die 'missing'
check 'service account with a login shell'; run $new/install.sh --no-import-claude; usermod -s /bin/bash nightagent; run $new/install.sh; usermod -s /usr/sbin/nologin nightagent; imported
check 'root shell'; rm -rf /root/.claude; run $new/install.sh --no-import-claude; env -u SUDO_USER sh $new/install.sh >> /log 2>&1 || die 'the installation failed'; says 'may not reach Claude yet'
install -d /root/.claude; echo '{"env":{"ANTHROPIC_BASE_URL":"http://root-gateway"}}' > /root/.claude/settings.json; env -u SUDO_USER sh $new/install.sh >> /log 2>&1; grep -q root-gateway $settings || die 'nothing was copied'; rm -rf /root/.claude

check 'links out of config'; run $new/install.sh; rm -rf $config/templates $config/nightagent.yaml; ln -s /etc $config/templates; ln -s /etc/shadow $config/nightagent.yaml; chown -h nightagent: $config/templates $config/nightagent.yaml
before=$(ls -ln /etc); sh $new/install.sh >> /log 2>&1 || true; [ "$before" = "$(ls -ln /etc)" ] || die 'the installer followed a link'
check 'standalone in a folder of others'; mkdir -p /srv/shared/bin; chmod 755 /srv/shared /srv/shared/bin
run $new/install.sh --prefix /srv/shared --no-systemd; [ "$(stat -c %a /srv/shared /srv/shared/bin | sort -u)" = 755 ] || die 'others lost access to the folder'
[ "$(stat -c %a /srv/shared/config)" = 750 ] || die 'the configuration is open to others'; run $new/uninstall.sh --prefix /srv/shared
run $new/install.sh --prefix /srv/new --no-systemd; [ "$(stat -c %a /srv/new /srv/new/bin /srv/new/config | sort -u)" = 750 ] || die 'a new folder is open to others'; rm -rf /srv/shared /srv/new
check done; echo 'All ways to install keep what Claude needs, and leave a working service and the operator alone.'
