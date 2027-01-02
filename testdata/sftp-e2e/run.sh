#!/usr/bin/env bash
# Runs the end-to-end test of the SFTP source against the server of this folder.
# e2e.ps1 (the driver) starts the server and calls this in the repository root:
# the client key is /home/runner/extra/client_key and the public host key is
# /home/runner/extra/host_key.pub. The server is the host "sftp".
set -euo pipefail
extra=/home/runner/extra
keys=$(mktemp -d)
trap 'rm -rf "$keys"' EXIT
# The files arrive with loose modes, and maybe with CRLF line ends.
tr -d '\r' < "$extra/client_key" > "$keys/client_key"
tr -d '\r' < "$extra/host_key.pub" > "$keys/host_key.pub"
chmod 600 "$keys/client_key"
make ui > "$keys/ui.log" 2>&1 || { tail -30 "$keys/ui.log"; exit 1; }
NIGHTAGENT_SFTP_E2E=sftp:2222 NIGHTAGENT_SFTP_E2E_KEYS="$keys" \
  go test -mod=vendor -race -count=1 -run TestSFTPE2E -v .
