# Logs

NightAgent writes one record for every important moment of its work and for every error: a run started, a step failed and why, a report could not be made, a schedule was skipped. The records are lines of JSON in files on the share, so you can read them from any machine that sees the share, and the same records go to the system journal. [EVENTS.md](EVENTS.md) lists every event with its fields and what to do about it.

This page covers where the files are, how to find last night's problems in them, what NightAgent keeps out of them, and the settings.

## Where the files are

| What | Where | Kept |
| --- | --- | --- |
| NightAgent's own records | `share/logs/nightagent-<time>.jsonl`, in `folders.logs` | `logs.keep_days` (30) and `logs.total_mb` (200 MB) |
| What a harness printed in a step | `share/results/<run>/.state/<step>.log` | `logs.step_keep_days` (7) after the run, at most `logs.step_max_mb` (200 MB) per attempt |
| The time of each line of a step log | `<step>.times` beside the step log | The same as the step log |
| The same records as text | The system journal, `journalctl -u nightagent` | As your journal keeps it |

With the default installation the log folder is `/opt/nightagent/config/share/logs`. A relative `folders.logs` is inside the share. NightAgent makes the folder itself, with mode 750 and files with mode 640 that belong to the service account, so read them with `sudo` or as a member of its group. A log folder that is missing, full or read-only never stops the service: see [When the files cannot be written](#when-the-files-cannot-be-written).

The name of a file is the UTC time of its first record, such as `nightagent-20261218T170000.123Z.jsonl`, so the files sort by time. A file is never renamed.

Only the process that holds the lock of the results folder writes the files: the service, or `run-now` when no service runs. Commands that you type in a terminal, such as `doctor`, `validate` or `schedule`, print their result and write no records.

## A record

One JSON object per line:

```json
{"time":"2026-12-18T19:04:05.123Z","level":"error","event":"step.failed","run":"2026-12-18_1700","step":"02a-refactor.md","message":"02a-refactor failed after 4 attempts: the harness reported: tests failed","src":"runner_complete.go:87","data":{"cause":"attempt","phase":"run","exit_code":1,"attempts":4,"waits":0,"duration_s":5520,"answer_saved":true,"last_lines":["FAIL src/cart.test.js","Error: Cannot find module './legacy-cart'"],"err":"the harness reported: tests failed"}}
```

| Key | What it holds |
| --- | --- |
| `time` | UTC, in milliseconds. It never goes back from one record to the next, also over a restart: after the clock jumped back, the last time repeats. |
| `level` | `error`, `warn`, `info` or `debug`. Each event has one. |
| `event` | What happened, such as `step.failed`. [EVENTS.md](EVENTS.md) has them all. |
| `run`, `step`, `schedule` | What the record is about. Left out when they do not apply. |
| `message` | One sentence that says what happened, at most 300 characters. |
| `src` | The file and line of NightAgent that wrote it. |
| `data` | The fields of the event. Every `warn` and `error` has `err`, the full error text. A text is cut at 2,000 characters and then ends with `…`. |
| `repeats`, `since`, `until` | Only on a record that sums up repeats, see [Repeats](#repeats). |

| Level | Means | Example |
| --- | --- | --- |
| `error` | Something failed for good, or needs a person. | `step.failed` |
| `warn` | Something went wrong and NightAgent deals with it, or left something out. | `step.retrying` |
| `info` | An important moment of normal work. | `run.started` |
| `debug` | Detail for an investigation: every model call, Git command and request. Off by default. | `model.called` |

A night of ten steps writes about 45 records at `info`. `service.started`, `service.stopped` and `service.failed` are written at every level, because the next start reads how the last one ended from them.

## Find last night's problems

There is no page for the log yet, so use `grep`, or `jq` if the VM has it. Only the service account and its group can open the log folder, and your own shell cannot expand a `*` in it, so this function prints every record, oldest first, through `sudo`:

```sh
logs() { sudo sh -c 'cat /opt/nightagent/config/share/logs/nightagent-*.jsonl'; }
```

**Every error and warning of the last run:**

```sh
run=$(logs | grep '"event":"run.started"' | tail -n 1 | sed 's/.*"run":"\([^"]*\)".*/\1/')
echo "$run"
logs | grep "\"run\":\"$run\"" | grep -E '"level":"(error|warn)"'
```

**Every error and warning since a time**, in UTC, one line each:

```sh
logs | jq -r 'select(.time >= "2026-12-18T15:00" and (.level == "error" or .level == "warn")) | [.time, .level, .event, .step // "", .message] | @tsv'
```

**Why a step failed.** The record of `step.failed` has the cause, the exit code and the last lines that the harness printed:

```sh
logs | grep '"event":"step.failed"' | grep '"step":"02a-refactor.md"'
logs | jq 'select(.event == "step.failed") | {step, cause: .data.cause, err: .data.err, last_lines: .data.last_lines}'
```

The whole output of the step is in `share/results/<run>/.state/<step>.log`. Each attempt in it begins with a line `[NightAgent] attempt at`.

**How the last stops went.** `service.started` says how the stop before it went: `clean`, `failed` (it ended with `service.failed`), `unclean` (it was killed, or the machine stopped) or `none`:

```sh
logs | grep '"event":"service\.' | tail -n 6
```

**What happened how often:**

```sh
logs | jq -r '.event' | sort | uniq -c | sort -rn
```

Without `jq`, `python3 -m json.tool` makes one record readable: `logs | tail -n 1 | python3 -m json.tool`. If `folders.logs` or `folders.share` is set, change the path in the function.

## The system journal

Every record also goes to standard error as one readable line, which systemd keeps in its journal:

```text
ERROR step.failed run=2026-12-18_1700 step=02a-refactor.md 02a-refactor failed after 4 attempts: the harness reported: tests failed · cause=attempt phase=run exit_code=1 attempts=4 …
```

`service.started` keeps the words of earlier releases, `NightAgent <version> listening on <address>`. The journal gets the same levels as the files. Read it when the share is gone, for what happens before NightAgent holds the lock of the results folder, such as a second copy that finds the share taken, and to follow the service live:

```sh
sudo journalctl -u nightagent -f -o cat
```

## Rotation and removal

- A new file starts when the current one reaches `logs.file_mb`, and at midnight in `schedule.timezone`.
- At a start NightAgent continues the newest file if it is from today, below the limit and can be written. Otherwise it starts a new one. If a crash left half a line at the end, that half line is cut off first.
- Every ten seconds NightAgent looks whether its file is still there, and starts a new one if somebody removed it or the folder.
- Files older than `logs.keep_days` are removed, then the oldest until all together are below `logs.total_mb`. The time in the name counts, not the time of the file system. This runs at the start, once an hour, after each new file and after a save of the settings. The file in use and files with other names are never removed. One `log.removed` record says what went; a file that cannot be removed gives `log.remove_failed`.
- One attempt of a step stores at most `logs.step_max_mb` of output. The step goes on, and one last line in its log says that the limit was reached. The next attempt is stored again.
- The output of a step, its `.log` and `.times`, is removed `logs.step_keep_days` after its run ended, 7 days by default, but not while its report waits. The answer, the report and `run.json` stay, and `run.json` says when the output went. `0` keeps it for ever.

### When the files cannot be written

When the log folder is missing, full or read-only, the runs go on and the records go to the journal only. One `log.write_failed` record says why. NightAgent tries again every ten seconds, and once the files can be written, `log.write_resumed` says how many records are only in the journal.

## Repeats

Seven events can repeat many times for one cause: `report.failed`, `login.refused`, `request.failed`, `server.problem`, `run.state_failed`, `run.overview_failed` and `schedule.state_failed`. The first record is written at once. More of the same within ten minutes are counted instead: the same event, run, step, schedule, `err` and the fields that name the cause (`address`, `method`, `path`, `status`, `file`). After ten minutes, or when NightAgent stops, one more record follows with the latest fields, `repeats` and the times `since` and `until` of the first and last one counted. So the number of times is `1 + repeats`. Every other event is written each time.

## What is hidden, and what cannot be

Before a record is written, NightAgent replaces these with `[hidden]`:

- the values of `report.token` and `server.password`, from 4 characters;
- the values of environment variables whose names contain `token`, `secret`, `passw`, `credential`, `key`, `auth` or `cookie`, and of `env` in the service account's Claude settings, from 8 characters;
- text that looks like a key of Anthropic, OpenAI, GitHub, GitLab, AWS or Slack, `Bearer` tokens, `user:password@` in addresses, and private key blocks over all their lines.

A whole line is hidden before it is cut, so a secret across the cut is hidden too. After a secret is changed in Settings, the old and the new value are hidden until the next start.

Records never hold a prompt, an answer, a request body or a secret on purpose: they hold names, sizes, counts and times. The exception is what a program says about its own failure: the reason the harness, Git or the model server gave, and the last 8 lines of a failed attempt, 300 characters each. Without them an error explains nothing.

**Hiding cannot be complete.** An agent can print a secret in a form that nobody recognises, a value shorter than the limits above stays as it is, and a secret that was changed before the last start is known only by its form. Treat the log folder like the rest of the share. What NightAgent kept before is not hidden either: the step logs on disk, the answers, the step page and the text that reports send to the model hold whatever the harness printed.

## Settings

The tab **Logs** in Settings, or the section `logs` of the YAML file. [Configuration](CONFIG.md#logs) has the limits.

| Setting | Default | What it does |
| --- | --- | --- |
| `folders.logs` | `logs` | Where the files are. Takes effect at restart. |
| `logs.level` | `info` | How much is written: `error`, `warn`, `info` or `debug`. |
| `logs.file_mb` | `10` | A new file starts at this size, and every midnight. |
| `logs.keep_days` | `30` | Files older than this are removed. `0` removes them only by total size. |
| `logs.total_mb` | `200` | When all files together are larger, the oldest are removed. |
| `logs.step_max_mb` | `200` | The most output that one attempt of a step stores. `0` means no limit. |
| `logs.step_keep_days` | `7` | The output of a step is removed this many days after its run. `0` keeps it. |

Apart from the folder, a change applies at once: the level and the size from the next record, the removal settings from the removal that a save starts, and `step_max_mb` from the next attempt. One MB is 1,048,576 bytes.

Releases without the log, such as 0.1.1, refuse a settings file with a `logs` section or `folders.logs`, and saving from Settings writes both. Remove them before you go back to such a release. [Migration](MIGRATION.md) has the steps.
