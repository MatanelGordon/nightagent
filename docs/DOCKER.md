# Docker and SSH

NightAgent can run in a container that never runs a coding agent itself. `nightagent-ssh` sends each prompt over SSH to Claude Code or Codex on another machine, streams the session back as it happens, and copies the files the agent made into the share. The image holds NightAgent, that wrapper, the SSH client and GNU tar, and no harness or Node. It is about 25 MB.

The wrapper works without Docker too. See [Without Docker](#without-docker).

```text
NightAgent (container or VM)                         remote machine
share/inbox/1a-plan.md   ── prompt over SSH ──▶      ~/nightagent/<run>/1a-plan/
step log, answer, report ◀── live output ───         claude -p … runs here
share/results/<run>/1a-plan/ ◀── files (tar) ──      what the agent left there
```

## Prepare the remote machine

The remote machine runs the harness. It needs:

- Linux or macOS with an SSH server, and `sh`, `dd` and `tar`, which every such system has.
- An account for NightAgent. Use one of its own, without `sudo`: see [Security](#security).
- The harness installed and signed in for that account. Sign in once by hand, for example `claude` and then `/login`, or `codex login`. Its saved sign-in works for later sessions. Variables from a shell profile, such as `ANTHROPIC_API_KEY`, are usually missing: SSH runs commands without an interactive shell.
- The harness on the `PATH` of a command run over SSH. Check from the NightAgent machine:

  ```sh
  ssh -i ssh/id_ed25519 agent@build-box 'command -v claude'
  ```

  If it prints nothing, set `NIGHTAGENT_SSH_REMOTE_PATH` to the folder that holds it, such as `/home/agent/.local/bin`, or write the full path in the harness command. Codex also needs `node` on that `PATH`.

## Run it with Docker Compose

`docker-compose.yml` in the repository builds the image and starts it with the share and configuration in volumes, the SSH key and `known_hosts` mounted read-only, and the harness command going through the wrapper.

1. Make a key pair for NightAgent next to `docker-compose.yml`, and allow it on the remote machine:

   ```sh
   mkdir -p ssh
   ssh-keygen -t ed25519 -N '' -C nightagent -f ssh/id_ed25519
   ssh-copy-id -i ssh/id_ed25519.pub agent@build-box
   ```

2. Record the remote host key. Compare the fingerprint that `ssh-keygen -lf ssh/known_hosts` prints with the one the remote machine shows for `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`:

   ```sh
   ssh-keyscan -t ed25519 build-box > ssh/known_hosts
   ```

   With another port, use `ssh-keyscan -p PORT`. The line then starts with `[build-box]:PORT`.

3. On Linux, let the container's user, 10001, read the key: `sudo chown 10001:10001 ssh/id_ed25519`. Docker Desktop on macOS needs nothing: it shows the file to the container as the container user's.

4. Name the remote account in a `.env` file beside `docker-compose.yml`:

   ```sh
   NIGHTAGENT_SSH_TARGET=agent@build-box
   ```

5. Start it, then open `http://localhost:8080`. In Settings, **Test harness** sends a small prompt to the remote machine.

   ```sh
   docker compose up -d --build
   ```

Write prompts on the Prompts page, or copy one into the inbox as the container's user:

```sh
docker compose exec -T nightagent sh -c 'cat > /share/inbox/1a-plan.md' < 1a-plan.md
```

The volume `config` holds `nightagent.yaml`, with your sources and their keys. It survives a restart and a new image, but not `docker compose down -v` or a rebuilt Docker host. To keep it on other storage, see [Keep your sources when the VM is rebuilt](SOURCES.md#docker).

The share is a named volume, so it works without any permission setup. To drop prompts into a folder on the Docker host instead, see [Change where the files are](#change-where-the-files-are).

Without Compose, the same container is:

```sh
docker build -t nightagent .
docker run -d --name nightagent -p 127.0.0.1:8080:8080 \
  -v nightagent-share:/share -v nightagent-config:/config \
  -v "$PWD/ssh/id_ed25519:/ssh/id_ed25519:ro" -v "$PWD/ssh/known_hosts:/ssh/known_hosts:ro" \
  -e NIGHTAGENT_SSH_TARGET=agent@build-box \
  -e NIGHTAGENT_SSH_IDENTITY=/ssh/id_ed25519 -e NIGHTAGENT_SSH_KNOWN_HOSTS=/ssh/known_hosts \
  nightagent
```

The image's default configuration already runs every prompt through `nightagent-ssh`. An empty `/config` volume gets it as `nightagent.yaml`, and the Settings page edits it there. `NIGHTAGENT_*` variables override it, as on any install, and Settings shows them as read-only. Set the schedule's time zone, LLM models and Basic Auth there or in `docker-compose.yml`. The [themes](THEMES.md) of the image are copied to `/config/themes` at every start; a file that is already there stays as it is.

The [templates](CONFIG.md#template-files) stay in the image, in `/opt/nightagent/templates`, so a new image brings new ones. In a new `config` volume `/config/templates` is a link to that folder, so the storage of the volume must allow symbolic links. A volume from an earlier image has no link and needs none, because the same texts are built into NightAgent. To change a template, put your own file in the volume, such as `/config/my-assistant.txt`, and name it in Settings.

The note that names the output folder is the exception. `harness.output_note` is `/config/output-note.txt`, so you can change it there: an edit in `/config/templates` could not be saved, because that is a link into the image. Until the file exists, the built-in text is used. An older `/config/nightagent.yaml` does not have the line. Add `output_note: /config/output-note.txt` under `harness:` by hand if you want it.

With `nightagent-ssh`, `harness.output_dir` and the folder of each prompt in it are on the SSH machine. NightAgent does not count their files, passes nothing through `harness.dir_args` for them, and the line about new files names the machine. `NIGHTAGENT_OUTPUT_DIR` reaches the wrapper only: the remote agent learns the folder from the note or from `{output_dir}`.

`docker compose exec nightagent nightagent -config /config/nightagent.yaml doctor` checks the setup. It passes without Git: NightAgent runs no Git, and the prompts run on the remote machine.

## Change where the files are

**Settings › Folders & history** shows paths inside the container. The Data folder is the volume mounted at `/share`, so it is changed in `docker-compose.yml` and not on the page:

```yaml
    volumes:
      - ./share:/share
```

1. Stop NightAgent, so that no run or chain changes during the copy: `docker compose stop nightagent`.
2. Copy the files into a new, empty folder: `mkdir share && docker compose cp nightagent:/share/. ./share`.
3. Give the container's user write access: `sudo chown -R 10001:10001 share`.
4. Change the line and run `docker compose up -d`.

The folders inside `/share` can be renamed on the page. A folder outside the volumes is refused, because it is lost when the container is made again. To put one on other storage, such as history on a larger disk, mount that storage as one more volume. The page then offers it.

## Settings

`nightagent-ssh` reads these variables. Every word after `nightagent-ssh` in the harness command is the remote command.

| Variable | Default | What it does |
| --- | --- | --- |
| `NIGHTAGENT_SSH_TARGET` | required | `user@host` of the remote machine. |
| `NIGHTAGENT_SSH_PORT` | `22` | SSH port. |
| `NIGHTAGENT_SSH_IDENTITY` | what `ssh` picks | Private key file. When set, only this key is offered. |
| `NIGHTAGENT_SSH_KNOWN_HOSTS` | `~/.ssh/known_hosts` | File with the remote host key. |
| `NIGHTAGENT_SSH_HOST_KEY_CHECKING` | `yes` | `yes` connects only to a host whose key is in the known_hosts file. `accept-new` also trusts a host the first time it is seen and adds its key. Anything else is refused: checking cannot be turned off. |
| `NIGHTAGENT_SSH_REMOTE_DIR` | `nightagent` | Remote base folder, absolute or relative to the remote home. |
| `NIGHTAGENT_SSH_REMOTE_PATH` | empty | Folders put in front of `PATH` on the remote machine, separated by `:`. |
| `NIGHTAGENT_SSH_COPY_BACK` | `yes` | `no` leaves the files on the remote machine. |

The wrapper connects with `BatchMode=yes`, so it never waits for a password, never reuses a shared connection (`ControlPath=none`), and sends a keepalive every 30 seconds. A connection that does not answer for two minutes counts as lost.

### Codex

```yaml
harness:
  command: [nightagent-ssh, codex, exec, --json, --skip-git-repo-check, '{extra_args}', --, "{night_note}\n\n{prompt}"]
  resume_command: [nightagent-ssh, codex, exec, '{extra_args}', resume, --json, --skip-git-repo-check, --, '{session_id}', '{prompt}']
  resume_args: []
  extra_args: [--dangerously-bypass-approvals-and-sandbox]  # works without asking
```

In `docker-compose.yml`, put the same lists in `NIGHTAGENT_HARNESS_COMMAND`, `NIGHTAGENT_HARNESS_RESUME_COMMAND`, `NIGHTAGENT_HARNESS_RESUME_ARGS` and `NIGHTAGENT_HARNESS_EXTRA_ARGS`, or delete `NIGHTAGENT_HARNESS_COMMAND` there and pick the harness in Settings, then add `nightagent-ssh` in front of both commands. The [Configuration](CONFIG.md#choose-a-harness) recipes for Copilot and Pi work the same way.

NightAgent names a harness after its executable, which is now `nightagent-ssh` for all of them. If you switch from Claude Code to Codex while a step waits, the new harness is first asked for the old session and starts a new one when it has none.

## How files come back

Prompt files and `folders.context` stay on the NightAgent machine. Their `NIGHTAGENT_FILES_DIR` and `NIGHTAGENT_CONTEXT_DIR` values therefore name local paths that the remote harness cannot open, and `nightagent-ssh` does not copy those folders in this release. The Docker configuration intentionally sets no `harness.dir_args`. Put reference material on the remote machine and name its remote path in the prompt when the harness needs it.

NightAgent tells the harness which run and step it serves in `NIGHTAGENT_RUN_ID`, `NIGHTAGENT_STEP` and `NIGHTAGENT_RESULTS_DIR`. The wrapper uses them like this:

- Each step runs in its own remote folder, `<NIGHTAGENT_SSH_REMOTE_DIR>/<run>/<step>`, such as `~/nightagent/2026-12-22_1700/1a-plan/`. Retries and resumed sessions use the same folder, so the harness finds its session and its files again.
- When the harness ends, whether it succeeded or failed, the whole remote folder is copied to `share/results/<run>/<step>/`. That is beside the answer, `share/results/<run>/<step>.md`. The report is `share/responses/<run>/<step>.html`.
- Each copy replaces the step's results folder with the remote folder as it is then, so a file the agent deleted is gone from the share too. A copy that fails leaves the previous one in place. Symbolic links and special files are not copied.
- An attempt that NightAgent cancels or stops at `harness.timeout` is not copied. The next attempt or a rerun brings everything.
- Steps of a chain do not share a folder. If several steps should work on one repository, name its path on the remote machine in the prompts. Only the step folder comes back, so ask the agent to leave what you want to read there, or commit and push.
- Remote folders stay until you remove them, for example with `find ~/nightagent -mindepth 1 -maxdepth 1 -mtime +30 -exec rm -rf {} +` on the remote machine.
- **Test harness** and `claude-setup` run without a run or step. They use `<NIGHTAGENT_SSH_REMOTE_DIR>/manual/<time>-<process id>`, and nothing comes back.

The image's night note tells the agent that files in its folder are copied back. It is `/opt/nightagent/templates/night-note-ssh.txt`, and `harness.night_note` can point at your own.

Projects cannot be used by prompts in the Docker image yet, because its harness works on another machine: a step that names a project fails with `project.unavailable`. For the same reason NightAgent cannot make projects there: **A new empty folder** is not offered, and `POST /api/projects` with `from.kind` `empty` answers 422.

## Security

- **The key.** Make a key pair only for NightAgent and allow it only on the account it needs. In that account's `~/.ssh/authorized_keys`, `restrict` turns off forwarding and terminals, which the wrapper does not use, and `from=` limits where it may connect from:

  ```text
  restrict,from="10.0.0.5" ssh-ed25519 AAAA… nightagent
  ```

  The key is mounted read-only, but anyone who can read the Docker host's files, or start a container there, can read it.
- **Host keys.** The default checks the remote host key against your known_hosts file, so a machine that pretends to be the remote one is refused. `accept-new` is an opt-in: it trusts whatever answers the first time, and protects only later connections. It also needs a known_hosts file the container can write, such as `NIGHTAGENT_SSH_KNOWN_HOSTS=/config/known_hosts`, or it trusts the host again on every connection. There is no setting that turns checking off.
- **What the remote account can do.** The harness runs as that account and can do whatever it can. With `--dangerously-skip-permissions` or `--dangerously-bypass-approvals-and-sandbox` it runs any command without asking. So anyone who can write a prompt, in the share or in the browser, can run commands there. Use an account of its own without `sudo`, on a machine or VM where that is acceptable, and give it only the repositories and credentials it needs. The harness's own sign-in lives in that account.
- **What comes back.** Anything the agent leaves in its folder, including a copy of a file it could read, lands in the share. Treat the share as being as sensitive as the remote account. The copy never writes outside the step's results folder. It is unpacked into a new hidden folder beside it, where tar strips a leading `/` and skips names that contain `..`. Then its folders are made writable, links and special files are removed, and only then does it replace the old results folder.
- **The container.** It runs as user 10001, and `docker-compose.yml` drops every Linux capability and publishes the app on `127.0.0.1` only. Before you publish it to the network, set `NIGHTAGENT_SERVER_USERNAME` and `NIGHTAGENT_SERVER_PASSWORD`.
- **Stopping.** When NightAgent cancels a step or stops it at its timeout, the connection closes. The remote side sees its input end, asks the harness and everything it started to stop, and kills what still runs 10 seconds later. A program that leaves the session's process group with `setsid` is out of its reach. If the network fails instead, that happens once the remote SSH server notices; `ClientAliveInterval 60` in its `sshd_config` makes that take minutes, not hours.

## Without Docker

`remote/nightagent-ssh` is a POSIX shell script. It needs `ssh`, `mkfifo`, `mktemp`, and GNU tar or bsdtar to copy files back. Copy it next to NightAgent, for example on a VM installed from the zip:

```sh
sudo install -m 0755 remote/nightagent-ssh /opt/nightagent/bin/nightagent-ssh
```

Give the service account the key and the host key, and set the variables in `nightagent.env`. Point `harness.command` at the wrapper with its full path:

```sh
# /opt/nightagent/config/nightagent.env
NIGHTAGENT_SSH_TARGET=agent@build-box
NIGHTAGENT_SSH_IDENTITY=/var/lib/nightagent/.ssh/id_ed25519
NIGHTAGENT_SSH_KNOWN_HOSTS=/var/lib/nightagent/.ssh/known_hosts
```

```yaml
harness:
  command: [/opt/nightagent/bin/nightagent-ssh, claude, -p, --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
```

The key must belong to the service account and be readable only by it (`chmod 600`). To try the wrapper by hand, run it with the variables set: `nightagent-ssh claude -p -- 'Say hello'`.

## JavaScript timetables

Daily, weekly, cron and interval timetables work in the image. JavaScript timetables need Node, which it does not have, so the image's configuration keeps `recurring.scripts_enabled` off. To use them, build on the image and turn them on:

```dockerfile
FROM nightagent
USER root
RUN apk add --no-cache nodejs
USER 10001:10001
ENV NIGHTAGENT_RECURRING_SCRIPTS_ENABLED=true
```

## Test the setup

`sh remote/test-e2e.sh`, or `make docker-e2e`, builds the image, starts a throwaway SSH server with a fake Claude Code, and runs prompts through NightAgent's API. It checks that a prompt with quotes, `$HOME`, backticks and newlines arrives byte for byte, that the output reaches the step log while the step runs, that the agent's files come back without links, that a nonzero exit code fails the step, and that canceling a step stops the remote harness. It removes the containers, network, volumes and images it made. Set `NIGHTAGENT_E2E_KEEP_IMAGES=1` to keep the images for a faster second run.
