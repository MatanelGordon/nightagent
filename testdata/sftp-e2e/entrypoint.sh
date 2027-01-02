#!/bin/sh
# Puts the keys that the driver copied to /seed in place and starts two servers:
# port 2222 with MaxSessions 1 and port 2223 with MaxSessions 0.
set -eu
# The driver copies the files as root-owned ones with loose modes, and from
# Windows they may have CRLF line ends, which sshd would not accept in a key.
tr -d '\r' < /seed/ssh_host_ed25519_key > /etc/ssh/ssh_host_ed25519_key
tr -d '\r' < /seed/ssh_host_ed25519_key.pub > /etc/ssh/ssh_host_ed25519_key.pub
tr -d '\r' < /seed/authorized_keys > /home/night/.ssh/authorized_keys
chmod 600 /etc/ssh/ssh_host_ed25519_key /home/night/.ssh/authorized_keys
chmod 644 /etc/ssh/ssh_host_ed25519_key.pub
chown night:night /home/night/.ssh/authorized_keys
/usr/sbin/sshd -e -f /etc/ssh/sshd_e2e.conf -p 2222 -o MaxSessions=1 -o PidFile=/run/sshd-2222.pid
exec /usr/sbin/sshd -D -e -f /etc/ssh/sshd_e2e.conf -p 2223 -o MaxSessions=0 -o PidFile=/run/sshd-2223.pid
