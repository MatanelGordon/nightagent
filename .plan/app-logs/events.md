# Every log event

Part of the [specification](spec.md). 71 events of NightAgent (sections 1 to 8) and 15 events for the lines of an agent's session (section 9). Places are given as file and function in the code after pull request 2 is merged (see Q1 in [plan.md](plan.md)), because line numbers move. Functions that the plan moves or adds (`serve`, `runNow` and `shutdown` in `service.go`, `trigger` in `engine.go`) are found there.

**How to read the tables**

- `run`, `step` and `schedule` are columns of their own and are not repeated under Fields.
- Every `warn` and `error` of sections 1 to 8 also has `err`: the full error text, at most 2,000 characters. Where no error value exists, the table gives the text.
- Names of fields end in their unit: `_ms`, `_s`, `_at` (RFC 3339), `_bytes`. Others are counts, names or words.
- A field with `?` is optional: it is left out when it does not apply. All others are always there.
- "folds" means: the same record again within ten minutes is counted, not written (section 6.4 of the specification).
- The hint is what the details on the Logs page show under "What to do".

## 1. Service

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `service.started` | info | NightAgent is ready. The message keeps today's words "NightAgent … listening on …" | service.go, `serve` after the port is open and before the engine's loop starts; `runNow` after the lock is held | `version`, `mode` (serve, run-now), `address`, `previous_stop` (clean, failed, unclean, none), `runs` |
| `service.stopped` | info | NightAgent ended in an orderly way. Last record of a clean stop | service.go, `shutdown`, after the workers have ended and the folded records are written | `mode`, `reason` (signal, finished), `uptime_s` |
| `service.failed` | error | NightAgent could not start, or ended because of an error. Then it is the last record instead of `service.stopped`. Before the lock is held it goes to the journal only | service.go, `shutdown`, when an error ended the service, and `serve` and `runNow`, when there is no engine yet; engine.go, `newEngine`, when the runs cannot be recovered | `phase` (start, running) |
| `server.problem` | error, folds | The web server had an internal error, for example a crash in a request | service.go, `http.Server.ErrorLog`; `srv.Shutdown` if it is not a timeout | none besides `err` |
| `request.failed` | error, folds | A request of the browser failed because of NightAgent or the share, not because of its input | server.go, pages.go and recurring_api.go: every 5xx answer without a more exact event, and every file error other than "does not exist", also where the browser gets 404 or an empty view | `method`, `path`, `status` |
| `request.handled` | debug | A request was answered. Not for status polling (also the polls of the Prompts and Schedules pages: `api/prompts`, `api/schedules`, a schedule's status and runs), log reads, live views and static files | server.go, `handler` | `method`, `path`, `status`, `duration_ms` |
| `login.refused` | warn, folds | Someone sent a wrong name or password. `err` is "wrong name or password" | server.go, `handler`, only when credentials were sent | `address` (without the port, or nothing would fold) |
| `settings.changed` | info | Settings were saved | server.go, `api`, `PUT settings`, when something changed | `changes` (list of `key`, `from`, `to`; secret values as `[hidden]`), `restart_required` |

| Hint for | Text |
|---|---|
| `service.failed` | Read the error. Under systemd, NightAgent tries to start again every 5 seconds. |
| `server.problem` | This is a bug in NightAgent. Download this range and report it. |
| `request.failed` | Check the free space and the permissions of the share. |
| `login.refused` | If this was not you, check who can reach NightAgent. |

## 2. Runs

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `run.started` | info | **A run was triggered** and its prompts are archived | engine.go, `createRun` (new argument `trigger`) | `trigger` (schedule, manual, recurring), `steps`, `chains`, `stop_at?`, `cutoff_at?` |
| `run.nothing_to_start` | info | A start came due or was asked for, and the inbox had no prompt to run | engine.go, `trigger`, which the nightly start, `POST runs` and `runNow` call | `trigger` |
| `run.not_started` | warn | A run was triggered and could not start | the same, and recurring_dispatch.go, `startRun` (together with `schedule.suspended`) | `trigger`, `reason` (run_active, invalid_prompt, error), `file?`, `leftover?` (folders of the failed start that could not be removed) |
| `run.finished` | info | Every step has ended | engine.go, `dispatch` | `done`, `failed`, `skipped`, `canceled`, `not_started`, `duration_s` |
| `run.paused` | info | The operator paused the run | engine.go, `control` | none |
| `run.resumed` | info | The operator resumed the run | engine.go, `control` | none |
| `run.recovered` | warn | After a restart, work that was going on is queued again. `err` is "the service stopped during the run" | engine.go, `recover`, once per run | `steps?` (names), `reports?` (names) |
| `run.state_failed` | error, folds | The state of a run could not be saved. NightAgent starts no more work until it is restarted | engine.go, `persist` | `file` |
| `run.overview_failed` | warn, folds | The overview page of a run could not be made or written | report.go, `updateIndex` | `file` |

| Hint for | Text |
|---|---|
| `run.not_started`, run_active | Wait for the active run or cancel it, then start again. |
| `run.not_started`, invalid_prompt | Fix the prompt that the error names. |
| `run.not_started`, error | Read the error. Check the free space and the permissions of the share. |
| `run.recovered` | Nothing to do. The steps continue their sessions. |
| `run.state_failed` | Free space on the share, then restart NightAgent. |
| `run.overview_failed` | Reports and answers are not affected. Check the share. |

## 3. Steps

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `step.started` | info | **An attempt at a prompt began** | runner.go, `launch` | `chain`, `attempt`, `harness`, `model?`, `resuming`, `note?` (why a new session was needed) |
| `step.done` | info | The step finished and its answer is saved | runner.go, `complete` | `duration_s`, `attempts`, `waits`, `commits?`, `files_changed?`, `answer_bytes` |
| `step.waiting` | warn | A usage limit was hit. The step waits and tries again | runner.go, `complete` | `exit_code?`, `waits`, `retry_at` |
| `step.retrying` | warn | An attempt failed and another one follows | runner.go, `complete` | `phase` (prepare, run), `git?` (the Git command that failed), `exit_code?`, `failures`, `max_retries`, `retry_at`, `last_lines?` |
| `step.failed` | error | The step ended with an error and is not tried again | runner.go, `complete`; engine.go, `dispatch` | `cause` (attempt, stop_time, cutoff, result_not_saved), `phase?` (prepare, run, save), `git?`, `exit_code?`, `attempts`, `waits`, `duration_s`, `answer_saved`, `last_lines?` (at most 8 lines of 300 characters) |
| `step.skipped` | info | An earlier step of the chain failed or was canceled | engine.go, `dispatch` | `chain`, `because` (that step) |
| `step.not_started` | warn | The stop time came before the first attempt. `err` is "stop time reached" | engine.go, `dispatch` | `chain`, `stop_at` |
| `step.canceled` | info | The operator canceled the step | engine.go, `control` | `was` (its state before) |
| `step.requeued` | info | The operator asked for a retry or a rerun. One record per step that runs again | engine.go, `control` | `action` (retry, rerun), `leftover?` (old files that could not be removed) |
| `step.interrupted` | warn | NightAgent was stopped while the step ran. It runs again after the start | runner.go, `complete` | `attempt` |
| `step.session_lost` | warn | The saved session is gone, so the step starts over | runner.go, `launch` | `harness` |
| `step.diff_failed` | warn | The commits or the diff could not be read or saved. The answer is not affected | runner.go, `launch`: the Git calls whose errors are dropped today, and the saving of the patch | `command` |
| `step.log_failed` | warn | Output lines could not be written. Once per attempt, at its end | steplog.go | `file`, `lost_lines` |
| `step.log_full` | warn | The step's log reached its limit for this attempt. `err` is "limit of 200 MB reached" | steplog.go | `limit_mb` |

- `phase` is `prepare` for everything before the harness runs (log file, prompt, worktree, command, a program that cannot be started), `run` for the harness itself, `save` for the answer. It is left out when the reason is the time (`stop_time`, `cutoff`). `execute` has to say in its `outcome` whether the program ever ran; today that cannot be told apart.
- `err` holds the harness's own reason when it gave one (`reason` of the `outcome`), never its answer.
- `last_lines` are the lines that `appendDiagnostic` keeps. It cuts them today before anything could hide a secret, so they are cleaned first. The patterns for usage limits see the same text as before.
- `complete` saves the answer before it changes the state, so a step is never logged as done and then as failed.

| Hint for | Text |
|---|---|
| `step.waiting`, `step.retrying` | Nothing to do. It tries again at the time shown. |
| `step.failed`, attempt | Read the last lines, then look at the failed commands of this step. |
| `step.failed`, stop_time | Give the run more time on the Schedule tab, then rerun the step. |
| `step.failed`, cutoff | The usage limit did not end before the cutoff. Rerun the step later. |
| `step.failed`, result_not_saved | Free space on the share, then rerun the step. |
| `step.not_started` | Start earlier, or allow more chains at once. |
| `step.interrupted` | Nothing to do. The step continues after the start. |
| `step.session_lost` | Nothing to do. What the earlier session had in mind is gone, its files are still there. |
| `step.diff_failed` | Look at the branch with Git. |
| `step.log_failed` | Check the share. The session on the step page is incomplete. |
| `step.log_full` | Raise the limit on the Logs tab if you need the rest. |

## 4. Worktrees and Git

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `worktree.created` | info | A chain got its own worktree and branch | runner.go, `prepareWorktree`, only when one was added | `chain`, `repo`, `branch`, `path` |
| `worktree.cleaned` | info | Old worktrees were removed, one record per clean-up | runner.go, `cleanup` | `removed` |
| `worktree.kept` | warn | Old worktrees could not be removed, one record per clean-up. `err` is the first error | runner.go, `cleanup` | `count`, `kept` (list of `path`, `git`, `err`; at most 20) |
| `git.command` | debug | A Git command ran | runner.go, `git` | `command` (first word), `duration_ms`, `ok` |

A worktree that cannot be made ends the attempt, so it appears as `step.retrying` or `step.failed` with `phase` `prepare` and Git's message. `prepareWorktree` returns an error when it cannot read its metadata, which it ignores today. So every Git error is in the log at the normal level: `select * from logs where event in ('step.diff_failed', 'worktree.kept') or data ->> 'git' is not null`. Hint for `worktree.kept`: "They usually hold uncommitted changes. Look at them, then remove them with Git."

## 5. Prompts

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `prompt.saved` | info | A prompt was created, changed or renamed in the app | server.go, `promptAPI` | `file`, `was?` (old name), `created`, `bytes` |
| `prompt.deleted` | info | A prompt was deleted in the app | server.go, `promptAPI` | `file` |
| `prompt.reordered` | info | Two prompts changed places | server.go, `prompts/reorder` | `first`, `second` |
| `prompt.save_failed` | error | A prompt could not be written, renamed or removed | server.go, `promptAPI`, `swapPrompts` including a failed way back. Not for wrong input | `file`, `action` (save, rename, delete, reorder) |
| `prompt.kept` | warn | A started prompt stayed in the inbox, so it will run again next time | engine.go, `snapshotInbox` | `file`, `why` (changed, unreadable, not_removed) |

Hints: `prompt.save_failed` "Check the permissions and free space of the inbox folder." `prompt.kept` "If it should not run again, remove it from the inbox."

## 6. Reports and the model

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `report.ready` | info | A report was written | report.go, `launchReport` | `duration_s`, `calls`, `prompt_tokens?`, `completion_tokens?`, `model`, `estimated_tokens` (the server has no `/tokenize`) |
| `report.failed` | warn, folds | A report failed and is tried again later | report.go, `launchReport` | `retry_at`, `calls`, `status?` |
| `report.incomplete` | warn | A report was written, but not from everything. `err` says what is missing. Comes together with `report.ready` | report.go, `makeReport`, `summarize` | `missing` (list of: answer, session, session_cut, session_removed, summary); `session` also when it could be read only in part |
| `report.requeued` | info | The operator asked for a new report | engine.go, `control`, action `report` | none |
| `model.called` | debug | One call to the model server | report.go, `request` | `endpoint`, `status?`, `duration_ms`, `prompt_tokens?`, `completion_tokens?`, `purpose` (report, chat, test) |
| `model.test_passed` | info | The connection test of the model worked | server.go, `POST test/vllm` | `model`, `duration_ms` |
| `model.test_failed` | warn | The connection test of the model failed | same | `model`, `status?`, `duration_ms` |
| `harness.test_passed` | info | The test of the harness worked | server.go, `POST test/harness` | `harness`, `duration_ms` |
| `harness.test_failed` | warn | The test of the harness failed | same; `testHarness` has to return the whole `outcome` | `harness`, `exit_code?`, `last_lines?`, `duration_ms` |
| `chat.answered` | info | A question about the logs was answered. Never the question itself | logschat.go | `calls`, `prompt_tokens`, `completion_tokens`, `duration_ms` |
| `chat.failed` | warn | A model call of the chat failed | logschat.go | `status?`, `kind` (action, notes, answer) |

`summary` in `missing` means that the model did not give the wanted form or did not shorten the text, so the report shows the plain text instead.

| Hint for | Text |
|---|---|
| `report.failed`, `model.test_failed`, `chat.failed` | Check address, token and model on the Report model tab with Test. |
| `report.incomplete` | Open the answer on the step page. Regenerate the report if the cause is gone. |
| `harness.test_failed` | Run the command as the service account on the VM. |

## 7. Schedules

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `schedule.triggered` | info | **A schedule starts its run**: the nightly one or a recurring prompt. Written before the run is made, so it has no `run`. One of `run.started`, `run.nothing_to_start` or `run.not_started` follows | engine.go, `dispatchInbox`; recurring_dispatch.go, `startRun` | `kind` (nightly, recurring), `due_at`, `late_s`, `revision?` |
| `schedule.waiting` | info | **A recurring prompt came due**, but another run is working. It starts after that. One record per date | recurring_dispatch.go, `dispatch`, when `slotOwner` is not empty | `due_at`, `active_run` |
| `schedule.missed` | warn | NightAgent was not running when the nightly run was due, so that night was left out. `err` is "NightAgent was not running at 17:00" | engine.go, `noteMissedNight`, once at start: a nightly date lies between the last record of the log and now. With several, only the newest | `due_at`, `last_record_at` |
| `schedule.skipped` | info | A date passed while the previous run of the same schedule was still working | recurring_dispatch.go, `skipOverlaps` | `due_at`, `previous_run` |
| `schedule.evaluated` | info | **An eval happened**: the script of a schedule ran and gave its next date | recurring_dispatch.go, `finishCalculation`; recurring_api.go, `save`, when `firstDate` ran the script; only for type `script`. Not when the script was only checked for mistakes | `for` (next_run, save), `next_at`, `duration_ms`, `revision`, `used` (false: the schedule was changed meanwhile, so the date is not used) |
| `schedule.eval_failed` | error | The next date could not be worked out | the same two places, all types | `for`, `effect` (blocked: the schedule does not run until it is changed or calculated again; save_refused: the old version stays in use), `code` (script_timeout, script_limit, script_error, script_syntax, script_output, no_occurrence, runtime_unavailable, calculation_failed), `type`, `revision`, `duration_ms?` |
| `schedule.changed` | info | A new version of a schedule is in use, from the app or the folder, or it is calculated again | recurring_dispatch.go, `accept`, only when the revision differs from the last accepted one; recurring_api.go, `handleRecalculate` | `change` (added, edited, enabled, disabled, removed, recalculated), `revision`, `type` |
| `schedule.invalid` | warn | A schedule in the folder cannot be used | recurring_dispatch.go, `accept` and `scan`, only when the problem is new | `code`, `file?` |
| `schedule.save_failed` | error | A schedule could not be saved | recurring_api.go, `storageError` | none besides `err` |
| `schedule.save_unfinished` | warn | An interrupted save could not be finished or cleaned up | recurring_files.go, `recoverTransactions`, `publishDefinition` | `folder` |
| `schedule.state_repaired` | warn | After a crash, the saved state of a schedule did not know its last run and was corrected. `err` is "the state was older than the last run" | recurring_dispatch.go, `reconcileRuns` | `last_run` |
| `schedule.state_damaged` | error | The saved state of a schedule cannot be read, so it does not run | recurring_dispatch.go, `newRecurring` | `file` |
| `schedule.state_failed` | error, folds | NightAgent could not read or write when the nightly run was last started | engine.go, `dispatchInbox` | `file` |
| `schedule.suspended` | error | No recurring prompt starts until the folder or its state works again | recurring_dispatch.go, `suspend`, only when it was working before | `reason` (folder, state, run) |
| `schedule.resumed` | info | Recurring prompts start again | recurring_dispatch.go, `scan`, at its end and only if nothing suspended them again. `scan` clears `outage` before it knows, so it must remember the earlier one | `suspended_s` |
| `schedule.unavailable` | error | Recurring prompts are off for this start of the service. The inbox works | service.go, where `startRecurring` fails | none besides `err` |

Dates that passed while a recurring prompt waited or NightAgent was off are covered by its one late run, as today, and are not listed. `late_s` shows it. Evals for a preview in the editor show their result on the page and are not logged. When the nightly marker cannot be written, `dispatchInbox` remembers the started night in memory. Today it would try again every 250 ms for a minute.

| Hint for | Text |
|---|---|
| `schedule.missed` | Start the run by hand if you still need it. Then look why NightAgent was off: the records before this one say how it stopped. |
| `schedule.eval_failed` | By `code`, the texts that the Schedules page shows. |
| `schedule.invalid` | Open the schedule and fix what the message names. |
| `schedule.save_failed` | Check the free space and permissions of the scheduled folder, then load the schedule again. |
| `schedule.save_unfinished` | Keep what you need from the folder it names, then remove that folder. |
| `schedule.state_repaired` | Nothing to do. The run is not repeated. |
| `schedule.state_damaged` | Restore or remove the file, then restart NightAgent. |
| `schedule.state_failed` | Check the free space and permissions of the results folder. The nightly run itself is not affected. |
| `schedule.suspended` | Check that the scheduled folder can be read and written. It goes on by itself. |
| `schedule.unavailable` | Read the error, then restart NightAgent. |

## 8. The log itself

| Event | Level | Means | Where | Fields |
|---|---|---|---|---|
| `log.removed` | info | Old log files or step logs were removed, one record per round and kind | eventlog.go, steplog.go | `kind` (records, sessions), `files`, `bytes`, `because` (age, size) |
| `log.remove_failed` | warn | Old files could not be removed, one record per round and kind. `err` is the first error | same | `kind`, `files`, `paths` (at most 5) |
| `log.write_failed` | error | The log cannot be written. Only in the journal and on the Logs page | eventlog.go, once until it works again | `file` |
| `log.write_resumed` | warn | The log can be written again. `err` is the earlier error | eventlog.go | `missed`, `since_at` |

Hints: `log.remove_failed` and `log.write_failed` "Check the free space and permissions of the log folder." `log.write_resumed` "The missing records are in the system journal."

## 9. Session rows

Made by the server from step logs when a range is loaded, never written to the application log. One row per message part. They need no hint and no `err`, so the tests A1 and A2 do not cover them; A9 does.

| Event | Level | Means | Text of the row (`message`) |
|---|---|---|---|
| `session.attempt` | info | NightAgent began an attempt | Attempt 2 began, continuing the session (or: with a new session) |
| `session.note` | info | Another line of NightAgent | the line after `[NightAgent]` |
| `session.started` | info | The harness opened or continued a session | Session opened with `<model>` |
| `session.said` | info | Text of the agent | the text |
| `session.tool_called` | info | The agent used a tool | `<tool>`: `<command, file or first argument>` |
| `session.tool_failed` | warn | A tool gave an error | `<tool>` failed (exit 1): `<its command>` |
| `session.tool_result` | debug | A tool gave a result | `<tool>`: `<first line of the result>` |
| `session.thought` | debug | Reasoning text | the text |
| `session.compacted` | info | The harness shortened its context | The harness shortened its context |
| `session.problem` | warn | The harness reported a problem and went on | its message |
| `session.finished` | info | The harness ended its turn | Finished after `<turns>` turns, `<duration>` |
| `session.failed` | error | The harness ended its turn with an error | Failed: `<the reason>` |
| `session.stderr` | warn | A line on standard error | the line after `[stderr]` |
| `session.output` | info | Plain text of a harness that writes no JSON | the line |
| `session.other` | debug | Any other line | its `type` and `subtype` |

Which line of each harness gives which row:

| Event | Claude Code | Codex | Copilot | Pi |
|---|---|---|---|---|
| `session.started` | `system`, `init` | `thread.started` | `session.start`, `session.resume` | `session` |
| `session.said` | `assistant`, part `text` | `item.completed`, `agent_message` | `assistant.message`, `content` | `message_end` of the assistant, text part |
| `session.tool_called` | part `tool_use` | `item.started` of `command_execution`, `file_change`, `mcp_tool_call`, `web_search` | `toolRequests` of `assistant.message` | `message_end` of the assistant, tool call part |
| `session.tool_failed` | `tool_result` with `is_error` | `item.completed` of the same, exit code not 0 or status `failed` | a tool result that failed | a tool result with an error |
| `session.tool_result` | `tool_result` | `item.completed` of the same | a tool result | a tool result |
| `session.thought` | part `thinking` | `item.completed`, `reasoning` | `reasoningText` of `assistant.message` | thinking part |
| `session.compacted` | `system`, `compact_boundary` | none known | from a sample | from a sample |
| `session.problem` | `rate_limit_event` whose status is not `allowed` | `error`, and an item of type `error` | `session.error` | a reply with `stopReason` `error` |
| `session.finished` | `result` | `turn.completed` | `result`, exit code 0 | `agent_end` after a good reply |
| `session.failed` | `result` with an error | `turn.failed` | `result`, another code | `agent_end` after a reply with an error, unless the next line is `auto_retry_start` |

- **Fields**, as far as the line has them: `attempt`, `call` (the tool's call id), `tool`, `input` (cut), `output` (the end of a failed result, cut), `exit_code`, `duration_ms`, `turns`, `prompt_tokens`, `completion_tokens`, `cost_usd`, `model`. `attempt` is on every row and counts the lines `[NightAgent] attempt at`.
- A result whose call was never seen also gives the `session.tool_called` row before it.
- Pi's `message_update` lines repeat a text letter by letter and give no rows.
- A failed harness must be the same as in NightAgent's own decision: the reason in `session.failed` comes from a `harnessOutput` that gets each line of the attempt, as in `execute`, not from a second reading. A single line is not enough: Copilot's last line has only an exit code, and the reason came earlier.
- The recognised shapes live in one table in `logsdigest.go`. The samples in `testdata/harness` have no tool calls yet. The worker `page-samples` records them with the project's own stand-in for the model servers (see [plan.md](plan.md)), and the Copilot and Pi cells for tools are then corrected to what they show. A shape that is not known becomes `session.other`, never an error.

## 10. Errors that are silent today

| Place | Today | Becomes |
|---|---|---|
| runner.go, `launch`: `rev-parse`, `log`, `diff` | dropped | `step.diff_failed` |
| runner.go, `launch`: `write` to the step log | dropped | `step.log_failed` |
| runner.go, `prepareWorktree`: reading its metadata | dropped | the attempt fails with `phase` `prepare` |
| runner.go, `cleanup`: reading metadata, `worktree remove`, `os.Remove` | dropped | `worktree.kept` |
| engine.go, `control`: removing old results | dropped | `leftover` in `step.requeued`; "does not exist" is normal |
| engine.go, `createRun`: removing the folders of a failed start | dropped | `leftover` in `run.not_started` |
| engine.go, `snapshotInbox`: reading the prompt again before its removal | dropped | `prompt.kept`, `why` `unreadable` |
| engine.go, `dispatchInbox`: reading `.last-schedule` | dropped | `schedule.state_failed`; "does not exist" is normal |
| report.go, `updateIndex` | printed to standard error; a template error is dropped | `run.overview_failed` |
| report.go, `request`: text of an HTTP error | only the status is kept | status and the model server's message, in `err` |
| report.go, `launchReport` | only in the step's state | `report.failed` |
| report.go, `makeReport`: reading the answer and the session; `summarize`: giving up on the form | dropped | `report.incomplete` |
| recurring_dispatch.go, `reconcileRuns` | corrected without a word | `schedule.state_repaired` |
| server.go, `stream` | read errors are dropped | `request.failed`, once per open view. A log that does not exist yet is normal |
| server.go, `promptAPI` | only told to the browser | `prompt.save_failed`; a prompt that cannot be read: `request.failed` |
| pages.go, `serveFile`, `serveClaudePage`, `regularFile`, `resultHasPage` | any error becomes "not found" | `request.failed` unless the file does not exist; `resultHasPage` runs at start without a request, so there it is `run.overview_failed` with the answer as `file` |
| service.go, `srv.Shutdown` | dropped | `server.problem` if it is not a timeout |
| net/http | its own lines on standard error | `server.problem` |

**Deliberately not logged:**

- Answers with a 4xx status, because the operator made the mistake and sees the message on the page. At `debug` they are in `request.handled`. `run.not_started`, `login.refused` and a refused save of a script (`schedule.eval_failed`) are the exceptions, because they answer "why did nothing happen?".
- A schedule that changed between its scan and its start (`admit`). It is read again within seconds, and `schedule.changed` follows.
- A temporary file or folder that cannot be removed after something else failed or finished (`atomicAs`, `createRun`, `publishDefinition`, the folder of a script). What failed before has its own event.
- A browser that closes a connection, a missing optional file, and everything in terminal commands (Q6).

## 11. Rules for later features

1. An **area** is one part of the product and is the word before the dot. Reuse one, or add one to the list in `events.go`.
2. The name after the dot says what **happened**, in the past: `started`, `done`, `failed`, `skipped`, `changed`. Not `error` or `info`.
3. One event has one level and one meaning. A test that can pass or fail has two events.
4. A feature that runs by itself has at least: triggered, finished (with counts and duration), each way to fail, and skipped with the reason. This is what makes "why did nothing happen?" answerable.
5. Every `warn` and `error` of NightAgent has a hint that a person can act on, or that says there is nothing to do.
6. Something that is normal for some operators is `info`, so that **Problems** stays empty on a good morning.
7. Never rename an event or change its meaning, because queries use the names. Add a new one and mark the old one `retired`, which keeps it in the list for old files.
8. Expected volume: at most a few `info` records per run, step or schedule date. More than that is `debug`.

`docs/EVENTS.md` is written from the registry by a test with `-update` and compared by the normal test run, so this list cannot drift from the code.
