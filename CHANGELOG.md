# Changelog

## Unreleased

- Claude keeps its offline settings. When the service has no gateway, token or key helper, the installer copies the connection settings and exported variables that work for you to the service account. A service that already connects stays as it is, and the installer names what it lacks. `install.sh --user ACCOUNT` runs the service as an account whose Claude works.
- An upgrade keeps an edited `nightagent.service`, the account it names, and the mode of your share folder.
- `claude-setup` keeps the owner of `settings.json` under `sudo`, refuses settings nobody asked for, and does not deny a rule you allow or ask about.
- `doctor` checks that Claude's settings, certificates and key helper are readable.
- Reports, night overviews and raw output open inside the app. When Claude answers with an HTML page, the app shows it as a page, in a sandbox.
- Fix: "Night overview" answered 404. An open overview now follows the run.
- Fix: a browser could show the old report after Regenerate report.
- Live updates no longer rebuild the page, so focus, hover and text selection stay. Views no longer go blank while loading, Back returns to your place, and messages show wherever you are on the page. Moving a prompt or pausing a run keeps the keyboard focus.
- The Prompts page picks up files dropped in the share and asks before it discards a draft.
- Missing raw output shows a message in the viewer.
- A long log opens at its end. Characters are no longer cut in half between updates.
- A slow browser can no longer hold up the runs, and one unanswered request no longer stops the updates.
- Text typed while a prompt is being saved is no longer lost.

## 0.1.1

- Add `nightagent claude-setup`. A Claude session merges NightAgent's wanted Claude Code settings into the existing `settings.json`. NightAgent refuses any merge that drops or changes an existing value, hides secrets from the session, keeps a backup, and supports `-dry-run`.
- Add `claude.settings_wanted` and `claude.settings_prompt` with editable templates. `doctor` checks both.

## 0.1.0

Initial NightAgent release. Includes durable Claude Code runs, a headless web interface, shared-folder reports, and an offline Linux zip.
