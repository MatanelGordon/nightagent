# Configuration

The shipped `nightagent.example.yaml` lists and comments every option. Open Settings for the effective value and the source of any override. In the CLI use `nightagent -config PATH COMMAND`. The default is `nightagent.yaml` in the current directory.

Every YAML key can be overridden with `NIGHTAGENT_<SECTION>_<KEY>`. For example, set `NIGHTAGENT_SERVER_PORT=9080`. List environment variables accept YAML or JSON arrays such as `["Sunday","Monday"]`. Values are used in this order, highest priority first.

1. `VLLM_URL`, `VLLM_MODEL`, or `VLLM_TOKEN` for their corresponding report settings.
2. `NIGHTAGENT_*`.
3. YAML file.
4. Built-in defaults.

The Settings UI masks secrets, displays environment overrides as read-only, and writes YAML through a synced temporary file and atomic rename. The save preserves settings, while YAML comments remain in the example file. Listener address, port, base path, and folder paths take effect at restart. Other edits apply to subsequent operations. On each configured day, `schedule.start` snapshots the inbox and opens the execution window. At `schedule.stop_after`, NightAgent stops starting attempts, including retries. Attempts already running can finish. Times use `schedule.timezone`. If the stop time is earlier than the start time, the scheduled window crosses midnight. Run now starts immediately and uses the next occurrence of each configured cutoff time. Running processes keep the configuration they started with.

## Prompts

The default name layout is `<step>[chain][-slug].md`. For example, `1a-review.md` and `2a-test.md` run sequentially, while `1b-docs.md` runs in its own chain. Files such as `notes.md` are listed as ignored. A duplicate numeric position in a chain blocks the run. Number exchanges preserve file content, slug, and chain suffix. Share folders should be on a filesystem that supports advisory locking, atomic rename, and file synchronization.

A prompt may start with YAML front matter between two `---` lines.

| Field | Effect |
| --- | --- |
| `workdir` | With no repo, an absolute path or a path relative to the configuration directory. With a repo, a relative subdirectory of the worktree. |
| `repo` | Local Git repository path. All steps in a chain must resolve to the same repository setting. |
| `model` | Claude model to pass using `--model`. |
| `extra_args` | Additional literal argv entries after the global extras and model. |
| `timeout` | Attempt time as a Go duration, for example `25m` or `1h15m`. |
| `max_retries` | Ordinary retry count after the first failure. Zero disables ordinary retries. |
| `skip_report` | Skip automatic report generation for the step. The operator can still request a report. |

## Recurring prompts

A recurring prompt is a folder in `folders.scheduled`. The folder name is its permanent ID, so use lowercase letters, digits and dashes.

```text
share/scheduled/
└── monday-review/
    ├── prompt.md        the prompt, with the same optional front matter as above
    ├── settings.json    its name, time zone and timetable
    └── next.js          only for a JavaScript schedule
```

```json
{
  "version": 1,
  "name": "Monday review",
  "enabled": true,
  "timezone": "Asia/Jerusalem",
  "schedule": { "type": "weekly", "days": ["Monday"], "at": "09:00" }
}
```

Create folders by hand, on the Schedules page or through the [HTTP API](API.md#schedules). All three edit the same files. NightAgent notices a changed folder at the next `recurring.scan_interval` and waits until it has stopped changing. To retire a schedule, disable it and move its folder out of `scheduled/`. Its past runs stay available. `examples/scheduled/` has disabled samples to copy.

Nothing runs until `recurring.enabled` is true. You can write and preview schedules before that. Turning the switch off, or disabling a schedule, drops its pending date. Turning it on again starts from the next future date.

| `type` | Other fields | Runs |
| --- | --- | --- |
| `daily` | `at` | Every day at a local time, such as `"09:00"`. |
| `weekly` | `days`, `at` | On the named weekdays at a local time. |
| `cron` | `expression` | At each local minute that matches five fields: minute, hour, day of month, month, day of week. Lists, ranges, steps and names such as `MON-FRI` work. If both day fields are restricted, either may match. Macros such as `@daily` are not supported. |
| `interval` | `every`, `anchor` | At a fixed elapsed distance from `anchor`, which needs an offset: `"every": "90m", "anchor": "2026-12-18T08:00:00Z"`. Units are `s`, `m`, `h`, `d` and `w`, up to 3650 days. A day is always 24 hours. |
| `script` | none | At the date that `next.js` prints. |

When clocks go forward over a chosen local time, the prompt runs at the next valid minute. When they go back and the time happens twice, it runs the first time only.

### When runs start

- One run works at a time. A schedule that is due during another run waits. If several are waiting, the one that has waited longest goes first. The nightly inbox snapshot is still taken on time during a recurring run. It starts as soon as that run ends, before any other recurring prompt.
- A schedule never overlaps or queues behind itself. If its own run is still unfinished when its next date arrives, that date is skipped. A run that is paused, retrying or waiting for budget is unfinished too.
- Other missed dates are combined. After downtime, or after waiting for other runs, a schedule runs once and then continues from its next future date.
- A run keeps a private copy of the prompt. Later edits apply to the next run. Editing only the prompt or the name keeps a waiting date. Editing the timetable replaces it.
- `schedule.stop_after` and `budget.cutoff` apply to recurring runs too, from the moment they start. Retries, reports, worktrees and the controls on the run pages work as they do for inbox prompts. A schedule holds one prompt, not a chain.

### JavaScript schedules

Set `recurring.scripts_enabled` in the configuration file or environment and restart. The Settings page shows the value but cannot change it. The script prints one date after `input.after`. That is the moment the previous run started, or the moment you enabled the schedule. After a skipped date it is the moment of the skip, or the end of the long run if that was earlier:

```js
// Wait 3 hours on Fridays and 90 minutes on other days.
const after = Date.parse(input.after)
const hours = new Date(after).getUTCDay() === 5 ? 3 : 1.5
print(new Date(after + hours * 3600000).toISOString())
```

Print a date with an offset, at least one second and at most 3650 days ahead. `input.timezone` holds the schedule's zone. Local `Date` methods use UTC, `Date.now()` returns `input.after`, and `Math.random()` returns 0, so the same input always gives the same date. Each script runs in its own process with a limit of 2 seconds, 64 MiB of memory and 1 KiB of output. It has no files, network, environment or modules. If it fails, only that schedule stops. Fix it, or select Recalculate.

## Command and template inputs

`claude-setup` reuses `claude.command`, `claude.extra_args` and `claude.model` for its merge session, with a setup note in place of `{night_note}`. `claude.settings_wanted` names a JSON file holding the Claude Code settings NightAgent wants; the default asks for `env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` (no autoupdater, telemetry or error reporting on an offline VM) and denies `Bash(git push:*)` to match `chains.never_push`. Remove the deny rule if you allow pushes. `claude.settings_prompt` is the merge instruction template; it receives `{target}`, `{current}` (your settings with secrets hidden) and `{wanted}`. See [Operations](OPERATIONS.md#merge-nightagents-claude-settings).

Each command YAML array entry is a distinct argument. `{prompt}`, `{night_note}`, and `{session_id}` are substituted inside argument strings. The resume command uses the continuation file as its prompt. A missing session triggers a fresh attempt if its diagnostic matches `budget.lost_session_pattern`.

The summarizer JSON schema uses `title`, `tldr`, `decisions` with `what` and `why`, `needs_attention`, `left_undone`, and `notes`. The Go HTML template receives run metadata, step state, a timeline, the validated summary, and report links. HTML is escaped by Go's template package. Template edits influence new or regenerated reports.

Short reports go directly to the final JSON prompt. Longer transcripts use the map and reduce templates. The renderer supplies the report layout and timeline, removes fenced patches from the model input, and links GitHub PRs mentioned in Claude’s final result. The report shows provider token counts and cost when available.

For an authorized OpenRouter test, use `VLLM_URL=https://openrouter.ai/api/v1` and an OpenRouter model ID. Set `report.reasoning_effort: none` if the model supports it and you want to reserve the output budget for the summary. The example leaves this setting empty for internal vLLM deployments.
