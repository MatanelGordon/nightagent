#!/bin/sh
set -eu

archive=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
prefix=/opt/nightagent
service=1
while [ "$#" -gt 0 ]; do
  case "$1" in
    --prefix) [ "$#" -ge 2 ] || exit 2; prefix=$2; shift ;;
    --no-systemd) service=0 ;;
    *) printf 'Usage: %s [--prefix ABSOLUTE_PATH --no-systemd]\n' "$0" >&2; exit 2 ;;
  esac
  shift
done
case "$prefix" in /|*[!A-Za-z0-9_./-]*|*/../*|*/..|[!/]*) echo 'Use a safe absolute installation directory.' >&2; exit 2 ;; esac
if [ "$service" = 1 ] && [ "$prefix" != /opt/nightagent ]; then
  echo 'The systemd installation uses /opt/nightagent. Use --no-systemd with --prefix.' >&2
  exit 2
fi
if [ "$service" = 1 ] && [ "$(id -u)" != 0 ]; then echo 'Run the systemd installer with sudo.' >&2; exit 1; fi
case "$(uname -s):$(uname -m)" in
  Linux:x86_64) arch=amd64 ;;
  Linux:aarch64|Linux:arm64) arch=arm64 ;;
  *) echo 'NightAgent packages support Linux x86_64 and aarch64.' >&2; exit 1 ;;
esac

umask 027
( cd "$archive" && sha256sum -c --quiet SHA256SUMS )
if [ "$service" = 1 ]; then
  if ! id nightagent >/dev/null 2>&1; then
    useradd -r -U -d /var/lib/nightagent -m -s /sbin/nologin nightagent
  fi
  install -d -m 0750 -o nightagent -g "$(id -gn nightagent)" /var/lib/nightagent
  install -d -m 0755 "$prefix" "$prefix/bin"
  install -d -m 0750 -o nightagent -g "$(id -gn nightagent)" "$prefix/config"
else
  install -d -m 0750 "$prefix" "$prefix/bin" "$prefix/config"
fi

install -m 0755 "$archive/bin/nightagent-linux-$arch" "$prefix/bin/.nightagent.new"
mv -f "$prefix/bin/.nightagent.new" "$prefix/bin/nightagent"
for fake in fake-claude fake-vllm; do
  install -m 0755 "$archive/testdata/bin/$fake-linux-$arch" "$prefix/bin/$fake"
done
install -d -m 0750 "$prefix/config/templates" "$prefix/config/share"
install -d -m 0755 "$prefix/docs" "$prefix/docs/screenshots"
if [ ! -e "$prefix/config/nightagent.yaml" ]; then
  install -m 0600 "$archive/nightagent.example.yaml" "$prefix/config/nightagent.yaml"
fi
if [ ! -e "$prefix/config/nightagent.env" ]; then
  install -m 0600 "$archive/systemd/nightagent.env.example" "$prefix/config/nightagent.env"
fi
for template in "$archive"/templates/*; do
  destination="$prefix/config/templates/${template##*/}"
  [ -e "$destination" ] || install -m 0640 "$template" "$destination"
done
for doc in "$archive"/docs/*.md; do install -m 0644 "$doc" "$prefix/docs/"; done
for image in "$archive"/docs/screenshots/*.png; do
  if [ -f "$image" ]; then install -m 0644 "$image" "$prefix/docs/screenshots/"; fi
done
install -m 0640 "$archive/claude/CLAUDE.md.template" "$prefix/config/CLAUDE.md.template"
if [ "$service" = 1 ]; then
  group=$(id -gn nightagent)
  chown nightagent:"$group" "$prefix/config" "$prefix/config/nightagent.yaml" "$prefix/config/nightagent.env" "$prefix/config/CLAUDE.md.template" "$prefix/config/share" "$prefix/config/templates"
  for template in "$prefix"/config/templates/*; do
    [ -f "$template" ] && chown nightagent:"$group" "$template"
  done
  install -m 0644 "$archive/systemd/nightagent.service" /etc/systemd/system/nightagent.service
  systemctl daemon-reload
  systemctl enable nightagent.service
  printf '%s\n' 'Configure /opt/nightagent/config/nightagent.yaml and nightagent.env, then run sudo systemctl start nightagent.'
  printf '%s\n' 'To add NightAgent'"'"'s Claude settings without losing yours, run claude-setup -dry-run as the nightagent user (docs/OPERATIONS.md).'
else
  printf 'Installed NightAgent at %s\n' "$prefix"
fi
