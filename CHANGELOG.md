# Changelog

## Unreleased

- Add recurring prompts. Each folder in `share/scheduled` holds a `prompt.md` and a `settings.json` with a daily, weekly, cron, interval or JavaScript timetable. They are off until you set `recurring.enabled`. See [Recurring prompts](docs/CONFIG.md#recurring-prompts).
- JavaScript timetables run with Node. The release zip includes Node 24 for Linux, and the installer adds it as `nightagent-node` next to NightAgent when the host has no working Node. It needs no network.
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
