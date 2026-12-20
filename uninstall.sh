#!/bin/sh
set -eu
if [ "$#" -eq 2 ] && [ "$1" = --prefix ]; then
  prefix=$2
  case "$prefix" in /|/opt/nightagent|*[!A-Za-z0-9_./-]*|*/../*|*/..|[!/]*) echo 'Use the absolute --no-systemd prefix.' >&2; exit 2 ;; esac
  rm -f "$prefix/bin/nightagent" "$prefix/bin/fake-claude" "$prefix/bin/fake-vllm" "$prefix/bin/nightagent-node"
  printf 'Kept configuration and share data in %s\n' "$prefix/config"
  exit 0
fi
[ "$#" -eq 0 ] && [ "$(id -u)" = 0 ] || { echo 'Run with sudo, or use --prefix for a standalone install.' >&2; exit 2; }
if [ -f /etc/systemd/system/nightagent.service ]; then
  systemctl stop nightagent.service
  systemctl disable nightagent.service
  if ! cmp -s "$(dirname -- "$0")/systemd/nightagent.service" /etc/systemd/system/nightagent.service; then
    install -m 0644 /etc/systemd/system/nightagent.service /opt/nightagent/nightagent.service.old
    printf '%s\n' 'Saved your edited unit as /opt/nightagent/nightagent.service.old.'
  fi
  rm -f /etc/systemd/system/nightagent.service /etc/systemd/system/nightagent.service.d/zz-nightagent-user.conf
  rmdir /etc/systemd/system/nightagent.service.d 2>/dev/null || :
  systemctl daemon-reload
fi
rm -f /opt/nightagent/bin/nightagent /opt/nightagent/bin/fake-claude /opt/nightagent/bin/fake-vllm /opt/nightagent/bin/nightagent-node
printf '%s\n' 'Kept /opt/nightagent/config and the nightagent service user.'
