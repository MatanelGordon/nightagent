# The SFTP server of the end-to-end test of the SFTP source (see README.md):
# OpenSSH with internal-sftp, the account night and two ports. Never use it for real.
FROM alpine:3.24
# The next RUN has a pipe: with pipefail a failing chpasswd fails the build.
SHELL ["/bin/ash", "-o", "pipefail", "-c"]
# The version of the package is whatever the base image offers: this image is built again for each run.
# hadolint ignore=DL3018
RUN apk add --no-cache openssh-server \
 && adduser -D -s /bin/sh night \
 && echo 'night:*' | chpasswd -e \
 && install -d -m 755 /seed /srv/sftp \
 && install -d -m 755 -o night -g night /srv/sftp/prompts /srv/sftp/answers \
 && install -d -m 700 -o night -g night /home/night/.ssh
COPY sshd_config /etc/ssh/sshd_e2e.conf
COPY --chmod=755 entrypoint.sh /usr/local/bin/entrypoint.sh
# 2222 allows one session per connection, 2223 allows none.
EXPOSE 2222 2223
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
