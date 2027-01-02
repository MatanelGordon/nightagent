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

- **The host key is pinned.** NightAgent connects only to a server that shows the saved `host_key`. A changed key stops the source until you check the new key with the server's owner and save it. There is no trust on first use: **Fetch host key** in Settings only shows the key and its SHA256 fingerprint, signs in nowhere and saves nothing, and the key is used only after you press **Use this host key**. Compare the fingerprint first with the one the server's administrator gives you by another way; the fetch alone proves nothing about who answered. The key is checked on every connect and every reconnect.
- **The private key stays outside the configuration.** The configuration holds only the path of a key file or the name of an environment variable. The key is never written to the file, the API, the logs or the UI. Protect the key file with the file permissions of the service user.
- **A password is a secret of the settings.** Sign-in with a password is allowed beside the key. A password typed in Settings is stored in the settings file, as the secret key of an S3 source is: protect that file, or set `NIGHTAGENT_SOURCE_<ID>_PASSWORD` in the service environment to keep it out of the file. The API and Settings show a saved password only as a mask, and it is removed from logs, events, reports and the archive. A saved password is never sent to another host, port or host key: the change answers 409 `credentials_required` until you type it again. NightAgent offers it once per connection, and after a refused sign-in waits 30 seconds, then longer, up to 10 minutes. A wrong password still gives up to 12 sign-ins in the first hour (17 with 8 read connections, more while older connections are open), see [the connections of an SFTP source](docs/SOURCES.md#the-connections-of-an-sftp-source).
- **Use a key that can do only SFTP in one folder.** On the server, limit the account with `ForceCommand internal-sftp` and `ChrootDirectory`, so a stolen key gives no shell and no other files.
- **Whoever can write to that folder can run prompts on this machine.** Give write access to the folder only to people you would let run commands here.
- **Nothing is written to the server.** The source is read only for now: it needs `read_only: true`, takes no claim, moves no prompt and copies no answers. A prompt stays in the folder until someone removes it there, and runs again at the next start.
- **The server is not trusted.** NightAgent opens only the SFTP subsystem, never a shell. It reads regular files directly in the folder, follows no symbolic link, and ends a connection that sends more than it accepts or does not answer within the `timeout` of the source. It keeps at most 300 bytes of an error text that the server sends, on one line without control characters. When such a text holds the password of the source, also in other letter case or in a usual encoding (quoted, percent, hex or base64), the whole text is left out; a hostile server can still hide the password in a form that nobody recognises, so use a password that opens nothing else. The names of the files in the folder are shown as the server sends them and are not searched. A hostile server can make the source slow or down, and can serve wrong prompts, which is why the folder's writers must be trusted. It cannot hold a call longer than the `timeout` of the source, make NightAgent read a prompt of more than 8 MiB or a listing of more than 10000 entries or 4 MiB, make it leave the folder with a name such as `../x.md`, or make it open more than the connections of the source (8 read, 4 write, 1 health at most).
- **The check for symbolic links has a limit.** The source leaves links out of the listing and refuses to read one: it looks at the name before and after the read, and the opened file must have the size and time it saw before. SFTP (protocol version 3) has no way to open a file without following a link, so someone who can write in the remote folder at the same moment can swap a file for a link between the checks and make NightAgent read another file that the SFTP account may read. Give the source an account that can read only its folder (`ChrootDirectory` with `ForceCommand internal-sftp` on OpenSSH), and let no untrusted writer into that folder.
- **Dependencies.** SFTP uses `golang.org/x/crypto` v0.62.0, `golang.org/x/sys` v0.51.0, `github.com/pkg/sftp` v1.13.13 and `github.com/kr/fs` v0.1.0, all vendored. Building needs Go 1.26.0 or newer. Older versions of `golang.org/x/crypto` that build with Go 1.25 have two advisories, GO-2026-6354 and GO-2026-6355, that let a server keep an SSH connection open past every time limit; v0.62.0 has both fixes.

## If you find a secret in the repository

Treat it as leaked. Revoke it with its provider first, then report it as above.
