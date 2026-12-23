# Changelog

## Unreleased

- Add a durable next-run queue. Scheduling copies an upload, waiting file or kept history prompt byte for byte; entries can form chains or join several last steps, and a start takes the whole queue into one run. Queue state and prompt copies survive restarts under `results/.queue`. Phase 1 reserves `/api/queue` with a 501 response until the API package lands.
- **Upgrading keeps scheduling inbox files by name.** A configuration without `folders.schedule_by_name` behaves as before (`true`), while fresh example configurations set it to `false`. When a run from an earlier release exists, the first start imports runnable waiting prompts into the queue once; identical by-name copies are skipped, so nothing runs twice. If they do not all fit in the queue's 1,000 entries, none are imported and they keep running by name. Set `NIGHTAGENT_FOLDERS_SCHEDULE_BY_NAME=false` only when a scheduling client is ready. An older release ignores `.queue`, so queued prompts wait through a downgrade; remove `folders.schedule_by_name` and `harness.join_note` before going back.
- **NightAgent works for a whole machine, not for one Git repository.** It no longer runs Git: no worktree per chain, no push block, no commit list or diff for a step, no clean-up of worktrees, and `nightagent doctor` no longer needs Git, so the Docker image passes it. Removed: `chains.repo`, `chains.base_branch`, `chains.git_command`, `chains.never_push`, `chains.cleanup_days`, `folders.worktrees` and the `repo:` front matter of a prompt. Kept: chains as the order of steps, `chains.max_parallel_chains` (**Prompts at once**), `chains.pattern` and `chains.branch_pattern` (**Branch name**). Steps now run in `harness.workdir` or the `workdir` of their prompt.
- Add `{branch}`. In a prompt, in the night note and in the continue prompt it becomes the `chains.branch_pattern` of the step's chain, such as `night/2026-12-22_1700/chain-a`. NightAgent only passes the name on: it never creates, checks out or pushes a branch. The default night note asks the agent to use it if it commits.
- **Upgrading:** a configuration, an environment variable such as `NIGHTAGENT_CHAINS_REPO`, or a prompt that still sets a removed key loads as before. NightAgent ignores it and writes one `settings.key_removed` warning for it; saving from Settings drops it from the file. Older runs keep their branch, commits and diff, and still show them. The events `worktree.created`, `worktree.cleaned`, `worktree.kept`, `git.command` and `step.diff_failed` are retired. See [Migration](docs/MIGRATION.md).
- The app has a favicon: the moon of its sidebar.
- Add an optional Docker image that runs no coding agent itself. It sends every prompt over SSH to Claude Code or Codex on another machine, streams the session back, and copies the files the agent made into the share. It is about 25 MB, runs as a non-root user, and keeps the share and configuration in volumes. `docker-compose.yml` is a ready example. See [Docker and SSH](docs/DOCKER.md).
- Add `remote/nightagent-ssh`, which runs the harness on another machine over SSH, with or without Docker. Put it in front of `harness.command`. Each step runs in its own remote folder, prompts arrive unchanged, the exit code is kept, host keys are always checked, and the step's files come back into `results/<run>/<step>/`, also after a failure. Canceling a step stops the remote harness.
- The harness gets `NIGHTAGENT_RUN_ID`, `NIGHTAGENT_STEP` and `NIGHTAGENT_RESULTS_DIR` in its environment.
- Add `make docker-e2e`, which tests the image and the wrapper against a throwaway SSH server.
- Add history: the exact copy that a run keeps of each prompt it took, byte for byte, with its run, step, outcome and links. `GET /api/history` lists the copies that are kept, and reads or downloads one. Running a kept copy again comes with the Prompts page's scheduling. `POST /api/history/enqueue` puts a past prompt back as a waiting file in its source (or the inbox), and never replaces a file there, so the inbox folder must support hard links; this does not start a run. See [History](docs/API.md#history). The pages of the browser for it come later; until then use the API.
- A run records what started it (`trigger`: `schedule`, `manual`, `recurring` or `rerun`), and a step that runs a prompt again names it in `rerun_of`. `run.started` says `rerun_of` too. A rerun that works does not stop the nightly start: the night's snapshot waits behind it. Run now is still refused while any run has not ended.
- **An update now removes the prompt copies of old runs.** `archive/<run>/` goes `history.keep_days` after its run ended, 7 days by default. Runs that ended before the update keep their copies for 7 days from its first start. Answers, reports and run pages stay, but Retry and Rerun of such a run answer that its prompts were removed. With `folders.snapshot: move`, the default, that copy is the only one left of a prompt. To keep every copy, set `history.keep_days: 0`, or add `NIGHTAGENT_HISTORY_KEEP_DAYS=0` to `nightagent.env` before you update. Remove the `history` section before you go back to an earlier release, see [Operations](docs/OPERATIONS.md#go-back-to-an-earlier-release).

## 0.2.0

- Add the **Logs** page. Choose a range and its sources, NightAgent's records and the sessions of the agents, and read them in one time line: filter by text, level, event, run and step, open the details of a row with what to do next, and go from **Problems** to the command that failed in three clicks. **Follow** adds new rows every two seconds. **Download** saves the rows of a filter, the whole range, or a run as ZIP with its sessions and answers. Run and step pages have a **Logs** button. See [Logs](docs/LOGS.md#the-logs-page).
- The **SQL** tab of the Logs page runs SQLite on the loaded rows in the browser, with an editor that completes and explains tables, columns and events, eight example queries and the last 20 of yours. Only `select`, `with` and `explain` work.
- **Ask** answers questions about the loaded rows with the report model. It looks things up by itself, shows each lookup, and links the rows it names. The question, an overview and the excerpts it looks up go to `report.url` only, with known secrets hidden; that cannot catch every secret. The chat has not been tried with a real model yet. `logs.chat_context`, `logs.chat_rounds` and `logs.chat_template` set its limits and its instructions.
- The release carries SQLite (`sql.js` 1.17.0) and the Monaco editor 0.58.0 as unchanged files with their checksums, and their licences in `LICENSES/sqljs.txt`, `monaco.txt` and `monaco-third-party.txt`. The program is about 5.7 MB larger. Only the SQLite worker may compile WebAssembly; the page keeps its policy.
- Add `/api/logs` with `size`, `range`, `raw`, `events`, `download` and `chat`. See [HTTP API](docs/API.md#logs).
- Add NightAgent's own log. Every important moment and every error is one JSON record in `share/logs`, with the run and step it belongs to, what failed and what to do. The files start again at 10 MB and at midnight, and go after 30 days or above 200 MB together. The same records go to the system journal. [Logs](docs/LOGS.md) shows how to find last night's errors with `grep` or `jq`, and [Events](docs/EVENTS.md) lists every event.
- **An update now removes step output older than a week.** The full output of a step, `results/<run>/.state/<step>.log`, is removed 7 days after its run, also for runs from before the update, as soon as the new release starts. Answers and reports stay. To keep all of it, set `logs.step_keep_days: 0`, or add `NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0` to `nightagent.env` before you update. See [Migration](docs/MIGRATION.md).
- One attempt of a step stores at most 200 MB of output (`logs.step_max_mb`). The step goes on, and its log says where it was cut. A `.times` file beside each step log holds the time of each line.
- Settings has a **Logs** tab, and **Folders** has the log folder: `logs.level`, `file_mb`, `keep_days`, `total_mb`, `step_max_mb`, `step_keep_days` and `folders.logs`. They apply without a restart, except the folder. Releases without the log, such as 0.1.1, refuse a settings file with them. Saving from Settings writes them, and also the `recurring` section and `folders.scheduled`, which 0.1.1 refuses too, so remove all four before you go back.
- Errors that were silent are now recorded: a report that fails, a diff or a step log that cannot be written, a worktree that cannot be removed, a prompt left in the inbox, a run state or overview that cannot be saved, a request that fails because of the share, and a wrong password.
- Secrets are hidden in the log: `report.token`, `server.password`, variables with secret names, and text that looks like a known kind of key. The last lines of a failed attempt are hidden before they are cut. Hiding cannot catch every form, see [Logs](docs/LOGS.md#what-is-hidden-and-what-cannot-be).
- The journal gets the same records, one line each, such as `ERROR step.failed run=… step=… …`. Lines of earlier releases such as `scheduled start:` are gone; `NightAgent … listening on …` stays.
- The service opens its port before the first run starts, and its last record says how it stopped. The next start says whether that stop was clean, failed, or unclean after a crash.
- A log folder that is missing, full or read-only never stops the service. The records go to the journal until it can be written again.
- Add recurring prompts. Each folder in `share/scheduled` holds a `prompt.md` and a `settings.json` with a daily, weekly, cron, interval or JavaScript timetable. They are off until you set `recurring.enabled`. See [Recurring prompts](docs/CONFIG.md#recurring-prompts).
- JavaScript timetables run with Node. The release zip includes Node 24 for Linux, and the installer adds it as `nightagent-node` next to NightAgent when the host has no working Node. It needs no network.
- The release no longer carries `fake-claude` and `fake-vllm`, and the installer no longer puts them in `bin/`: Claude and the model server come from your network. The tests and `testdata/offline-check.sh` build them from `src/` when they need them. An update leaves the ones of an earlier release where they are; `uninstall.sh` removes them.
- Change the code on the machine itself, without a network: `test.sh` runs the tests of the source in the release with its Go and Node, `rebuild.sh` compiles it, and `install.sh --program src/build/nightagent` installs the result. `dev.sh` runs any command with those tools. See [Change the code and rebuild](docs/README.md#change-the-code-and-rebuild).
- Add a Schedules page to create, edit, preview, enable and follow recurring prompts, and `/api/schedules` behind it.
- Add `nightagent schedule` to list, add, enable and disable recurring prompts from a terminal.
- Add `GET /api/runs`, `GET /api/runs/{run}` and `GET /api/status?limit=N`. The browser now loads recent runs first and older runs on request.
- `validate`, `doctor` and `diagnostics` also cover recurring prompts.
- The nightly snapshot is now saved before the start is marked as done, so a crash at that moment can no longer skip a night.
- Claude keeps its offline settings. When the service has no gateway, token or key helper, the installer copies the connection settings and exported variables that work for you to the service account. A service that already connects, or that starts Claude through a launcher of its own, stays as it is, and the installer names what it lacks. `install.sh --user ACCOUNT` runs the service as an account whose Claude works.
- An upgrade keeps an edited `nightagent.service`, the account it names, and the mode of your share folder.
- `claude-setup` keeps the owner of `settings.json` under `sudo`, refuses settings nobody asked for, and does not deny a rule you allow or ask about.
- `doctor` checks that Claude's settings, certificates and key helper are readable.
- `nightagent -environment PATH` runs a command with the variables of a file such as `nightagent.env`.
- Reports, night overviews and raw output open inside the app. When Claude answers with an HTML page, the app shows it as a page, in a sandbox.
- Fix: "Night overview" answered 404. An open overview now follows the run.
- Fix: a browser could show the old report after Regenerate report.
- Fix: `install.sh --no-systemd --prefix` into a folder that others use, such as `/usr/local`, set that folder and its `bin` to mode 750, so other accounts could no longer use them. Only the folders the installer makes get that mode now.
- Live updates no longer rebuild the page, so focus, hover and text selection stay. Views no longer go blank while loading, Back returns to your place, and messages show wherever you are on the page. Moving a prompt or pausing a run keeps the keyboard focus.
- The Prompts page picks up files dropped in the share and asks before it discards a draft.
- Enter on Previous, Next or a tab of the viewer keeps the keyboard focus. Settings loads by itself after a failed try, and shows the result of a connection test also when you saved or left in the meantime.
- Settings has a tab for each section, and an "i" next to every setting that explains it. A mistake in another tab opens that tab, and the message names the setting.
- Missing raw output shows a message in the viewer.
- A long log opens at its end. Characters are no longer cut in half between updates.
- A slow browser can no longer hold up the runs, and one unanswered request no longer stops the updates.
- Text typed while a prompt is being saved is no longer lost.
- Choose the harness. The new `harness` section holds the whole command, so NightAgent can run Claude Code, Codex, Copilot, Pi or your own script. Settings has a button that fills in each one.
- `harness.extra_args` adds flags such as `--dangerously-skip-permissions` to every run. In Settings you type them as words, with quotes around spaces. `{extra_args}` picks their place in the command.
- `harness.resume_command` sets the whole command for a saved session. Codex needs this.
- Fix: Claude Code refused a prompt that starts with a dash, such as a Markdown list. The default command now passes the prompt after `--`. An existing YAML file keeps its old command, so pick Claude Code in Settings, which keeps a full path to `claude`, or copy the new command to get the fix.
- `doctor` prints the exact commands for new and saved sessions, and warns when flags would land after a `--`.
- Switching harness while a step waits starts a new session instead of resuming one the new harness does not know.
- A failure counts as a usage limit only when the harness gives that reason, or, if it gives none, when the last lines of its output do. An earlier mention, such as a file named `budget.go`, or a Git error no longer causes a wait.
- Fix: a Claude subscription limit ("You've hit your 5-hour limit" or "weekly limit") failed the step instead of waiting. This also works with an existing YAML file.
- A run that stops at Claude Code's `--max-budget-usd` fails at once. Before, NightAgent waited and spent the amount again every few minutes.
- Settings refuses to test a harness while the form has unsaved changes, and the result names the harness it ran.
- `claude.command` and the related `claude.*` settings, variables and `POST /api/test/claude` still work under their old names. Saving from Settings writes the new ones, which older releases cannot read. `GET /api/settings` now returns these values under `harness`.
- In `diagnostics`, `executables.claude` is now `executables.harness`.
- Add `docs/MIGRATION.md`, a step-by-step guide that an AI model can follow to move an installed 0.1.1 to this release, with rollback and troubleshooting.

## 0.1.1

- Add `nightagent claude-setup`. A Claude session merges NightAgent's wanted Claude Code settings into the existing `settings.json`. NightAgent refuses any merge that drops or changes an existing value, hides secrets from the session, keeps a backup, and supports `-dry-run`.
- Add `claude.settings_wanted` and `claude.settings_prompt` with editable templates. `doctor` checks both.

## 0.1.0

Initial NightAgent release. Includes durable Claude Code runs, a headless web interface, shared-folder reports, and an offline Linux zip.
