# Changelog

## Unreleased

- Choose the harness. The new `harness` section holds the whole command, so NightAgent can run Claude Code, Codex, Copilot, Pi or your own script. Settings has a button that fills in each one.
- `harness.extra_args` adds flags such as `--dangerously-skip-permissions` to every run. In Settings you can type them as in a terminal. `{extra_args}` picks their place in the command.
- `harness.resume_command` sets the whole command for a saved session. Codex needs this.
- Fix: Claude Code refused a prompt that starts with a dash, such as a Markdown list. The default command now passes the prompt after `--`. An existing YAML file keeps its old command, so pick Claude Code in Settings or copy the new command to get the fix.
- `doctor` prints the exact commands for new and saved sessions.
- Switching harness while a step waits starts a new session instead of resuming one the new harness does not know.
- `claude.command` and the related `claude.*` settings, variables and `POST /api/test/claude` still work under their old names. Saving from Settings writes the new ones, which older releases cannot read.
- In `diagnostics`, `executables.claude` is now `executables.harness`.

## 0.1.1

- Add `nightagent claude-setup`. A Claude session merges NightAgent's wanted Claude Code settings into the existing `settings.json`. NightAgent refuses any merge that drops or changes an existing value, hides secrets from the session, keeps a backup, and supports `-dry-run`.
- Add `claude.settings_wanted` and `claude.settings_prompt` with editable templates. `doctor` checks both.

## 0.1.0

Initial NightAgent release. Includes durable Claude Code runs, a headless web interface, shared-folder reports, and an offline Linux zip.
