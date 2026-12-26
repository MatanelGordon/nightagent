#!/bin/sh
set -eu
export LC_ALL=C # drop-ins are read in systemd's order

archive=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
prefix=/opt/nightagent
service=1
account=
import=once
program=
unit=/etc/systemd/system/nightagent.service
while [ "$#" -gt 0 ]; do
  case "$1" in
    --prefix) [ "$#" -ge 2 ] || exit 2; prefix=$2; shift ;;
    --no-systemd) service=0 ;;
    --user) [ "$#" -ge 2 ] || exit 2; account=$2; shift ;;
    --import-claude) import=always ;;
    --no-import-claude) import=never ;;
    --program) [ "$#" -ge 2 ] && [ -n "$2" ] || exit 2; program=$2; shift ;;
    *) printf 'Usage: %s [--user ACCOUNT] [--import-claude | --no-import-claude] [--prefix ABSOLUTE_PATH --no-systemd] [--program FILE]\n' "$0" >&2; exit 2 ;;
  esac
  shift
done
case "$prefix" in /|*[!A-Za-z0-9_./-]*|*/../*|*/..|[!/]*) echo 'Use a safe absolute installation directory.' >&2; exit 2 ;; esac
if [ "$service" = 1 ] && [ "$prefix" != /opt/nightagent ]; then
  echo 'The systemd installation uses /opt/nightagent. Use --no-systemd with --prefix.' >&2
  exit 2
fi
if [ "$service" = 1 ] && [ "$(id -u)" != 0 ]; then echo 'Run the systemd installer with sudo.' >&2; exit 1; fi
if [ "$service" = 0 ] && [ -n "$account" ]; then echo '--user needs the systemd installation.' >&2; exit 2; fi
if [ -n "$account" ] && [ "$account" != nightagent ] && ! id "$account" >/dev/null 2>&1; then
  printf 'There is no account named %s.\n' "$account" >&2
  exit 2
fi
case "$(uname -s):$(uname -m)" in
  Linux:x86_64) arch=amd64 ;;
  Linux:aarch64|Linux:arm64) arch=arm64 ;;
  *) echo 'NightAgent packages support Linux x86_64 and aarch64.' >&2; exit 1 ;;
esac
# The released program, or with --program one built from changed source by rebuild.sh.
# Only a compiled program: the system would run a text file as a script.
binary=$archive/bin/nightagent-linux-$arch
refuse_program() { printf '%s is not a NightAgent program that runs here.\n' "$program" >&2; exit 2; }
if [ -n "$program" ]; then
  case "$program" in /*) binary=$program ;; *) binary=$(pwd)/$program ;; esac
  [ -f "$binary" ] && [ -x "$binary" ] && [ "$(head -c 4 "$binary" | od -An -c | tr -d ' \n')" = '177ELF' ] || refuse_program
fi

# Every value of a directive in the installed unit and its drop-ins, in the order systemd reads them.
# A line that ends in a backslash goes on in the next one, and an empty value clears the earlier ones.
unit_lines() { # DIRECTIVE [FILE TO SKIP]
  for part in "$unit" "$unit".d/*.conf; do
    if [ -f "$part" ] && [ "$part" != "${2:-}" ]; then cat "$part"; echo; fi
  done | sed -e ':a' -e '/\\$/{' -e 'N' -e 's/\\\n/ /' -e 'ba' -e '}' |
    sed -n "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*//p" |
    awk 'NF { line[++n] = $0; next } { n = 0 } END { for (i = 1; i <= n; i++) print line[i] }'
}
# xargs splits and unquotes like systemd. It stops at a line it cannot read, so each one gets its own.
unit_environment() {
  unit_lines Environment "${1:-}" | while IFS= read -r line; do
    printf '%s\n' "$line" | xargs -n 1 printf '%s\n' 2>/dev/null || :
  done
}
# The NAME=value lines the service gives Claude, the last one wins.
service_environment() {
  unit_environment
  unit_lines EnvironmentFile | sed 's/^-//' | while read -r file; do
    if [ -f "$file" ]; then cat "$file"; echo; fi
  done
}
service_value() { service_environment | sed -n "s/^$1=//p" | tr -d "\"'" | tail -n 1; }
service_path() {
  value=$(service_value PATH)
  printf '%s' "${value:-/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin}" # systemd's own default
}
# Joins lists of folders, without repeats and without names a unit would need to escape.
join_path() { printf '%s\n' "$@" | tr ':' '\n' | awk '/^\// && !/["\\]/ && !seen[$0]++' | paste -s -d : -; }
home_of() { getent passwd "$1" | cut -d: -f6; }
shell_of() { getent passwd "$1" | cut -d: -f7; }

# Writes the variables of an operator's terminal to a file, NUL-separated. A closed network often
# exports its gateway, proxy and certificates from a shell profile, which systemd never reads.
# The marker proves that the profile ran to its end. setsid keeps the shell away from this terminal.
terminal_environment() {
  shell=$(shell_of "$1")
  shell=${shell:-/bin/sh}
  case "$shell" in *csh) flags=-ic ;; *) flags=-lic ;; esac # csh cannot combine -l
  probe='printf "\0NIGHTAGENT_CLAUDE=%s\0" "$(command -v claude || ls "$HOME/.claude/local/claude")"; exec env -0'
  setsid timeout 20 runuser -u "$1" -- env -i HOME="$(home_of "$1")" USER="$1" LOGNAME="$1" \
    SHELL="$shell" TERM=dumb PATH=/usr/local/bin:/usr/bin:/bin NIGHTAGENT_PROBE="$probe" \
    "$shell" "$flags" 'exec /bin/sh -c "$NIGHTAGENT_PROBE"' </dev/null >"$2" 2>/dev/null || :
  tr '\0' '\n' <"$2" | grep -q '^NIGHTAGENT_CLAUDE='
}
terminal_value() { tr '\n\0' ' \n' <"$2" | sed -n "s/^$1=//p" | tail -n 1; }

# The service account owns config, so files in it are written as that account. Root would follow a link there.
as_account() { if [ "$service" = 1 ]; then ( cd / && runuser -u "$account" -- "$@" ); else "$@"; fi; }
put() { # MODE SOURCE DESTINATION
  as_account sh -c 'umask 077; cat >"$2.new" && chmod "$1" "$2.new" && mv -fT "$2.new" "$2"' sh "$1" "$3" <"$2" 2>/dev/null || cannot_write "$3"
}
cannot_write() { printf '%s cannot write %s. Correct the owner and install again.\n' "${account:-This account}" "$1" >&2; }
cannot_take() { printf 'Give %s access to the files in %s.\n' "$account" "$prefix/config" >&2; }
# getent says 2 for a number that it does not find, and something else when it could not look.
without_account() { found=0; getent passwd "$1" >/dev/null || found=$?; [ "$found" = 2 ]; }

umask 027
# Developer source, caches and toolchains are never installed. The runtime
# tree is still verified before any of it is copied into place.
( cd "$archive" && grep -v -e '^[0-9a-f]*  \./src/' -e '^[0-9a-f]*  \./npm-cache/' -e '^[0-9a-f]*  \./toolchain/' SHA256SUMS | sha256sum -c --quiet - )
if [ "$service" = 1 ]; then
  incoming=$(mktemp -d /tmp/nightagent-install.XXXXXX)
  trap 'rm -rf "$incoming"' EXIT
  trap 'exit 1' HUP INT TERM
  previous=$(unit_lines User | tail -n 1)
  [ -n "$previous" ] || [ ! -f "$unit" ] || previous=root # as systemd does without a User line
  chosen=$account
  account=${account:-${previous:-nightagent}}
  if [ "$account" = nightagent ] && ! id nightagent >/dev/null 2>&1; then
    useradd -r -U -d /var/lib/nightagent -m -s /sbin/nologin nightagent
  fi
  id "$account" >/dev/null 2>&1 || { printf '%s runs as %s, which does not exist. Choose an account with --user.\n' "$unit" "$account" >&2; exit 1; }
  group=$(id -gn "$account")
  if [ "$account" = nightagent ]; then
    install -d -m 0750 -o nightagent -g "$group" /var/lib/nightagent
  fi
  install -d -m 0755 "$prefix" "$prefix/bin"
  # A folder kept from another machine names its owner by number, and a new machine may have no account
  # with it. Those files are of the service that ran there. Files of any other number stay.
  if [ "$account" != root ]; then
    for number in $(stat -c %u "$prefix/config" "$prefix/config/nightagent.yaml" "$prefix/config/nightagent.env" 2>/dev/null | sort -u); do
      if without_account "$number"; then
        if chown -R --from="$number" "$account" "$prefix/config"; then
          printf 'Number %s has no account here. Its files in %s now belong to %s.\n' "$number" "$prefix/config" "$account"
        else
          cannot_take
        fi
      fi
    done
  fi
  owner=$(stat -c %u "$prefix/config" 2>/dev/null || :)
  [ -n "$owner" ] || install -d -m 0750 -o "$account" -g "$group" "$prefix/config"
  # A new account gets the files of the one before it. Anyone else's files and the groups stay, and root
  # needs nothing. An upgrade leaves a config folder that somebody else looks after alone.
  moved=0
  if [ -n "$owner" ] && [ "$owner" != "$(id -u "$account")" ] && [ "$account" != root ]; then
    case "$chosen:$owner" in ?*:*|:0|":$(id -u nightagent 2>/dev/null || :)") moved=1 ;; esac
    [ -e "$unit" ] || moved=1
  fi
  if [ "$moved" = 1 ]; then
    chown -R --from="$owner" "$account" "$prefix/config" || cannot_take
  fi
  # A file put here with sudo belongs to root, and the service cannot read it. Links are not followed.
  # The group stays: a team can work in the share through it.
  find "$prefix/config" "$prefix/config/templates" "$prefix/config/themes" -maxdepth 1 -user root -exec chown -h "$account" {} + 2>/dev/null || :
else
  # PREFIX can be a folder that others use, such as /usr/local. Only the folders made here get umask 027.
  mkdir -p "$prefix/bin"
  install -d -m 0750 "$prefix/config"
fi

install -m 0755 "$binary" "$prefix/bin/.nightagent.new"
if [ -n "$program" ]; then
  # The copy that is installed runs once, as the account of the service and never as root.
  installed=$(as_account timeout 10 "$prefix/bin/.nightagent.new" version </dev/null 2>/dev/null || :)
  case "$installed" in
    'NightAgent '*) ;;
    *) rm -f "$prefix/bin/.nightagent.new"; refuse_program ;;
  esac
fi
mv -f "$prefix/bin/.nightagent.new" "$prefix/bin/nightagent"
[ -z "$program" ] || printf 'Installed %s from %s in place of the released program. Restart the service to use it.\n' "$installed" "$binary"
# JavaScript schedules run with the Node of this host, or else with the one in this release.
# That one has its own name, because PREFIX can be a folder with a Node of the host.
provide_node() { # PATH
  node=$prefix/bin/nightagent-node
  if as_account env PATH="$1" node --version >/dev/null 2>&1; then
    rm -f "$node"
    return 0
  fi
  if install -m 0755 "$archive/bin/node-linux-$arch" "$node.new" && version=$("$node.new" --version 2>/dev/null); then
    mv -f "$node.new" "$node"
    printf 'NightAgent found no working Node here, so Node %s was installed for JavaScript schedules: %s\n' "$version" "$node"
  else
    rm -f "$node.new"
    printf 'This system has no working Node, and the one in this release could not be installed or does not run here. Only JavaScript schedules need it.\n' >&2
  fi
}
for folder in templates themes share; do
  [ -e "$prefix/config/$folder" ] || as_account mkdir -m 0750 "$prefix/config/$folder" 2>/dev/null || cannot_write "$prefix/config/$folder"
done
[ -e "$prefix/config/nightagent.yaml" ] || put 0600 "$archive/nightagent.example.yaml" "$prefix/config/nightagent.yaml"
[ -e "$prefix/config/nightagent.env" ] || put 0600 "$archive/systemd/nightagent.env.example" "$prefix/config/nightagent.env"
# A template or a theme that is already there may be the owner's own version, so it stays.
for shipped in "$archive"/templates/* "$archive"/themes/*; do
  destination="$prefix/config/${shipped#"$archive"/}"
  [ -e "$destination" ] || put 0640 "$shipped" "$destination"
done
put 0640 "$archive/claude/CLAUDE.md.template" "$prefix/config/CLAUDE.md.template"
install -d -m 0755 "$prefix/docs" "$prefix/docs/screenshots"
for doc in "$archive"/docs/*.md; do install -m 0644 "$doc" "$prefix/docs/"; done
for image in "$archive"/docs/screenshots/*.png; do
  if [ -f "$image" ]; then install -m 0644 "$image" "$prefix/docs/screenshots/"; fi
done
if [ "$service" = 0 ]; then
  provide_node "$PATH"
  printf 'Installed NightAgent at %s\n' "$prefix"
  exit 0
fi

# An edited unit can hold the account, home or variables Claude needs, so it is never replaced.
if [ ! -e "$unit" ] || cmp -s "$archive/systemd/nightagent.service" "$unit"; then
  install -m 0644 "$archive/systemd/nightagent.service" "$unit"
else
  install -m 0644 "$archive/systemd/nightagent.service" "$prefix/nightagent.service.new"
  printf 'Kept your edited %s. The version from this release is %s.\n' "$unit" "$prefix/nightagent.service.new"
fi

# Claude already works for the operator: an account of a person that the service runs as, or else
# whoever runs this installer.
operator=$account
case "$account:$(shell_of "$account")" in nightagent:*|*/nologin|*/false) operator=${SUDO_USER:-root} ;; esac
profile=1
terminal_environment "$operator" "$incoming/env" || profile=0
claude=$(terminal_value NIGHTAGENT_CLAUDE "$incoming/env")
claude_home=$(terminal_value CLAUDE_CONFIG_DIR "$incoming/env")

dropin="$unit.d/zz-nightagent-user.conf" # read after the override.conf of systemctl edit
if [ -n "$chosen" ] && [ "$profile" = 0 ] && [ "$operator" = "$account" ] && grep -qx "User=$account" "$dropin" 2>/dev/null; then
  printf 'Kept %s, because the shell profile of %s could not be read.\n' "$dropin" "$account" >&2
elif [ -n "$chosen" ]; then
  # Claude can need more than its own folder, such as that of node. Folders added to the unit come first,
  # then the PATH of the terminal where Claude works.
  path=$(unit_environment "$dropin" | sed -n 's/^PATH=//p' | tail -n 1 | tr ':' '\n' | grep -vx -e /usr/local/bin -e /usr/bin -e /bin || :)
  set -- "HOME=$(home_of "$account")"
  if [ "$operator" = "$account" ]; then
    path="$path:$(terminal_value PATH "$incoming/env"):${claude%/*}"
    [ -z "$claude_home" ] || set -- "$@" "CLAUDE_CONFIG_DIR=$claude_home"
  fi
  path=$(join_path "$path" /usr/local/bin:/usr/bin:/bin)
  install -d -m 0755 "$unit.d"
  {
    printf '# Written by install.sh --user %s.\n[Service]\nUser=%s\n' "$account" "$account"
    for setting in "$@" "PATH=$path"; do
      printf 'Environment="%s"\n' "$(printf '%s' "$setting" | sed 's/%/%%/g')"
    done
  } > "$incoming/user.conf"
  install -m 0644 "$incoming/user.conf" "$dropin"
fi
systemctl daemon-reload
systemctl enable nightagent.service
provide_node "$(service_path)"

service_home=$(service_value HOME)
service_home=${service_home:-$(home_of "$account")}
service_claude=$(service_value CLAUDE_CONFIG_DIR)
if [ -z "$service_claude" ] && [ "$service_home" = "$(home_of "$operator")" ]; then service_claude=$claude_home; fi
if [ -n "$service_claude" ] && ! as_account sh -c 'mkdir -p "$1" && [ -w "$1" ]' sh "$service_claude" 2>/dev/null; then
  printf 'CLAUDE_CONFIG_DIR of the service is %s, which %s cannot use. Correct it in %s or in the unit, then install again.\n' "$service_claude" "$account" "$prefix/config/nightagent.env" >&2
  import=never
fi
service_claude=${service_claude:-$service_home/.claude}
usual=0 # whether the unit starts this NightAgent with this configuration
case "$(unit_lines ExecStart | tail -n 1)" in
  "$prefix/bin/nightagent "*-config[\ =]"$prefix/config/nightagent.yaml "*) usual=1 ;;
esac
if [ "$import" = once ] && [ "$usual" = 0 ]; then
  import=never
  printf 'Your unit starts NightAgent in its own way, which can include a gateway. No Claude settings were copied. Use --import-claude to copy them.\n'
fi
settings="${claude_home:-$(home_of "$operator")/.claude}/settings.json"
# The operator reads their settings, because root cannot read every network home. After the chown, root
# writes nothing here any more.
if [ "$import" != never ] && [ "$settings" != "$service_claude/settings.json" ]; then
  ( cd / && runuser -u "$operator" -- sh -c 'if [ -e "$1" ]; then cat "$1"; else echo "{}"; fi' sh "$settings" ) > "$incoming/settings.json" ||
    printf '%s cannot read %s.\n' "$operator" "$settings" >&2
fi
# Their claude can be a script that sets the gateway. Claude's own script is long and says nothing.
if [ "$import" != never ] && [ -n "$claude" ]; then
  ( cd / && runuser -u "$operator" -- sh -c 'case "$(readlink -f "$1")" in */@anthropic-ai/claude-code/*) ;; *) head -c 65536 "$1" ;; esac' sh "$claude" ) > "$incoming/claude" 2>/dev/null || :
fi
service_environment > "$incoming/service"
chown -R "$account:$group" "$incoming"
# Runs a command of NightAgent as the service would, with its account, home and variables.
as_service() { # SECONDS COMMAND...
  seconds=$1; shift
  as_account env USER="$account" LOGNAME="$account" HOME="$service_home" PATH="$(service_path)" timeout "$seconds" "$prefix/bin/nightagent" -environment "$incoming/service" -config "$prefix/config/nightagent.yaml" "$@"
}
if [ "$import" != never ]; then
  set -- -settings "$service_claude/settings.json" -service-env "$incoming/service"
  [ "$import" = always ] || set -- "$@" -only-new
  [ ! -r /etc/environment ] || set -- "$@" -env-from /etc/environment
  [ "$profile" = 0 ] || set -- "$@" -env-from "$incoming/env"
  # Without -settings-from, the service shares the operator's file and it stays as it is.
  [ "$settings" = "$service_claude/settings.json" ] || set -- "$@" -settings-from "$incoming/settings.json"
  [ ! -s "$incoming/claude" ] || set -- "$@" -claude-from "$incoming/claude"
  printf 'Copying the Claude settings that work for %s (%s and the shell profile) to the NightAgent service. Nothing that is already set changes.\n' "$operator" "$settings"
  if ! as_service 60 claude-import "$@"; then
    printf 'NightAgent may not reach Claude yet. Install again with sudo from the account where Claude works (this was %s), choose that account with --user, or add the gateway and token by hand (docs/OPERATIONS.md).\n' "$operator" >&2
  fi
  if [ "$profile" = 0 ]; then
    printf 'The shell profile of %s could not be read, so variables it exports can be missing. Add them to %s, or fix the profile and install again with --import-claude.\n' "$operator" "$prefix/config/nightagent.env" >&2
  fi
  if ! unit_lines EnvironmentFile | grep -q "$prefix/config/nightagent.env"; then
    printf 'Your unit does not read %s. Add EnvironmentFile=-%s to it.\n' "$prefix/config/nightagent.env" "$prefix/config/nightagent.env" >&2
  fi
fi

if [ "$usual" = 1 ] && as_service 20 diagnostics 2>/dev/null | grep -q '"harness": "unavailable'; then
  as_account env PATH="$(service_path)" sh -c 'command -v claude' >/dev/null 2>&1 && claude=
  printf '%s cannot run the program in harness.command. Set it to a path that %s can run, or choose an account with --user.%s\n' "$account" "$account" "${claude:+ $operator runs Claude from $claude.}"
fi
# The account of --user may have no access to folders that are kept outside config.
if [ -n "$chosen" ] && as_service 20 doctor 2>&1 |
  grep -E '^FAIL (share folders|scheduled folder|[a-z]+ writable):' >&2; then
  printf '%s cannot use every folder named in nightagent.yaml. Give it access, or the service cannot start or run recurring prompts.\n' "$account" >&2
fi
printf '%s\n' 'Configure /opt/nightagent/config/nightagent.yaml and nightagent.env, then run sudo systemctl restart nightagent.'
printf 'NightAgent runs as %s. Its Claude settings are in %s. Check them with doctor (docs/OPERATIONS.md).\n' "$account" "$service_claude"
printf 'To add the settings NightAgent wants to them without losing any, run claude-setup -dry-run as %s.\n' "$account"
