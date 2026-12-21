# The remote machine of remote/test-e2e.sh: an SSH server on port 2222 with an
# account named agent and a fake Claude Code on its PATH. Never use it for real.
FROM alpine:3.24
RUN apk add --no-cache openssh-server \
 && ssh-keygen -A \
 && adduser -D -s /bin/sh agent \
 && echo 'agent:*' | chpasswd -e \
 && install -d -m 700 -o agent -g agent /home/agent/.ssh \
 && printf '%s\n' 'Port 2222' 'PasswordAuthentication no' 'KbdInteractiveAuthentication no' \
      'PermitRootLogin no' 'AllowUsers agent' 'SetEnv CDPATH=/home/agent' >> /etc/ssh/sshd_config
# CDPATH makes cd print the folder it found, which must not reach the output.
COPY fake-claude /usr/local/bin/claude
RUN chmod 755 /usr/local/bin/claude
EXPOSE 2222
CMD ["/usr/sbin/sshd", "-D", "-e"]
