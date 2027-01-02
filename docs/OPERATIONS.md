# Operations on an offline RHEL VM

## Install, listen, and upgrade

The installer uses standard Linux tools and systemd. Use `./install.sh --no-systemd --prefix /absolute/path` to install under your account without root. Start the standalone copy with `PREFIX/bin/nightagent -config PREFIX/config/nightagent.yaml serve`. The release includes executable AMD64 and ARM64 variants. Verify the host with `cat /etc/redhat-release` and `uname -rm`.

The default listener is `0.0.0.0:8080`. Set `server.port`, change `NIGHTAGENT_SERVER_PORT` in the systemd environment file, or edit the field in Settings and restart NightAgent. Open the chosen port for the Windows client according to your VM's internal firewall policy. Use Basic Auth or an authenticated reverse proxy when a subnet includes people who should not control prompt execution. Put TLS at the proxy if credentials cross the network. Forward SSE without buffering.

Configure the harness for the service account, whose home is `/var/lib/nightagent`. Point `harness.command`, and `harness.resume_command` if you use one, at the installed launcher or wrapper with an absolute path, and sign in or set its provider variables for that account. For Claude Code the installer does this, see [Keep Claude working in a closed network](#keep-claude-working-in-a-closed-network). [Configuration](CONFIG.md#choose-a-harness) has the commands for Claude Code, Codex, Copilot and Pi. For Claude Code, adapt `/opt/nightagent/config/CLAUDE.md.template` and add it to the service user's `~/.claude/CLAUDE.md`. If that file exists, append to it. NightAgent runs no Git and needs no repository. Steps run in `harness.workdir`, or in the `workdir` of a prompt; give the service account access to what they work on. If you run Claude Code, add NightAgent's settings with `claude-setup`, described below.

To move an installed 0.1.1 to this release, follow [Migration](MIGRATION.md), or give it to an AI model on the VM. It has every command, the checks and the way back. In short: upgrade by extracting the new zip into another directory, running its installer, and restarting the service. The installer preserves existing YAML, environment, templates, share contents, and the account the service runs as. If you edited `nightagent.service`, it keeps your version and writes the new one to `/opt/nightagent/nightagent.service.new`. Back up both config files, edited templates, share folders, and the folder where the harness keeps its sessions (`~/.claude`, `~/.codex`, `~/.copilot` or `~/.pi` of the service user) before upgrading. No 0.1.1 can read a YAML file that has a `logs` or `recurring` section, `folders.logs` or `folders.scheduled`, which saving from Settings writes, and the first 0.1.1 cannot read a `harness` section either, so going back needs the backup. The first start of this release removes the output of steps whose run ended more than 7 days ago, see [Logs](LOGS.md#rotation-and-removal); to keep it, add `NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0` to `nightagent.env` before the upgrade. The copies of the prompts that runs took go `history.keep_days` after their run ended, 7 days by default, counted for older runs from the first start of this release, see [History](CONFIG.md#history); to keep them, add `NIGHTAGENT_HISTORY_KEEP_DAYS=0`. The zip checksum manifest is checked automatically. The uninstall script retains configuration and data, and saves a unit you edited as `/opt/nightagent/nightagent.service.old`. The installer keeps existing templates. Replace unchanged templates with the release files, but merge each edited template with its `.new` release copy. Use **Regenerate report** on a step to update an existing report.

### Update to working hours and the chain

Earlier releases started one nightly run in the minute of `schedule.start`, and it took the whole queue. From this release the time from `schedule.start` until the next `schedule.stop_after` are the working hours, and a prompt of the chain starts by itself whenever they are open and no other run is at work. The settings file needs no change. Before you update, look at three things:

- **Prompts that wait may start at once.** If the new version starts inside the working hours, every prompt that waits in the chain starts at its first tick, not at the next `schedule.start`. Update outside the working hours, or move the prompts to drafts first (**Prompts › Move to drafts**, or `POST /api/queue/drafts`), if they must not run yet.
- **An empty `schedule.stop_after` now means 24 hours.** With every weekday chosen the working hours are then always open, and each added prompt starts right away. Set a stop time to get a night again.
- **History and Reports are part of Runs.** **Runs › By run** lists the runs by the names of their prompts, and **Runs › By prompt** lists every prompt that ran, with the search, the selection, **Run again** and **Put back as a draft** that History had. The answer and the report of a prompt open from its step, the run summary from its run. Old addresses still work: `#prompts/history` opens By prompt, and `#responses` and `/responses` open Runs. The folder `responses/` and the API paths keep their names.
- **Tonight is gone.** `#tonight` and the bare address open **Prompts**, which shows the chain: the run at work with Pause, Resume and Stop, what needs attention, and what is ahead. Scripts that read `GET /api/status` keep working: `next` and `nightly` are still there, `hours` is new, and `nightly.missed.code` is now always `not_running`.

Steps of a run that made no attempt before the hours closed no longer end as **Not started**: they go back to the front of the chain and start by themselves in the next working hours, see [When a prompt runs](CONFIG.md#when-a-prompt-runs). Only a recurring run still ends them as **Not started**.

Going back to the release before this one: it reads the same `results/.queue` and `results/.last-schedule`, and runs what waits at its next nightly start. It refuses a `queue.json` in which a prompt waits for a step of a run, carries on a line of one or went on from one (`after_steps`, `number`, `line`, `went_on`). Before you go back, let those prompts run, or move the chain to drafts (**Prompts › Move to drafts**).

The same holds for a chain in which several prompts wait for the same prompt of the chain. (Several that wait for the same step of a run are no such split: a release that can wait for steps of runs reads the file and runs them correctly.) A release that allows one next step per step refuses the whole `queue.json`: it writes `queue.state_failed` with an error such as `entries X and Y both follow Z`, the chain is unavailable, and nothing starts. It leaves the file and the prompts as they are, so the newer release reads them again. Before you go back, let the prompts that share a step run, remove all but one of them, or move the chain to drafts, and let a run with such steps finish. A chain without them needs nothing.

### Rebuild the VM

Settings, sources and keys are in `/opt/nightagent/config` and nowhere else. They survive a restart and a new installation, but not a new disk, unless that folder is on private storage that survives. [Keep your sources when the VM is rebuilt](SOURCES.md#keep-your-sources-when-the-vm-is-rebuilt) has the steps, including the one that stops the service from starting on an empty folder. The installer keeps the settings of such a folder. If they belong to a number that has no account on the new VM, it gives that number's files to the service account and says so.

### Build the embedded UI

Use the production `nightagent-<version>.zip` to install or upgrade. The `nightagent-<version>-dev.zip` is for offline development: it adds source, Go and Node 24 toolchains, and an npm cache for both supported Linux architectures. Its `test.sh` and `rebuild.sh` run `npm ci --offline` from that cache before checking or building the UI.

In a source checkout with Node 24, install the locked dependencies and run the UI targets with:

```sh
npm --prefix web ci
make ui
make ui-test
make ui-check
make build
```

`make ui` uses Vite to write the Svelte 5 and Tailwind CSS v4 app to `web/dist`; `make build` rebuilds it and embeds those files in the Go program. Copying or editing `web/src` beside an already-built program cannot change the served UI.

### Go back to an earlier release

Releases before sources refuse a settings file with `sources`. [Migration](MIGRATION.md#go-back-to-a-release-without-sources) says what to do with it, and with queued prompts and waiting copies, before you go back.

Releases before different hours on different days refuse a settings file with `schedule.windows`: they do not start and say `unknown setting schedule.windows`. They do not run the hours of the three older settings quietly, because those may be very different hours. Before you go back, bring several lines under Settings › Working hours down to one and save, or remove the key from the YAML file, and remove `NIGHTAGENT_SCHEDULE_WINDOWS` from `nightagent.env`. Such a release ignores that variable and runs the hours of `schedule.days`, `schedule.start` and `schedule.stop_after`. A file that never had rows needs nothing: Settings writes no `windows` key while there are none. See [Different hours on different days](CONFIG.md#different-hours-on-different-days).

Releases before LLM models refuse a settings file with the top-level `models` list. Before going back, remove `models` and every `NIGHTAGENT_MODEL_*` variable. Releases before the Settings assistant also refuse the section `assistant`, which saving from Settings writes, so remove that too. If the older release must keep generating reports, first copy the chosen Report generation model into the compatible `report.*` settings; it cannot select a separate Activity inquiry model.

Releases before history, such as 0.2.0, refuse a settings file with the section `history`, and saving from Settings writes it. Before you go back, remove that section from the YAML file and `NIGHTAGENT_HISTORY_KEEP_DAYS` from `nightagent.env`. Those releases read the new `run.json` files and ignore `trigger`, `archive`, `source`, `file` and `rerun_of`. They do not know that the copies of a run were removed: **Retry** and **Rerun** of such a run first delete the answers and reports of the steps they queue again, and only then fail, because the copy is gone. Do not use them on a run whose `run.json` has `archive`, unless you have put its `archive/<run>/` back from a backup first. `results/.history-since` can stay: when you update again, older runs keep their copies from the first time, not from the new start.

Releases before the output folder refuse `harness.output_dir`, `harness.output_per_step` and `harness.output_note` in the settings file, and saving from Settings writes all three. They also refuse a prompt with `output_dir:` or `project:` in its front matter, and one such file in the inbox stops the whole start by name. Before you go back:

1. Let every run with such a prompt end, or cancel it. An older release cannot read the front matter of the archived prompt and would send the harness an empty prompt. For a prompt with `project:` it would also work in the wrong folder: in `harness.workdir` and not in the project.
2. Remove the three settings and their overrides `NIGHTAGENT_HARNESS_OUTPUT_DIR`, `NIGHTAGENT_HARNESS_OUTPUT_PER_STEP` and `NIGHTAGENT_HARNESS_OUTPUT_NOTE`. In Docker they are in `/config/nightagent.yaml`.
3. Take the line with `{project_context}` out of `templates/files.txt`, or of your own files note. An older release does not know the placeholder and would put the line, unfilled, before prompts that have files or shared context.
4. Take `output_dir:` and `project:` out of the front matter of every prompt that waits in the inbox or another source, in the Queue, and in `prompt.md` of a schedule. Change the Queue in the app, because `queue.json` has a digest of each copy.

Releases before the record of a project in a step ignore `project` in `run.json`. Before you go back, in this order:

1. Wait until no run whose step records its project (`project` in `run.json`) is unfinished, or cancel it. The older release would go on in the wrong folder, `harness.workdir`, and with the saved session of the project.
2. Then do what this section says for the front matter (above) and for the projects folder (below).

Finished runs can stay: the older release ignores the field. Do not use **Retry** or **Rerun** there in a run that has a step with `project` in its `run.json`: both also queue steps behind the one you choose. They first remove the answers and reports of those steps, and would then start the harness with an empty prompt in `harness.workdir`. `results/.projects` can stay too: a release does not look at it. Only a build from between two releases that already had projects reads `projects.json`, and it refuses the file once a step ran in a project. Stop NightAgent and take each line with `last_run_at` out of the file first, or its projects stay unavailable. The same holds for `clock`, which a temporary project has once the service looked at it: take out everything from `"clock": {` to the `},` that ends it. NightAgent makes it again after an update, and a warning then begins again.

Releases before the choice of a project for a queued prompt refuse a `queue.json` that has `project` on an entry: the chain is unavailable then and starts nothing. They ignore `project_choice` in `run.json` and read only the front matter, so such a step would work in another folder. Before you go back, in this order:

1. Let every run that has a step with `project_choice` in its `run.json` end, or cancel it. This comes first, because a step that made no attempt goes back to the chain with its choice when the working hours close.
2. Let each prompt of the chain that has `project` in `GET /api/queue` run, or remove it. `{"use":"prompt"}` with `PUT /api/queue/{id}` takes the choice away too, but then the front matter decides where the prompt works. Use it only when the front matter names the right place, or send the corrected `content` in the same request. Moving the chain to the drafts takes the choice away as well.
3. Wait until the runs that took these prompts have ended too, and look again. Stop NightAgent only when no unfinished run has `project_choice` and no entry has `project`, and the reports and the copies of answers of the runs with `project_choice` are finished too: the older release would go on with them and save the run without the field.

In the older release, do not use **Retry** or **Rerun** in a run that has a step with `project_choice`: both also queue steps behind the one you choose. Do not use **Run again** on such a step. A run that the older release saves loses `project_choice` for good. After you update again, such a step follows its front matter: send `project` in the request (`POST /api/queue`) when you run it again, and do not use **Retry** or **Rerun** on it if the front matter names another place.

Releases before the projects folder refuse the section `projects` and the key `folders.projects`, and saving from Settings writes both. Before you go back, remove the section `projects` and `folders.projects` from the settings file (in Docker, `/config/nightagent.yaml`), and the variables `NIGHTAGENT_FOLDERS_PROJECTS` and `NIGHTAGENT_PROJECTS_*` from `nightagent.env`. The folder itself and its hidden file `.nightagent-projects` can stay. See [The projects folder](CONFIG.md#the-projects-folder).

A release that cannot make projects refuses a `projects.json` with a project that NightAgent made (it has a `box`), and then no project can be used. Before you go back, stop NightAgent, keep a copy of `results/.projects/projects.json`, and take the `box` of each such entry out of the file. Without its `box` a project can never be used again, so put the boxes back from the copy when you return to this release. The folders stay as they are, in the projects folder: nothing in them needs to be cleared.

A release that does not know the trash refuses a `projects.json` in which an entry has the key `trash`, and then no project can be used. Before you go back, restore every project that you want to keep from the trash (`POST /api/projects/{id}/restore`, see [The trash](PROJECTS.md#the-trash)). Then stop NightAgent, keep a copy of the file, and take `trash` out of each entry that still has it: one that is in the trash, or that was removed while it was there. No release touches a folder that stays in `.trash`. This release also writes the key `deleted` in an entry of a project whose files it deleted, and the keys `due`, `seen_at`, `days`, `held` and `deleting_at` in `trash`; take them out too, and a project in the state `deleting` must end first (wait until it is `removed`), because a folder that is half deleted cannot come back.

Releases before prompt files refuse the `files` section and the settings `folders.context`, `harness.dir_args` and `harness.files_note`; remove them and their `NIGHTAGENT_*` overrides before going back. Earlier releases ignore `files` in `run.json` and the archived `.files/` folders. A version with the queue but without prompt files rejects unknown fields in `queue.json`. Finish queued runs with files before downgrading to it. Keep the archived folders in place for a later upgrade. An older release does not carry `<stem>.files` with an inbox prompt and may remove the prompt alone in `snapshot: move`, so move prompts with files out of the inbox before starting the older release.

Releases before the scheduling queue ignore `results/.queue` and the `after` and `entry` fields of a run. Queued entries therefore do not run while the older release is installed, but their copied bytes stay in `.queue`. An older release also runs every inbox file whose name fits `chains.pattern`, whatever `folders.schedule_by_name` was. So before the downgrade, while this release still runs:

1. Let every run that this release started end. An older release waits only for the earlier steps of a step's own chain. A join that has not started yet, a step with two or more names in `after`, would start there as soon as its chain is free, while its other parents still run, and without their answers. If a run cannot wait, cancel each such join (`POST /api/runs/{run}/{prompt}/cancel`); the older release then skips the steps after it.
2. Leave no prompt both in the queue and in the inbox. `GET /api/queue/waiting` marks such a file `queued`: an entry holds its bytes, because it was scheduled from the file or imported from it at the first start of this release. The older release would run the file, and after you update again the queue would run its copy a second time, because a run of the older release does not record the entry it came from. For each such file, either remove its entry (`DELETE /api/queue/{id}` with `{}`), so that the older release runs the file, or move the file out of the inbox, so that only the queued copy runs, after you update again.
3. If `folders.schedule_by_name` is off, the inbox also holds files that wait to be scheduled. Move out of it every file that the older release should not run.
4. Remove `folders.schedule_by_name` and `harness.join_note` from YAML and their `NIGHTAGENT_*` overrides, because an older release refuses unknown settings.

After you update forward again, NightAgent reads the preserved chain, drops each entry that a run of this release took, and runs the others as soon as the working hours are open.

## Keep Claude working in a closed network

systemd starts Claude as the service account, with that account's home and only the variables in the unit and in `nightagent.env`. It does not read your `~/.claude/settings.json` or your shell profile. A gateway URL, token, proxy or certificate that you set there is missing, and Claude tries the public API.

The installer closes that gap when the harness is Claude Code. When the service has no gateway, token or key helper, it takes the account that ran `sudo` and copies:

- from its `settings.json`, what Claude needs to connect: `env`, `model`, `apiKeyHelper` and the like. Settings that change what Claude does, such as `hooks` and `permissions`, are left out and named;
- from its shell profile and `/etc/environment`, these variables when the service does not set them: `ANTHROPIC_*`, `CLAUDE_CODE_*`, `DISABLE_*`, `API_TIMEOUT_MS`, the `HTTP`, `HTTPS`, `NO` and `ALL` proxy variables, `NODE_EXTRA_CA_CERTS`, `NODE_TLS_REJECT_UNAUTHORIZED`, `NODE_USE_SYSTEM_CA`, `SSL_CERT_FILE` and `SSL_CERT_DIR`.

A service that already has a connection stays as it is, and the installer names what you have and the service lacks. These count as a connection:

- a gateway, token, key helper or sign-in of its own;
- a `claude` script of your own that sets a gateway or reads another file;
- a harness command that starts something other than `claude`, such as a launcher in any language, because it can set a gateway that the installer cannot see. `harness.extra_args` and `NIGHTAGENT_*` variables are read too;
- a unit that starts NightAgent in its own way or with another configuration file.

If managed settings in `/etc/claude-code` (`managed-settings.json` and `managed-settings.d`) already connect Claude, or you have no gateway yourself, the installer copies only proxy, certificate and similar settings and names the rest. If the service runs Codex, Copilot or Pi, it copies nothing.

The installer never writes to your own files. It prints names without values, except the path of a certificate or key helper that the service cannot read. The copies can hold your gateway token, so only the service account can read them, also when its `settings.json` was open to others before. Cloud variables such as `AWS_*` are not copied. When Claude uses that cloud, the installer names the ones to add to `nightagent.env`.

| Installer option | Effect |
| --- | --- |
| `--user ACCOUNT` | Runs the service as an account whose Claude already works, with its home, its `PATH`, its `claude` and its own settings. Writes `nightagent.service.d/zz-nightagent-user.conf`, which wins over `systemctl edit`. Later upgrades keep the account. |
| `--import-claude` | Also fills gaps in a service that already uses your gateway and token, or a wrapper, and copies what the installer left out. It adds what is new and still changes nothing. A service with another gateway or token stays as it is. To replace a value, such as a rotated token, edit it in the service account's `settings.json` or in `nightagent.env`. |
| `--no-import-claude` | Copies nothing. |

If the installer finds no gateway it says so, and the next installation tries again. Run it with `sudo` from the account where Claude works: after a plain root login it sees only root's settings. If it cannot read your shell profile, add the missing variables to `nightagent.env`. Do the same with a gateway that only an alias or a wrapper script of yours sets: the installer names such a script, but it cannot see an alias.

Files named in the settings are not copied. Every installation that looks at the settings, and `doctor`, says when the service account cannot read its `settings.json`, a certificate or an `apiKeyHelper`. Do not change the owner of a file that your own Claude uses. Run `doctor` with the service's environment, as the service's account:

```sh
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml doctor
```

`-environment` loads the variables in a file such as `nightagent.env`, and works with every command. `PATH` is the one in `nightagent.service`. If you changed it there, or installed with `--user`, use the service's own: `systemctl show nightagent -p Environment` prints it.

**Test harness** in Settings then sends a small prompt from the running service.

If `claude-setup` from 0.1.1 ran under `sudo`, your `settings.json` can belong to root and Claude ignores it. `ls -l ~/.claude/settings.json` shows the owner; `sudo chown "$USER" ~/.claude/settings.json` fixes it. The previous version is in `settings.json.nightagent-backup-<time>`.

## Merge NightAgent's Claude settings

NightAgent never overwrites Claude's `settings.json`. `nightagent claude-setup` starts a short session in the configured harness that merges the settings NightAgent wants (`claude.settings_wanted`, by default `templates/claude-settings.json`) into the settings already in place. Claude proposes the merged file and NightAgent checks it before writing:

- Every key and value you already had must still be there. Arrays may gain entries but must keep yours. If anything is removed or changed, NightAgent refuses the merge and leaves the file untouched.
- Every wanted value must be added unless you already have a different value, which is kept, or Claude names a reason to skip it, such as a broader permission rule you already have.
- Nothing else may appear. If Claude adds a setting that neither you nor NightAgent asked for, NightAgent refuses the merge.
- A rule you allow or ask about stays yours. NightAgent does not add a deny rule for the same pattern, because deny would win. A broader rule such as `Bash` still gets the narrower deny.
- The file keeps its owner and mode, also under `sudo`.
- Values under keys that look secret (token, key, secret, password, auth, credential, cookie) are replaced with placeholders before Claude sees them and are restored afterwards.
- The previous file is saved beside the real file as `settings.json.nightagent-backup-<time>`. A symlinked `settings.json` stays a symlink. If the file changes while Claude is working, NightAgent writes nothing.
- If the settings already hold every wanted value, no Claude session starts.

Preview first with `-dry-run`, then apply. For the systemd service account, load the same environment the service uses so Claude reaches your provider:

```sh
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml claude-setup -dry-run
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml claude-setup
```

For a standalone installation under your own account, run `PREFIX/bin/nightagent -config PREFIX/config/nightagent.yaml claude-setup`. The target is `$CLAUDE_CONFIG_DIR/settings.json` when that variable is set, otherwise `~/.claude/settings.json`; `-settings PATH` picks another file. To undo a merge, copy the backup back over `settings.json`. Edit `templates/claude-settings.json` to change what NightAgent asks for, and `templates/claude-settings-merge.txt` to change the instructions Claude receives.

## Turn on schedules

1. Copy a sample from `examples/scheduled/` to `share/scheduled/`, or create a schedule on the Schedules page or with [`nightagent schedule add`](CONFIG.md#the-schedule-command). Leave it disabled.
2. Check its next five dates on the Schedules page, then run `validate`.
3. Set `recurring.enabled: true` in Settings or the YAML file. Run `doctor` to test the folder lock, and that Node runs if you allow scripts.
4. Enable the schedule and watch its first run.

`scheduled/` must be apart from the inbox, results, responses and archive folders, and only one NightAgent service may use it. Other people can edit it over the share. To change several files at once, disable the schedule, copy the files, then enable it. Keep unrelated files and folders out of the schedule folders, because they block saves from the browser. A schedule folder that disappears from `scheduled/` counts as removed, and a date that was waiting is then dropped. When `scheduled/` itself goes away, as when its drive is unmounted, the schedules are suspended and kept, see [What uses a project](PROJECTS.md#what-uses-a-project).

A one-minute schedule creates 1,440 runs a day. NightAgent removes their prompt copies after `history.keep_days` and their step output after `logs.step_keep_days`, but never their answers, reports or run pages. Watch the disk space in `diagnostics`.

Back up `scheduled/`, `results/` and the history folder (`folders.archive`) together while the service is stopped. `results/.schedules/` holds the next dates and what has already run. Before you return to a version without schedules, set `recurring.enabled: false`, let the active run finish, then remove the `recurring` section and `folders.scheduled` from the YAML file, because older versions reject unknown keys. 0.1.1 also rejects the `logs` section and `folders.logs`, and the first 0.1.1 the `harness` section, as described under upgrades.

When `folders.scheduled` is on a share, let the service wait for the mount at boot: put `RequiresMountsFor=` with that folder under `[Unit]` in a drop-in, as [Sources](SOURCES.md) shows for the configuration folder. Without it NightAgent can start first. It then takes the share when it is mounted, but only if it could start in the empty folder below the mount point and the share has every schedule that it knew.

## Inspect problems from inside the VM

From a browser, open **Activity**, press **Problems**, open the failed step and press **Failed commands of this step**. [Logs](LOGS.md#the-logs-page) explains the page. Inside the VM, start with NightAgent's own log. Every error and warning is one record there, with the run and step it belongs to, the error and the last lines a failed program printed. [Logs](LOGS.md#find-last-nights-problems) has more ways to read it:

```sh
sudo sh -c 'cat /opt/nightagent/config/share/logs/nightagent-*.jsonl' | grep -E '"level":"(error|warn)"' | tail -n 20
```

The same records are in the journal. Look there when the share is gone, when the service does not start, and for what happened before it held the lock of the results folder:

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
| Schedule did not run | Open it on the Schedules page. The state says why: disabled, suspended, blocked or waiting for another run. A date is skipped if the previous run of the same prompt was still unfinished. Run `validate` for file problems, and search the log for `"schedule":"ID"`: `schedule.skipped`, `schedule.eval_failed` and `schedule.suspended` say why. |
| No schedule runs, or every schedule is blocked, after a share went away | NightAgent keeps the schedules that it cannot see and runs none of them. Mount the share with `folders.scheduled`, and they go on by themselves. If the message stays, restart NightAgent. The log has `schedule.suspended` or `schedule.missing`. If you removed all schedules yourself while NightAgent was off, add one, then restart. |
| Saved state of a schedule is damaged | NightAgent stops that schedule instead of guessing, so nothing runs twice. Restore `results/.schedules/<id>.json` from a backup, or remove it to start from the next future date. Then restart. |
| Schedules stay silent after the clock was wrong | NightAgent never runs a date before the last recorded start. If the clock was far ahead at that start, copy the schedule to a new folder name. |
| A save says an earlier one is unfinished | Someone else wrote the folder again while a save was replacing it, or after the service stopped during one. The versions from that save are in `scheduled/.transactions`. Copy what you need into the schedule folder, then remove `<id>.old` and `<id>.new`. Do this before you remove the schedule itself, or the older version comes back. |
| Claude works for you but not in NightAgent | Run `doctor` as the service account and use Test harness. See [Keep Claude working in a closed network](#keep-claude-working-in-a-closed-network). |
| A step is in a usage-limit wait | Read `share/results/<run-id>/.state/<prompt>.log` for the exact provider message. Compare it with `budget.patterns` and check the next attempt and session ID in `run.json`. |
| The harness fails at once | Run `doctor` to see the exact commands, then run one by hand as the service account. Check that flags in `harness.extra_args` belong to this harness. |
| Activity shows `settings.output_dir` after a start | `harness.output_dir`, or a folder it is compared with, is behind a symbolic link whose target does not exist, or its disk did not answer. The record names the link or the setting. Mount the disk, repair the link or change the output folder; none of these needs a restart. A changed `folders.*` path does. Until then a new session that is told this folder fails, and one that goes on waits up to 15 minutes for a disk that does not answer. Other prompts run as always. See [The output folder check](CONFIG.md#the-output-folder-check). |
| A step says **Waiting for the folder** | Its session goes on, but its output folder does not answer; Activity shows `step.folder_waiting` with the folder. Check that the disk or the network share is there. The step looks again every 5 seconds and goes on by itself. After 15 minutes it fails. It holds its lane meanwhile; **Cancel** ends the wait. See [The output folder check](CONFIG.md#the-output-folder-check). |
| A step failed because of its output folder | The reason says "the prompt was not started" or "the session was not continued", and names `harness.output_dir` or `output_dir of the prompt`. Check where the folder leads with `readlink -f`, and that its disk or network share answers. For `harness.output_dir`, repair the folder or change the setting, then press **Retry**, which starts the prompt over in a new session. For `output_dir of the prompt`, **Retry** helps only after a repair of the folder, because it reads the archived copy of the prompt. If the path itself is wrong, correct `output_dir` and add the prompt again. A step with a folder of its own keeps that folder on **Retry**, also when the setting changed. When the folder cannot be used any more, for example because its base is refused now, or the record in `run.json` is not a folder that NightAgent made, choose **Run again**: it gets a new folder. |
| Activity shows `prompt.output_note_failed` | The file of `harness.output_note` cannot be used: the record has the file and the reason (it cannot be read, is not a regular file, is over 4 KiB, is not UTF-8, has a NUL byte, or has no `{output_dir}`). The attempt went on with the built-in text. Repair the file, or remove it to use the built-in text. The next new session reads it again. |
| Session resume fails | Inspect the captured session ID, the harness's data directory, provider environment and working folder. Restore the same service home when moving a run. |
| NightAgent restarted | `service.started` in the log says how the stop before it went: `clean`, `failed` or `unclean`. The record before it says why. The scheduler recovers previously running steps, writes `run.recovered`, and resumes the saved session if possible. |
| A prompt of the chain did not start | **Prompts** says at each prompt what it waits for: the working hours, a run, another prompt, a step of a run that was canceled or skipped, or that failed while the prompt has **Last run must succeed** on (open the prompt for **Retry** and **Run anyway**), or a mistake of its own. In the log, look for `schedule.triggered`, `run.nothing_to_start`, `run.not_started` or `queue.held` since the hours opened. A start that failed is tried again after five minutes. `schedule.missed` means NightAgent was not running in any part of the last working hours. |
| Report stays queued | Look for `report.failed` in the log: it has the status and message of the model server and when the report is tried again. Test the Report generation model from Settings. The run continues independently. |
| The log folder has no new files | The share is full, read-only or gone. The Activity page shows a yellow line with the reason, and the journal has `log.write_failed`. The runs go on, and `log.write_resumed` says how many records are only in the journal once the folder can be written again. |
| The Activity page says "This browser cannot show Activity" | The browser has no WebAssembly or no web workers. Use a current Chrome, Edge, Firefox or Safari. Until then the page offers the last 24 hours and, when one exists, the newest run as files. |
| The **Settings assistant** says it is off, or fails | No model has the use **Settings assistant** in Settings › LLM models, or the file that `assistant.template` names cannot be read or is empty. Correct the path or the file, or set `templates/settings_assistant.txt`: when that file is missing, the text built into NightAgent is used. Look for `settings.assist_failed` in the log: its `kind` says whether the model server failed, did not answer in time, or did not answer in the JSON form that the instructions ask for. |
| **Ask** on the Activity page is off | The panel says why: no Activity inquiry model, an effective context window below 8,000, or a `logs.chat_template` that lacks a word in braces or names a file of your own that is missing. Choose or test the model in Settings › LLM models. The rest of the page works without it. |

### An SFTP source that is down or slow

The row of the source in **Settings › Sources** shows the state of its connections and the last error. A changed host key, a refused sign-in, a server that allows fewer connections (`MaxSessions`, `MaxStartups` on OpenSSH) and a slow link each have their own sign there. See [SFTP troubleshooting](SOURCES.md#sftp-troubleshooting). The row also shows the write connections of a source that may write (it says **Write not used (read only)** for one that may not).

### SFTP claims and leftovers

An SFTP source that may write keeps its working files in a folder named `.nightagent` in the prompts folder and in the answers folder (see [What is written](SOURCES.md#what-is-written)). NightAgent never deletes anything there except what this page says, and it never touches the claims of another machine. A source that is read only writes nothing, so none of this applies to it. The check **write** of **Test connection** makes, renames and deletes a file inside `.nightagent/tmp`. It does not prove a rename out of that folder to a prompt or answer name, so a refusal of that rename shows at the first real write or claim.

| What you see | Cause and what to do |
| --- | --- |
| A prompt is listed as held by `NightAgent <instance>, claim <folder>`, and that NightAgent is gone | A NightAgent on another machine took the prompt and stopped before it gave it back or removed it. Nothing ends such a claim by itself, because a clock cannot tell a slow night from a lost machine. **First make sure that NightAgent is really gone**, and look at its runs: did the prompt run? If it did, delete the claimed file. If it did not, move it back to the prompts folder under its own name, and do not overwrite a file that is there: `mv -n /prompts/.nightagent/claims/<instance>/<token>.<source>/1a-plan.md /prompts/1a-plan.md`, or **rename** in your SFTP client. The next list shows the prompt free. Then delete the empty `<token>.<source>` and `<instance>` folders. |
| A prompt of your own instance is in `.nightagent/claims/<your instance>/` | Leave it. The next start compares its text with the run: it deletes the file if this text ran and nobody wrote to it for 10 minutes, keeps it until then (renamed to `<name>.md.ran`, see the last row), and gives it back under `<name>.md` if another text is in it. A claim of another source ID of the same instance stays as it is: it belongs to that source. |
| A file is in `.nightagent/replaced/<token>/` | A claim was given back after a new prompt with the same name had appeared. The new prompt stayed, and the older one was kept here. Or its name is in the run of an earlier start and its text could not be compared with that run, because the run is from an older NightAgent that did not record the text, or because the file could not be read. Then it may hold a text that never ran. Or it was marked `<name>.md.ran` and no run of it is known: its text ran and the history of that run is gone, or it is the original of a chain copy that stayed in the chain and runs from there. So it did not go back. A folder `<token>-2` has a file whose name was taken in `<token>`. It never runs by itself and NightAgent never deletes it. Read it, use it again (move it to the prompts folder under another name) or delete it. After a crash, look into `.nightagent/replaced/` even when no event names a file: the event `prompt.kept` (`why` `set_aside`) appears only when the start that moved the file saves a run. |
| Files with a 32-digit hexadecimal name in `.nightagent/tmp` | Leftovers of a write whose connection was lost. They are never visible under a prompt or answer name. NightAgent removes those more than 24 hours older than the folder itself, at a start (in the prompts folder) and after a copy of answers (in the answers folder), at most 100 at a time. So only the server's clock counts, and a server that does not change the time of a folder when a file in it changes keeps them: delete files older than a day by hand. It removes none on a server without `posix-rename@openssh.com`, because there a temporary file can be the only copy of an answer that did not finish: open the newest one, and if it is complete, rename it to the name it lacked. Otherwise delete files older than a day. |
| An error "the server cannot replace a file in one step: the old … may be gone, and the new one is complete in `.nightagent/tmp/…`", or a file with a 32-digit name in `.nightagent/tmp` (with `.kept` at the end or without) | The only copy of a file whose replacement failed: the server removed the old file and then refused the rename, or the connection was lost between the two. The error names the file that exists, with `.kept` at the end when NightAgent could rename it, and without when it could not. When NightAgent cannot tell which of the two exists (the connection was lost, or the server did not say whether it renamed), the error names both, as `<digits> or <digits>.kept`. Look for both names in `<root>/.nightagent/tmp/`: the one that exists holds the only copy. NightAgent never deletes it. Rename it to the final name, or delete it when you do not need it. |
| `the mode of … cannot be set` in a write or in the check **write** | The server refused to give a new file its mode for another reason than that it cannot set modes. Read the text after it. A server that cannot set modes at all is no problem: files get the server's default mode, so set the umask of the account there. |
| `the connection was lost before the server confirmed the write, so it is not known whether the file is there` | The connection dropped in the moment between sending the final rename and the answer, and the look afterwards did not tell. Look at the folder on the server and at the runs before you add the prompt again. Repeat the write when the file is not there. Answers and copies of answers may be repeated as they are; a prompt that must not replace a file can say "already exists" for its own file. The same text can follow a refusal of the server when the look afterwards cannot tell whose file has the final name, and for an account that may write and not read, since the look reads a file of up to 4 MiB back. |
| **Test connection** warns: `This server has no atomic rename (posix-rename@openssh.com), so use this folder with one NightAgent only.` | The server offers only the plain SFTP rename. One NightAgent is safe. Two NightAgents on one folder may each take the same prompt, and a prompt uploaded under that name in the same instant can be removed. Use one NightAgent, or a server with OpenSSH. |
| `claim_mode is atomic, and the server does not offer posix-rename@openssh.com` | **Claiming prompts** is `atomic` and the server has no atomic rename. Move the source to an OpenSSH server, or set `claim_mode: auto` and accept the limits in [Claims on an SFTP server](SOURCES.md#claims-on-an-sftp-server). |
| `too many calls are waiting for a connection` on writes | More than 64 writes or claims waited for a write connection. The server is slow or stuck; look at the last error of the Write connections on the row. Raise `write_connections` (up to 4) only if the server allows it. |
| A prompt that was just uploaded does not run, or a start takes 10 seconds longer | NightAgent takes only a prompt that nobody wrote to for 10 seconds. It waits that long once for the younger ones. One that is still being written, or for which the **Time limit** leaves no time, stays in the folder with its chain and waits for the next start: `prompt.kept` names it (`why` `being_written`), or the source is skipped with "it was written to just now" and the chain tries again after 5 minutes. If a complete prompt always waits, look at the **Time limit** of the source (at least 20 seconds). |
| A start is slow, or runs out of time while it claims | Each prompt is read, claimed and read again, about 15 round trips. Raise **Time limit** of the source, or keep fewer prompts waiting in one folder. |
| Prompts that ran are still in `.nightagent/claims`, some as `<name>.md.ran` | A prompt is deleted only when its text is the one that ran and nobody wrote to it for 10 minutes. One that ran and only waits for that is renamed to `<name>.md.ran` in its claim folder, so one that was uploaded just before the start stays there until a later start, and nothing is reported. A `.ran` file is no claim: no NightAgent waits for it and no prompt is held by it. The end of a start has 5 seconds plus half a second for each prompt it took (at most 30 seconds, and at most 5 once the service stops); on a slow link the next start deletes the rest. They cannot run twice meanwhile, because they are out of the prompts folder. `prompt.kept` with `claim_kept` names a file that changed while it was read or could not be settled, and a queued original whose text was not known (the next start compares it). |
| A prompt of a source is still in its folder although a run ran its copy | The start could not take the original away (the server refused to move another prompt, the connection was lost, or a prompt beside it was invalid). The run remembers it (`original_left` of its step), and the next start that lists the folder removes the file when its text and its older time are those of the run; it does not run it. Leave it. A file with another text or a newer time is a new prompt and runs (a folder or S3 prompt also when files beside it are new or changed). One that is younger than 10 minutes waits. If a prompt is named in the log as refused by the server, or a start fails with an error that names it, look at its rights on the server. |
| A source is skipped, and a left original has the same step number as a new prompt | The original that an earlier run left in the source (see the row above) and a new prompt have the same step number, and the source is skipped. Delete the left original from the source; the run that made its copy has its text. |

After a change of the ID of a source, or when a source is removed, its claims stay where they are. They belong to the old ID: settle them as in the first row. Files marked `.ran` there hold nothing back; delete them when no upload is open, and compare each one with the prompt in the run first, because the rest of a late upload can be in it. The same holds for a source that is switched off.

After a change of the folder or the server while a start has prompts claimed, those prompts can stay in `.nightagent/claims` of the old folder. A start that waits for a fresh prompt already has the others claimed, so this time is up to 10 seconds longer. No later start looks there: settle them as in the first row. After any other change of the connection, such as the user or the key, the next start that asks the source settles them. While a source is switched off or read only, or **Run by name** is off, its claims wait for that start too.

## Run artifacts and offline smoke test

- `history/<run-id>/`, or `archive/<run-id>/` in an installation from before that name, contains the exact prompts the run took, byte for byte, until `history.keep_days` after the run ended, 7 days by default. [History](API.md#history) lists them, reads or downloads one, adds a kept copy to the chain, or puts one back in the inbox as a waiting file. `run.json` then says when they were removed.
- `results/<run-id>/.state/run.json` contains the timestamps, attempts, waits, status changes, sessions, and report queue state.
- `results/<run-id>/.state/<prompt>.log` contains the stream and diagnostics, and `<prompt>.times` beside it the time of each of its lines. One attempt keeps at most `logs.step_max_mb`, and both files are removed `logs.step_keep_days` after the run, 7 days by default. Answers and reports stay.
- `logs/nightagent-<time>.jsonl` contains NightAgent's own records, one JSON object per line. See [Logs](LOGS.md).
- `results/<run-id>/<step>.md` contains the emitted final result when available.
- `responses/<run-id>/index.html` links to the self-contained reports.

On the VM, extract `nightagent-<version>-dev.zip`, change to the extracted archive's root, and run `sh testdata/offline-check.sh`. The smoke-test script is in the development archive, not the production zip. It installs a temporary standalone copy, runs fake Claude and a loopback fake model, and checks report generation, the log records of the night, a range of them through `/api/logs` and the HTTP endpoint. `make offline-check` on the release machine also checks the licences of SQLite and Monaco and that the program serves the files of the Activity page. To test with only loopback available, run the script in a network namespace that has loopback enabled, or use the already-isolated VM. It never changes the system service or production share.
