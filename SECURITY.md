# Security policy

## Reporting a vulnerability

Please report it privately, so it can be fixed before it is public. Do not open a public issue.

1. Open the **Security** tab of this repository.
2. Choose **Report a vulnerability** (GitHub's private vulnerability reporting), or go to the [report form](https://github.com/MatanelGordon/nightagent/security/advisories/new).
3. Say what you found, the version, and the steps to reproduce it. Leave real tokens and passwords out.

You get an answer through the same advisory. A fix is released as soon as it is ready, and the advisory credits you if you wish.

## Supported versions

Only the latest release gets security fixes.

## What is checked here

Every pull request to `main` runs the **Lint (secrets)** job with gitleaks. GitHub's secret scanning and push protection are also enabled for this repository. Dependabot proposes updates to actions and dependencies every week.

## SFTP sources

An SFTP source lets a remote folder start work on this machine. Know these points before you add one:

- **The host key is pinned.** NightAgent connects only to a server that shows the saved `host_key`. A changed key stops the source until you check the new key with the server's owner and save it. There is no trust on first use.
- **The private key stays outside the configuration.** The configuration holds only the path of a key file or the name of an environment variable. The key is never written to the file, the API, the logs or the UI. Protect the key file with the file permissions of the service user.
- **Use a key that can do only SFTP in one folder.** On the server, limit the account with `ForceCommand internal-sftp` and `ChrootDirectory`, so a stolen key gives no shell and no other files.
- **Whoever can write to that folder can run prompts on this machine.** Give write access to the folder only to people you would let run commands here.
- **Nothing is written to the server.** The source is read only for now: it needs `read_only: true`, takes no claim, moves no prompt and copies no answers. A prompt stays in the folder until someone removes it there, and runs again at the next start.
- **The server is not trusted.** NightAgent opens only the SFTP subsystem, never a shell. It reads regular files directly in the folder, follows no symbolic link, and ends a connection that sends more than it accepts or does not answer within the `timeout` of the source. It keeps at most 300 bytes of an error text that the server sends.

## If you find a secret in the repository

Treat it as leaked. Revoke it with its provider first, then report it as above.
