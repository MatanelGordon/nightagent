# Operations on an offline RHEL VM

## Install, listen, and upgrade

The installer uses standard Linux tools and systemd. Use `./install.sh --no-systemd --prefix /absolute/path` to install under your account without root. Start the standalone copy with `PREFIX/bin/nightagent -config PREFIX/config/nightagent.yaml serve`. The release includes executable AMD64 and ARM64 variants. Verify the host with `cat /etc/redhat-release` and `uname -rm`.

The default listener is `0.0.0.0:8080`. Set `server.port`, change `NIGHTAGENT_SERVER_PORT` in the systemd environment file, or edit the field in Settings and restart NightAgent. Open the chosen port for the Windows client according to your VM's internal firewall policy. Use Basic Auth or an authenticated reverse proxy when a subnet includes people who should not control prompt execution. Put TLS at the proxy if credentials cross the network. Forward SSE without buffering.

Configure the harness for the service account, whose home is `/var/lib/nightagent`. Point `harness.command`, and `harness.resume_command` if you use one, at the installed launcher or wrapper with an absolute path, and sign in or set its provider variables for that account. [Configuration](CONFIG.md#choose-a-harness) has the commands for Claude Code, Codex, Copilot and Pi. For Claude Code, copy `/opt/nightagent/config/CLAUDE.md.template` to the service user's `~/.claude/CLAUDE.md` after adapting it. Clone or provision a repository ahead of time and grant the service account access. Managed worktrees need a Git 2.31 or later for `git worktree` and the environment-based configuration used by the push hook. Run `git --version`; the system Git on an early RHEL 7 installation can be too old. Configure the already-provisioned newer Git path if available. Steps without a repository can use `harness.workdir`. If you run Claude Code, add NightAgent's settings with `claude-setup`, described below.

To move an installed 0.1.1 to this release, follow [Migration](MIGRATION.md), or give it to an AI model on the VM. It has every command, the checks and the way back. In short: upgrade by extracting the new zip into another directory, running its installer, and restarting the service. The installer preserves existing YAML, environment, templates, and share contents. Back up both config files, edited templates, share folders, and the folder where the harness keeps its sessions (`~/.claude`, `~/.codex`, `~/.copilot` or `~/.pi` of the service user) before upgrading. Release 0.1.1 cannot read a YAML file that has a `harness` section, which saving from Settings writes, so going back needs the backup. The zip checksum manifest is checked automatically. The uninstall script retains configuration and data. The installer keeps your templates, so the new Harness row reaches reports only after you merge the new `report.html` into the configured template directory. Coming from 0.1.0, merge `map.txt`, `reduce.txt` and `final.txt` too. Use Regenerate report to update an existing report.

## Merge NightAgent's Claude settings

NightAgent never overwrites Claude's `settings.json`. `nightagent claude-setup` starts a short session in the configured harness that merges the settings NightAgent wants (`claude.settings_wanted`, by default `templates/claude-settings.json`) into the settings already in place. Claude proposes the merged file and NightAgent checks it before writing:

- Every key and value you already had must still be there. Arrays may gain entries but must keep yours. If anything is removed or changed, NightAgent refuses the merge and leaves the file untouched.
- Every wanted value must be added unless you already have a different value, which is kept, or Claude names a reason to skip it, such as a broader permission rule you already have.
- Values under keys that look secret (token, key, secret, password, auth, credential, cookie) are replaced with placeholders before Claude sees them and are restored afterwards.
- The previous file is saved beside the real file as `settings.json.nightagent-backup-<time>`. A symlinked `settings.json` stays a symlink. If the file changes while Claude is working, NightAgent writes nothing.
- If the settings already hold every wanted value, no Claude session starts.

Preview first with `-dry-run`, then apply. For the systemd service account, load the same environment the service uses so Claude reaches your provider:

```sh
sudo -u nightagent -H sh -c 'set -a; . /opt/nightagent/config/nightagent.env; exec /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml claude-setup -dry-run'
sudo -u nightagent -H sh -c 'set -a; . /opt/nightagent/config/nightagent.env; exec /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml claude-setup'
```

Sourcing `nightagent.env` with `sh` needs values without unquoted spaces. For a standalone installation under your own account, run `PREFIX/bin/nightagent -config PREFIX/config/nightagent.yaml claude-setup`. The target is `$CLAUDE_CONFIG_DIR/settings.json` when that variable is set, otherwise `~/.claude/settings.json`; `-settings PATH` picks another file. To undo a merge, copy the backup back over `settings.json`. Edit `templates/claude-settings.json` to change what NightAgent asks for, and `templates/claude-settings-merge.txt` to change the instructions Claude receives.

## Inspect problems from inside the VM

```sh
sudo systemctl status nightagent
sudo journalctl -u nightagent -n 150 --no-pager
sudo -u nightagent /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml diagnostics
sudo -u nightagent /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml validate
```

Run `doctor` as the same user and with the same environment as the service to test executables, folder writes, templates, timezone, and the configured model. The Settings buttons run connection tests with the actual service environment. The `diagnostics` command prints JSON with effective listener addresses, override names, executable paths, folder accessibility, available disk space, and run state counts. It omits token values, passwords, and prompt or output text. Review local paths and hostnames before copying the output outside the VM. `doctor` prints the whole harness command, so keep keys in `nightagent.env` and not in `harness` settings.

| Symptom | Where to look |
| --- | --- |
| Browser cannot connect | Check the service status, effective bind address and port, VM firewall, and reverse proxy path. `/healthz` works at the root. |
| Inbox prompt did not run | Check Prompts or `validate` for the file naming pattern, front matter problems, and duplicates. Check schedule timezone and cutoff. |
| A step waits for budget | Read `share/results/<run-id>/.state/<prompt>.log` for the exact provider message. Compare it with `budget.patterns` and check the next attempt and session ID in `run.json`. |
| The harness fails at once | Run `doctor` to see the exact commands, then run one by hand as the service account. Check that flags in `harness.extra_args` belong to this harness. |
| Session resume fails | Inspect the captured session ID, the harness's data directory, provider environment, and Git worktree. Restore the same service home when moving a run. |
| NightAgent restarted | Use the journal and `run.json` together. The scheduler recovers previously running steps and resumes the saved session if possible. |
| Report stays queued | Review the step timeline for `report_error` events and test the vLLM connection from Settings. The run continues independently. |
| Git blocks a chain | Read the step log for the Git error. Check repo permissions, base ref, worktree path, and whether the generated branch already exists. |

## Run artifacts and offline smoke test

- `archive/<run-id>/` contains the exact prompts executed.
- `results/<run-id>/.state/run.json` contains the timestamps, attempts, waits, status changes, sessions, and report queue state.
- `results/<run-id>/.state/<prompt>.log` contains the stream and diagnostics.
- `results/<run-id>/<step>.md` contains the emitted final result when available.
- `responses/<run-id>/index.html` links to the self-contained reports.

On the VM, run `sh testdata/offline-check.sh` from the extracted release. It installs a temporary standalone copy, runs fake Claude and a loopback fake model, and checks report generation and the HTTP endpoint. To test with only loopback available, run the script in a network namespace that has loopback enabled, or use the already-isolated VM. It never changes the system service or production share.
