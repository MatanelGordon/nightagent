# Changelog

## Unreleased

- Add recurring prompts. Each folder in `share/scheduled` holds a `prompt.md` and a `settings.json` with a daily, weekly, cron, interval or JavaScript timetable. They are off until you set `recurring.enabled`. See [Recurring prompts](docs/CONFIG.md#recurring-prompts).
- Add a Schedules page to create, edit, preview, enable and follow recurring prompts, and `/api/schedules` behind it.
- Add `GET /api/runs`, `GET /api/runs/{run}` and `GET /api/status?limit=N`. The browser now loads recent runs first and older runs on request.
- `validate`, `doctor` and `diagnostics` also cover recurring prompts.
- The nightly snapshot is now saved before the start is marked as done, so a crash at that moment can no longer skip a night.

## 0.1.1

- Add `nightagent claude-setup`. A Claude session merges NightAgent's wanted Claude Code settings into the existing `settings.json`. NightAgent refuses any merge that drops or changes an existing value, hides secrets from the session, keeps a backup, and supports `-dry-run`.
- Add `claude.settings_wanted` and `claude.settings_prompt` with editable templates. `doctor` checks both.

## 0.1.0

Initial NightAgent release. Includes durable Claude Code runs, a headless web interface, shared-folder reports, and an offline Linux zip.
