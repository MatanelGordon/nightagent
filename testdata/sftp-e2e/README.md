# End-to-end test of the SFTP source

`source_sftp_e2e_test.go` runs the SFTP source against a real OpenSSH server
in a container. The ordinary tests use a server inside the test process, which
cannot show how OpenSSH behaves: `posix-rename@openssh.com`, `fsync@openssh.com`,
`MaxSessions`, and what a cut connection leaves behind.

## What is here

| File | What it is |
| --- | --- |
| `Dockerfile` | Alpine with OpenSSH. The account `night` works through `internal-sftp`, in a chroot with the folders `/prompts` and `/answers`. |
| `sshd_config` | The shared settings of both servers. |
| `entrypoint.sh` | Puts the keys from `/seed` in place and starts port 2222 (`MaxSessions 1`) and port 2223 (`MaxSessions 0`). |
| `run.sh` | Runs the Go test in the repository root. |

## How to run it

The test is skipped unless `NIGHTAGENT_SFTP_E2E=host:port` is set. It needs a
folder in `NIGHTAGENT_SFTP_E2E_KEYS` with the client's private key
(`client_key`, mode 600) and the public host key line (`host_key.pub`).

The driver of the CI container for this lane makes throwaway keys, builds the
image, starts the server on an internal network (no published port), calls
`run.sh` in a CI container on that network, and removes server, network and
keys afterwards, also when the test fails.

To run it by hand, start the container with the files `/seed/ssh_host_ed25519_key`,
`/seed/ssh_host_ed25519_key.pub` and `/seed/authorized_keys` in place (copy them
with `docker cp` before the start) and keep the server on a network that is not
reachable from outside. The keys are for this test only.

## What it checks

- **Write and read back**, with `fsync@openssh.com` and `posix-rename@openssh.com` offered.
- **A claim race** between two sources with two instance names: one owner per prompt.
- **The full pool against `MaxSessions 1`**, and the session-limit error of port 2223.
- **A connection cut in the middle of a put**, by a small forwarder inside the test:
  the final name keeps its old content, and a retry works.
