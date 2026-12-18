# Changelog

## Unreleased

- Add recurring prompts. Each folder in `share/scheduled` holds a `prompt.md` and a `settings.json` with a daily, weekly, cron, interval or JavaScript timetable. They are off until you set `recurring.enabled`. See [Recurring prompts](docs/CONFIG.md#recurring-prompts).
- Add a Schedules page to create, edit, preview, enable and follow recurring prompts, and `/api/schedules` behind it.
- Add `nightagent schedule` to list, add, enable and disable recurring prompts from a terminal.
- Add `GET /api/runs`, `GET /api/runs/{run}` and `GET /api/status?limit=N`. The browser now loads recent runs first and older runs on request.
- `validate`, `doctor` and `diagnostics` also cover recurring prompts.
- The nightly snapshot is now saved before the start is marked as done, so a crash at that moment can no longer skip a night.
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

## 0.1.1

- Add `nightagent claude-setup`. A Claude session merges NightAgent's wanted Claude Code settings into the existing `settings.json`. NightAgent refuses any merge that drops or changes an existing value, hides secrets from the session, keeps a backup, and supports `-dry-run`.
- Add `claude.settings_wanted` and `claude.settings_prompt` with editable templates. `doctor` checks both.

## 0.1.0

Initial NightAgent release. Includes durable Claude Code runs, a headless web interface, shared-folder reports, and an offline Linux zip.
