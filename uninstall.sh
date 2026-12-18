#!/bin/sh
set -eu
if [ "$#" -eq 2 ] && [ "$1" = --prefix ]; then
  prefix=$2
  case "$prefix" in /|/opt/nightagent|*[!A-Za-z0-9_./-]*|*/../*|*/..|[!/]*) echo 'Use the absolute --no-systemd prefix.' >&2; exit 2 ;; esac
  rm -f "$prefix/bin/nightagent" "$prefix/bin/fake-claude" "$prefix/bin/fake-vllm"
  printf 'Kept configuration and share data in %s\n' "$prefix/config"
  exit 0
fi
[ "$#" -eq 0 ] && [ "$(id -u)" = 0 ] || { echo 'Run with sudo, or use --prefix for a standalone install.' >&2; exit 2; }
if [ -f /etc/systemd/system/nightagent.service ]; then
  systemctl stop nightagent.service
  systemctl disable nightagent.service
  rm -f /etc/systemd/system/nightagent.service
  systemctl daemon-reload
fi
rm -f /opt/nightagent/bin/nightagent /opt/nightagent/bin/fake-claude /opt/nightagent/bin/fake-vllm
printf '%s\n' 'Kept /opt/nightagent/config and the nightagent service user.'
