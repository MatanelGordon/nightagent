# Operations on an offline RHEL VM

## Install, listen, and upgrade

The installer uses standard Linux tools and systemd. Use `./install.sh --no-systemd --prefix /absolute/path` to install under your account without root. Start the standalone copy with `PREFIX/bin/nightagent -config PREFIX/config/nightagent.yaml serve`. The release includes executable AMD64 and ARM64 variants. Verify the host with `cat /etc/redhat-release` and `uname -rm`.

The default listener is `0.0.0.0:8080`. Set `server.port`, change `NIGHTAGENT_SERVER_PORT` in the systemd environment file, or edit the field in Settings and restart NightAgent. Open the chosen port for the Windows client according to your VM's internal firewall policy. Use Basic Auth or an authenticated reverse proxy when a subnet includes people who should not control prompt execution. Put TLS at the proxy if credentials cross the network. Forward SSE without buffering.

Configure the harness for the service account, whose home is `/var/lib/nightagent`. Point `harness.command`, and `harness.resume_command` if you use one, at the installed launcher or wrapper with an absolute path, and sign in or set its provider variables for that account. [Configuration](CONFIG.md#choose-a-harness) has the commands for Claude Code, Codex, Copilot and Pi. For Claude Code, copy `/opt/nightagent/config/CLAUDE.md.template` to the service user's `~/.claude/CLAUDE.md` after adapting it. Clone or provision a repository ahead of time and grant the service account access. Managed worktrees need a Git 2.31 or later for `git worktree` and the environment-based configuration used by the push hook. Run `git --version`; the system Git on an early RHEL 7 installation can be too old. Configure the already-provisioned newer Git path if available. Steps without a repository can use `harness.workdir`. If you run Claude Code, add NightAgent's settings with `claude-setup`, described below.

Upgrade by extracting the new zip into another directory, running its installer, and restarting the service. The installer preserves existing YAML, environment, templates, and share contents. Back up both config files, edited templates, share folders, and the folder where the harness keeps its sessions (`~/.claude`, `~/.codex`, `~/.copilot` or `~/.pi` of the service user) before upgrading. Release 0.1.1 cannot read a YAML file that has a `harness` section, which saving from Settings writes, so going back needs the backup. The zip checksum manifest is checked automatically. The uninstall script retains configuration and data. To adopt the revised morning report on a previous installation, back up the installed templates and merge the new `report.html`, `map.txt`, `reduce.txt`, and `final.txt` from the release into the configured template directory. Use Regenerate report to update an existing report.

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

## Turn on recurring prompts

1. Copy a sample from `examples/scheduled/` to `share/scheduled/`, or create a schedule on the Schedules page or with [`nightagent schedule add`](CONFIG.md#the-schedule-command). Leave it disabled.
2. Check its next five dates on the Schedules page, then run `validate`.
3. Set `recurring.enabled: true` in Settings or the YAML file. Run `doctor` to test the folder lock, and the script limits if you allow scripts.
4. Enable the schedule and watch its first run.

`scheduled/` must be apart from the inbox, results, responses, archive and worktree folders, and only one NightAgent service may use it. Other people can edit it over the share. To change several files at once, disable the schedule, copy the files, then enable it. Keep unrelated files and folders out of the schedule folders, because they block saves from the browser. A schedule folder that disappears or cannot be read counts as removed, also when its drive is unmounted. A date that was waiting is then dropped.

A one-minute schedule creates 1,440 runs a day, and NightAgent never deletes archives, results or reports. Watch the disk space in `diagnostics`.

Back up `scheduled/`, `results/` and `archive/` together while the service is stopped. `results/.schedules/` holds the next dates and what has already run. Before you return to a version without recurring prompts, set `recurring.enabled: false`, let the active run finish, then remove the `recurring` section and `folders.scheduled` from the YAML file, because older versions reject unknown keys. Release 0.1.1 also rejects the `harness` section, as described under upgrades.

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
| Recurring prompt did not run | Open it on the Schedules page. The state says why: disabled, suspended, blocked or waiting for another run. A date is skipped if the previous run of the same prompt was still unfinished. Run `validate` for file problems, and search the journal for `recurring` and the schedule ID. |
| Saved state of a schedule is damaged | NightAgent stops that schedule instead of guessing, so nothing runs twice. Restore `results/.schedules/<id>.json` from a backup, or remove it to start from the next future date. Then restart. |
| Schedules stay silent after the clock was wrong | NightAgent never runs a date before the last recorded start. If the clock was far ahead at that start, copy the schedule to a new folder name. |
| A save says an earlier one is unfinished | Someone else wrote the folder again while a save was replacing it, or after the service stopped during one. The versions from that save are in `scheduled/.transactions`. Copy what you need into the schedule folder, then remove `<id>.old` and `<id>.new`. Do this before you remove the schedule itself, or the older version comes back. |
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
