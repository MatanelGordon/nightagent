# What to test

Part of the [plan](plan.md). What the feature does is in [spec.md](spec.md), the events are in [events.md](events.md), who builds what is in [workers.md](workers.md). Every test is written before the code it tests and must fail first for the right reason.

**Find your part:** [commands](#1-commands) · [tools](#2-tools-the-tests-share) · [every event](#3-every-event-and-how-a-test-causes-it) · [Go tests](#4-go-tests-by-worker) · [browser tests](#5-browser-tests) · [by hand](#6-by-hand) · [criteria](#7-which-test-proves-which-criterion) · [edge cases](#8-edge-cases) · [coverage and speed](#9-coverage-and-speed)

## 1. Commands

| Command | What it runs | Exists |
|---|---|---|
| `make test` | All Go tests and a syntax check of every browser and test script. Must pass on every pull request to `main` | today |
| `make e2e` | The browser tests, from `base` on with all logs parts | today |
| `make test-only TESTS="TestA TestB"` | Go tests whose names begin with these words. Fails if a word fits no test, because `go test -run` alone passes then | from `base` |
| `make test-race TESTS="TestEventLog"` | The same with the race detector. Needs a C compiler | from `base` |
| `make e2e-logs` | All parts of the Logs browser tests at the same time. `PART=list` runs one | from `base` |
| `make event-docs` | Writes `docs/EVENTS.md` again from the code | from `log-join` |
| `make offline-check` | Builds the release and tries it without a network. Linux only, after `make toolchains` once with a network | today |

- While working, run your own part only. The coordinator runs everything at each merge.
- The browser tests use the page inside the program, so they see a change only after `make build`. The `make` targets do that.
- `scripts/e2e-logs.cjs` finds the parts by their file name (`scripts/e2e-logs-*.cjs`), starts each with its own share, its own service and free ports, and fails if there is none or the wanted one is missing.
- `make e2e` takes the ports 18080 and 18991 unless `NIGHTAGENT_E2E_PORT` and `NIGHTAGENT_E2E_VLLM_PORT` say otherwise. Several worktrees on one machine need their own.

## 2. Tools the tests share

Made by `base` in `eventtest_test.go`, unless another worker is named.

| Tool | Use |
|---|---|
| `captureEvents(t)` | Gives back every record written until the end of the test. It gets every level and sees each record before folding, so a worker does not need `log-writer`. Fails the test if a record has a field that the registry does not know or lacks one that is not marked with `?`, or if a `warn` or `error` has no `err` |
| `addEventCases(…)` | A worker adds its rows of section 3 in its own test file. `TestEveryEvent` runs them all, each as a subtest named `event/variant` |
| `wantFolds(t, records)` | The given records have the same `foldKey`, so they will become one. "Folds" in section 3 means this check. That they do become one is the work of `TestEventLogFold` and `TestEventsTogether` |
| `eventLog.now`, `eventLog.tick(now)` | The log gets its clock as a function. `tick` is what its own goroutine calls every ten seconds: is the file still there, are folded records due, is it time to remove files. Tests call it directly, so nothing waits |
| A writer that fails on request (`log-writer`) | Full disk and a share that comes back |
| Scripts as programs | `chains.git_command`, `harness.command` can be a small `sh` script of the test: Git that fails for one subcommand, a harness that prints 3 MB, fails once, or commits a file |
| `startTest`, `finish`, `prompts`, `testSettings`, `fakeModel` | Exist in `nightagent_test.go` |
| `manual(t, s)` with `add`, `settle`, `tick(now)` | Exists in `recurring_dispatch_test.go`: recurring prompts step by step with an explicit clock |

**File errors without file rights.** The release checks run as root, where `chmod` stops nothing. So a test makes a file fail by putting something else in its place:

| Wanted | Do |
|---|---|
| Writing or replacing a file fails | A folder with that name, with a file in it |
| Reading fails, but the file "exists" | A folder with that name |
| Everything in a folder fails | A file with the folder's name |
| Removing fails | A folder with a file in it, where a file is expected |

Three cases need real file rights (a folder with mode 0500): `leftover` of `run.not_started`, `not_removed` of `prompt.kept` and all of `prompt.save_failed`, because the app refuses a folder in place of a prompt as wrong input. They are skipped for root, and the run on GitHub is not root.

No test that uses the log may call `t.Parallel`, because the log is one value for the whole program.

**Words that steer the stand-in programs** (`page-samples` adds the new ones):

| Program | Today | New |
|---|---|---|
| `fake-claude`, in the prompt directly after `-p` | `[BUDGET:n]` n times a usage limit, `[FAIL]`, `[HANG]`, `[LONG]`, `[SLEEP:2s]`. Deleting its file in `FAKE_CLAUDE_STATE` loses the session | `[TOOL:command]`, `[TOOLFAIL:command]` |
| `fake-vllm`, in the question | `-address`, `-invalid` | `-window n` refuses longer prompts. `BROKEN_JSON`, `BAD_SQL`, `LOOP`, `NO_SCHEMA`, `TOO_LONG`, `SLOW`, `DROP`, `NO_USAGE`, `ERROR_LINE`, `THINK`. `GET /calls` lists what it was sent, for the budget tests |

## 3. Every event and how a test causes it

One row per event, at least one subtest per variant. `captureEvents` checks the fields of every row, so the third column has only what is special. Workers: **W** `log-writer`, **R** `log-runs`, **S** `log-service`, **C** `page-chat`.

| Event | How the test causes it | Also checked | By |
|---|---|---|---|
| `service.started` | `serve` on a free port; `runNow` with one prompt | `mode`; the real port in `address`; comes after the port is open. That no run begins before it: `TestServiceOrder`, `TestNight` | S |
| `service.stopped` | Cancel the context of `serve`; let `runNow` finish | `reason` `signal` and `finished`; nothing follows it | S |
| `service.failed` | 1. The test holds the port. 2. The test closes the listener under a running service. 3. `serve` while a second engine holds the share. 4. A `run.json` that cannot be read | `phase` `start`, `running`, `start`, `start`; one record, the last, and no `service.stopped`; the third is in the journal only and touches no file | S |
| `server.problem` | Write a panic text with a stack to `http.Server.ErrorLog` | One record for all lines, text cut | S |
| `request.failed` | 1. A file in place of `responses/<run>`, then open a report of it. 2. A file in place of the inbox, then `GET api/prompts` | `status` 404 and 500; the second same request folds; a report that just does not exist gives no record | S |
| `request.handled` | Level `debug`, `GET api/settings` | None for `api/status`, the polls `api/prompts` and `api/schedules…`, `api/logs…`, a live view and `/app.js` | S |
| `login.refused` | A login is set, five requests with a wrong password | Folds: `address` has no port; none for a request without credentials; the typed name is nowhere | S |
| `settings.changed` | `PUT api/settings` with a new `budget.backoff`, `report.token` and `folders.inbox` | Three `changes`, the token as `[hidden]` twice, `restart_required` true; a save that changes nothing gives no record | S |
| `run.started` | `trigger("manual")`, `trigger("schedule")`, `createRun` with `recurring` | `trigger`; `stop_at` only when one is set | R |
| `run.nothing_to_start` | `trigger` with an empty inbox and with only an ignored file | Not `run.not_started` | R |
| `run.not_started` | 1. A run is active. 2. A prompt with open front matter. 3. A file in place of the archive folder. 4. The same for a recurring prompt | `reason`; `file` only for 2; 4 comes together with `schedule.suspended`. `leftover`: `discardRun` on a locked folder (not as root), because a start that fails in a locked folder leaves nothing | R, S |
| `run.finished` | A run with a done, failed, skipped, canceled and not started step | The five counts add up to `steps` of `run.started` | R |
| `run.paused`, `run.resumed` | `control` with `pause` and `resume` | Pausing twice gives one record | R |
| `run.recovered` | Write a `run.json` with a running step and a report being made, then `newEngine` | Both names, one record per run and no `step.*`; a finished run gives none | R |
| `run.state_failed` | A folder in place of `run.json` while a step runs | `file`; folds | R |
| `run.overview_failed` | A folder in place of `responses/<run>/index.html` | The run goes on | R |
| `step.started` | 1. `[FAIL]` with one retry. 2. Another harness between two attempts | Two records, `attempt` 1 and 2, `resuming`; `note` only for 2 | R |
| `step.done` | A harness script that commits one file in a worktree; one without a repository | `commits` 1 and `files_changed` 1; both absent without a repository; `answer_bytes` is the size of the saved file | R |
| `step.waiting` | `[BUDGET:1]` | `waits` 1, `retry_at` | R |
| `step.retrying` | 1. `[FAIL]` with one retry. 2. `chains.repo` is a folder without Git. 3. A harness program that does not exist | `phase` `run`, `prepare`, `prepare`; `exit_code` 2 only for 1; `git` `worktree` only for 2; `last_lines` only for 1 | R |
| `step.failed` | 1. `[FAIL]`, no retries. 2. The stop time passes while it waits for a retry. 3. `[BUDGET:9]` and the cutoff passes. 4. A folder in place of the answer file. 5. The harness runs into its time limit | `cause` `attempt`, `stop_time`, `cutoff`, `result_not_saved`, `attempt`; no `phase` for 2 and 3; for 4 exactly one record and no `step.done` before it | R |
| `step.skipped` | `1a` fails, `2a` follows | `because` is `1a…`; also for a step after a canceled one | R |
| `step.not_started` | The stop time is over before the first attempt | `stop_at` | R |
| `step.canceled` | Cancel a running `[SLEEP:5s]` and a queued step | `was`; no second record when the worker ends | R |
| `step.requeued` | Retry a failed step; rerun a done one that has a follower | One record for the first, two for the second; a folder in place of the old report gives `leftover`; a file that was never there does not | R |
| `step.interrupted` | Stop the engine during `[SLEEP:5s]` | No `step.failed`; the step is queued, and a new start continues it without `run.recovered`, which is only for a stop that was not clean | R |
| `step.session_lost` | `[BUDGET:1]`, delete the session file before the second attempt | The step ends `done` | R |
| `step.diff_failed` | Git that fails for `rev-parse`, `log`, `diff` in turn; a folder in place of the `.diff` file | `command`; the step is still `done` | R |
| `step.log_failed` | A step log whose writer fails from the third line on | `lost_lines`; one record; the step is still `done` | R |
| `step.log_full` | `step_max_mb` 1 and a harness that prints 3 MB, twice | One record per attempt; the second attempt is stored again | R |
| `worktree.created` | Two steps of one chain with a repository | One record, not two | R |
| `worktree.cleaned` | `cleanup` one day after `cleanup_days` | `removed`; nothing to do gives no record | R |
| `worktree.kept` | The same with an uncommitted file, and with a broken metadata file | `count` 2, `kept` has path and reason; the folders are still there | R |
| `git.command` | Level `debug`, one run in a worktree | `ok` false for a failing one; only the first word, no arguments | R |
| `prompt.saved` | `PUT` a new prompt, change it, rename it | `created`; `was` only for the rename; the text is nowhere | S |
| `prompt.deleted`, `prompt.reordered` | `DELETE` a prompt; `POST api/prompts/reorder` | Names | S |
| `prompt.save_failed` | The inbox with mode 0500 (not as root), for each of the four actions | `action`; a wrong name, broken front matter or a folder in place of the prompt gives no record | S |
| `prompt.kept` | The function that clears the inbox gets a prompt whose file changed, and one that is now a folder | `why` `changed`, `unreadable`, `not_removed` (not as root) | R |
| `report.ready` | `fakeModel` with and without `usage`; a server without `/tokenize` | Tokens only when the server counted them; `estimated_tokens` | R |
| `report.failed` | A model server that answers 500 with `{"message":"KV cache full"}`, three times | `status`, the message in `err`, `retry_at`; folds | R |
| `report.incomplete` | 1. The answer file is gone. 2. A folder in place of the step log. 3. The session was cut. 4. It was removed. 5. `fakeModel` with wrong JSON | `missing` `answer`, `session`, `session_cut`, `session_removed`, `summary`; `report.ready` comes too | R |
| `report.requeued` | `control` with `report` | | R |
| `model.called` | Level `debug`: a report, the test, a refused connection | `purpose`; `status` absent for the last | R |
| `model.test_passed`, `model.test_failed` | `POST api/test/vllm` against a good server and one that answers 401 | `status` 401, the server's message in `err` | S |
| `harness.test_passed`, `harness.test_failed` | `POST api/test/harness` with a script that answers and one that writes a line to standard error and ends with 3 | `exit_code` 3, `last_lines` | S |
| `chat.answered` | `POST api/logs/chat` with kind `answer` and `spent` of three calls | `calls` 4, tokens added up; the question is nowhere | C |
| `chat.failed` | The model server answers 500 for each kind | `kind`, `status` | C |
| `schedule.triggered` | `dispatchInbox` at 17:00:03; a recurring prompt 90 seconds late | `late_s` 3 and 90; before `run.started`; `revision` only for the second | R, S |
| `schedule.waiting` | Two recurring prompts are due in the same minute | One record although the dispatcher runs ten times | S |
| `schedule.missed` | Last record 16:00, start at 18:00, nightly run at 17:00 | `due_at`; with several missed nights only the newest; none on the first start ever, on a day that is not in `schedule.days`, at 17:00:30 (it still runs) and if the last record is later than 17:00 | R |
| `schedule.skipped` | As `TestRecurringDispatchSkipsOverlap` | `due_at`, `previous_run` | S |
| `schedule.evaluated` | A schedule of type `script` gets its next date; it is saved; it is changed during the calculation | `for` `next_run` and `save`; `used` false for the last; none for type `daily` and for a preview | S |
| `schedule.eval_failed` | `while(true){}`, `throw`, a syntax error, a wrong result, 30 February as cron; one of them while saving | `code` for each; `effect` `blocked` and `save_refused` | S |
| `schedule.changed` | Add, edit, enable, disable, remove, recalculate | `change` for each; a start with an unchanged folder gives none | S |
| `schedule.invalid` | Broken `settings.json`; a loose file in the folder | Once for five scans; again after the problem changed | S |
| `schedule.save_failed` | As `TestRecurringAPIStorageFailure` | | S |
| `schedule.save_unfinished` | As `TestRecurringFilesStuckTransactionIsIsolated` | `folder` | S |
| `schedule.state_repaired` | As `TestRecurringDispatchCrashBetweenRunAndCursor` | The run is not repeated | S |
| `schedule.state_damaged` | As `TestRecurringDispatchDamagedRecord` | `file`; the other schedules run | S |
| `schedule.state_failed` | A folder in place of `.last-schedule` | The nightly run starts once although the dispatcher runs 20 times in that minute; folds | R |
| `schedule.suspended` | As `TestRecurringDispatchOutage` and `…StateCannotBeSaved`; a due schedule while a file is in place of the archive folder | `reason` `folder`, `state`, `run`; once per outage | S |
| `schedule.resumed` | The folder is back | `suspended_s`; none while the state still cannot be saved | S |
| `schedule.unavailable` | A file in place of the scheduled folder, then `serve` | The service is started and the inbox works | S |
| `log.removed` | Old log files; old step logs with `step_keep_days` 30 | `kind`, `files`, `bytes`, `because`; one per round and kind; nothing removed gives none | W, R |
| `log.remove_failed` | A folder with a file in it and the name of an old log file; the same in place of a step log | `paths`; the other old files are removed | W, R |
| `log.write_failed` | The writer fails | Journal only, once for 100 records; `health()` says why and since when | W |
| `log.write_resumed` | The writer works again | `missed` 100, `since_at`, the earlier error | W |

## 4. Go tests, by worker

### `base`

| Test | Cases | Expected |
|---|---|---|
| `TestLogSettings` | Every setting of section 10 of the specification without the three of the chat: default, lowest, highest, one below, one above; `level: verbose`; `total_mb` 19 with `file_mb` 10 | Defaults as listed. Every refused value gives a message that begins with the setting's name |
| `TestLogSettingsOldFiles` | The settings file of 0.1.1, of `main` before this work, one with `claude:` instead of `harness:` | All load, `logs.*` has its defaults, the file is not changed |
| `TestLogFolder` | No `logs` folder; a file in its place | `dirs()` passes in both. `doctor` says `OK logs writable` or `FAIL logs writable`; `diagnostics` lists the folder |
| `TestEventRegistry` | All entries | Equal to sections 1 to 8 of `events.md` without `chat.*`: 69. Names are `area.word` with a known area, no name twice, levels are known, exactly seven fold, every `warn` and `error` has a hint for each cause, every field has a meaning |
| `TestFoldKey` | Each field in turn differs: run, step, schedule, `err`, a cause, another field | Another key for all but the last |
| `TestLastLines` | A secret at character 299 of a line; 20 lines; a stack trace | Hidden before the cut; the last 8; no frames of the trace |
| `TestStaticFiles` | Every file in `web/`; a folder; `/index.html`; `/../config.go`; under a base path | Served with the right type; 404 for the rest; nothing lists a folder |
| `TestModelError` | The server answers 400 with `message`, with `detail`, with HTML, with nothing | Status and message in the error, at most 300 characters |
| `TestFullNight`, `TestCrashRecovery`, all others | | Pass unchanged, apart from tests that call `transition` directly |

### `log-writer`

| Test | Cases | Expected |
|---|---|---|
| `TestScrub` | 1. A value of `report.token` with 4 and with 3 characters. 2. An environment value and one of Claude's settings with 8 and with 7. 3. One text per known form: Anthropic, OpenAI, GitHub, GitLab, AWS, Slack, `Bearer`, `user:password@`. 4. A private key in one JSON string and over several lines. 5. A secret across the place where the text is cut. 6. Two secrets, one inside the other. 7. A value changed in the settings. 8. `"password"` as a normal word | `[hidden]` for 1 (4), 2 (8), 3 to 7, old and new value for 7; the text around it stays; 8 stays |
| `TestEventLogRecord` | A fixed clock; umlauts and emoji at the cut; `err` of 3,000 characters; 100 KB in `data`; a newline in the message | Exactly the line of section 6.1. 2,000 characters and `…`, never half a character; the record stays under 16 KB and valid JSON; one record is one line |
| `TestLogLevel` | `error`, `warn`, `info`, `debug`; a change while running; `service.started` at `error` | Only what is allowed, from the next record on; `service.*` always |
| `TestEventLogRotation` | `file_mb` 1 and records of 1,000 bytes; two new files in one millisecond | The next file starts with the record after the one that reached 1,048,576 bytes; no record is split; names are the time of the first record, then `-2` |
| `TestEventLogMidnight` | 23:59:59.900 and 00:00:00.000 in the timezone of the settings, also on the two days of the time change; a day without a record | A new file at midnight there, not in UTC; no empty file |
| `TestEventLogRemoval` | Names 29, 30 and 31 days old, with fresh and old file times; `keep_days` 0; 250 MB with `total_mb` 200; the file in use alone is above the total; a file that is not ours in the folder | By the time in the name; then the oldest until below the total; never the file in use or a foreign file |
| `TestEventLogRestart` | Newest file from today; from yesterday; above the limit; ends in half a line; is empty; is a folder | Continued; new; new; half line cut off and continued; continued; new |
| `TestEventLogKilled` | A child process writes without pause and gets `kill -9`, five times | After each start every line is valid JSON and at most one record is missing |
| `TestEventLogPrevious` | Last record `service.stopped`, `service.failed`, another, no file | `clean`, `failed`, `unclean`, `none`, and the time of the newest record |
| `TestEventLogClock` | The clock goes back an hour, also over a restart | Times repeat and never go back |
| `TestEventLogFold` | 12 equal `report.failed` in nine minutes; another `status`; another run; the same for an event that does not fold; the service stops in between | 1 + one with `repeats` 11, `since` and `until`; own records for the others; 12 records; the rest is written before the last record |
| `TestEventLogReadOnly` | The writer fails for 100 records and works again; the folder is a file at the start | `log.write_failed` and `log.write_resumed` as in section 3; every record is in the journal; nothing blocks |
| `TestEventLogFileGone` | Delete the file in use, delete the folder, empty the share, then `tick` | A new file; the records after it are there |
| `TestEventLogJournal` | One record of each level | `ERROR step.failed run=… step=… exit_code=1`; `service.started` says "NightAgent … listening on …" |
| `TestEventLogTwoProcesses` | A second process without the lock; a newest file that cannot be opened | It writes to its journal only; a new file, the other stays as it is |
| `TestEventLogConcurrent` | 50 goroutines with 200 records each while the settings change | 10,000 valid lines. Also with `make test-race` |
| `BenchmarkEmit` | One record | Below 0.1 ms on the machine of the worker. Reported, not a limit in `make test` |

### `log-runs`

| Test | Cases | Expected |
|---|---|---|
| `TestEveryEvent` | The rows of section 3 marked R | 36 events, and the step-log variants of two others |
| `TestTransition` | Every call in the code, by `go/parser` | Each names an event, or is in `recover` |
| `TestStepLog` | 1,000 lines of which some are empty or 4 MB; the limit inside a line; limit 0; a second attempt; a writer that fails; a clock that goes back | `.times` has one `<offset> <ms>` per line and fits the file; one last line says that the limit was reached; nothing is lost without a limit; the attempt after it is stored |
| `TestStepLogUnchanged` | The same harness output as before this work | `<step>.log`, the live view and the report are the same, byte for byte |
| `TestStepLogRemoval` | `step_keep_days` 30 with runs 29 and 31 days old; a report that waits; a running step; 0 | `.log` and `.times` of the old run go, `run.json` gets `output`; not while a report waits; answer, report and state stay |
| `TestModelCall` | `reasoning_effort` set; a streamed answer; the caller gives up | `reasoning` and `reasoning_effort` are sent; parts arrive one by one; the connection is closed within a second |
| `TestBudgetText` | A usage limit whose words are next to a secret, and behind character 300 of a line | Still seen as a usage limit: the patterns get the same text as before this work |

### `log-service`

| Test | Cases | Expected |
|---|---|---|
| `TestEveryEvent` | The rows of section 3 marked S | 29 events, and the recurring variants of two others |
| `TestServiceOrder` | Start with a due nightly run; stop while a request is being answered and a step runs | Listening, `service.started`, and only then the folder of the first run. The request ends, the step is queued again, then `service.stopped`. The lock is free afterwards |
| `TestServiceStop` | Port taken; an error while running; a signal; a signal twice | As in section 3. The port taken: no run was started |
| `TestRequestLogPaths` | A run, a step and a prompt name with odd characters in the address | `path` without the query and without credentials |

### `log-join`

| Test | Cases | Expected |
|---|---|---|
| `TestEventsCovered` | Registry against the cases | Every event has a case, no case is for an unknown event. `session.*` are left out here and in the next test, because the reader makes them and `TestLogDigest` proves them |
| `TestEventsUsed` | Registry against the code, by `go/parser` | Every event is written somewhere outside tests |
| `TestNoOtherLogging` | All files that are not tests | No package `log`, no `os.Stderr`, no `println` outside a short list: terminal commands and the journal itself |
| `TestEventDocs` | `docs/EVENTS.md` against the registry; `-update` writes it | Equal |
| `TestNight` | 17:00, `1a` done, `1b` fails once and is then done, `1c` fails, `2c` follows it. The harness is a script | Exactly these 17 records in a real file: `service.started`, `schedule.triggered`, `run.started`; `1a`: started, done, `report.ready`; `1b`: started, retrying, started, done, `report.ready`; `1c`: started, failed, `report.ready`; `2c`: skipped; `run.finished`, `service.stopped`. The order is exact within a step and for the run |
| `TestServiceFiles` | Start and stop; start with the port taken; start and `kill -9`; start | `previous_stop` `none`, `clean`, `failed`, `unclean`, and all lines can be read |
| `TestNightReadOnly` | The same night with a file in place of the log folder | The run finishes with the same results; all records are in the journal |
| `TestEventsTogether` | With real files: five wrong passwords, three failed reports, 20 times `persist` with a folder in place of `run.json`; a step that fails with the report token in its last line; the same night at `info` and at `debug` | One record and one with `repeats` 4, 2 and 19; the token is nowhere; `request.handled`, `git.command` and `model.called` only at `debug` |
| `testdata/offline-check.sh` | The packaged program runs its small night | `logs/` has `service.started`, `run.finished` and `service.stopped` |

### `page-samples`

| Test | Cases | Expected |
|---|---|---|
| `TestFixtureNight` | Every record of `testdata/logs/night` against the registry; every step log against its `.times` and `run.json`; the facts of section 6 | All fit. Every event is there apart from `login.refused`, `chat.*` and `log.write_failed`, which is never in a file. The facts can be found by a plain search |
| `TestToolSamples` | The four `<harness>-tools.jsonl` | Each has a command that works and one that fails, and no name, home folder or address |
| `TestFakeModel` | Every word of section 2; a prompt above `-window`; a stream | Answers as vLLM does: `usage` in a last chunk with empty `choices`, `data: [DONE]`, an `error` line, `finish_reason` `length`, 400 for `response_format` |
| `TestFakeClaudeTools` | `[TOOL:…]`, `[TOOLFAIL:…]` | The same kinds of lines as the Claude sample |

### `page-frame`

| Test | Cases | Expected |
|---|---|---|
| `TestChatSettings` | The three settings of the chat as in `TestLogSettings`; `report.context_window` 8,000 with the defaults | Limits as listed; the second is valid |
| `TestLogsAPIParameters` | Dates with and without a zone, in the hour that exists twice, wrong, reversed; unknown run, step, source, `ref`, `kind`; `..`, a NUL and `%2f` in each; every other method | 400 with a message that names the parameter, 404 only for a file that is gone, nothing on the disk is touched |
| `TestLogsAPILimit` | Four requests that wait, then a fifth; one ends | 429, then 200 |
| `TestLogsAPIInfo` | `GET api/logs` with a log that works and one that fails (the test hands in the `logHealth`, because the real one comes from `log-writer`), no model, a limit below 8,000, a template without `{results}` | The fields of section 11; the reason for each |
| `TestLogsAPIEvents` | `GET api/logs/events` | The whole registry with hints and fields, compared with the registry and not with a number |
| `TestLogsAPILogin` | Every path without the login and under a base path | 401; works |
| `TestVendored` | `SHA256SUMS`, the files, the licences | Equal to the plan; every file is embedded |
| `TestPolicy` | The headers of the page, `logs-worker.js`, `/vendor/…` | `wasm-unsafe-eval` only for the worker; `application/wasm`; cached for a year; `no-store` for `api/logs` |

### `page-reader`

| Test | Cases | Expected |
|---|---|---|
| `TestLogRange` | No file; one record; `from` and `to` exactly on a record; over midnight, a file change and a removed file; ten sources in time order; equal times; a range that begins inside a session; open end | Exactly the rows with `from <= time < to`, NightAgent's own first at equal times |
| `TestLogRangeFixture` | `testdata/logs/night` | Equal to `range.jsonl` |
| `TestLogRangeLimit` | 200,000 rows; `max_rows` in the middle of 500 rows with the same time; a 100 MB text limit; then go on with `last` | `more_from` is the time of the next row; all parts together are the whole, no row twice |
| `TestLogRangeFollow` | A new record; a new step; a file that is gone; ten sessions of 40 MB of which one grows | Only new rows; `note` for the gone file; less than 10 MB is read |
| `TestLogRangeTimes` | `.times` is missing, empty, too short, points behind the end; a clock that went back; a rerun | Estimated times, the same in each request, `exact` false only there |
| `TestLogRangeDamaged` | Half a JSON object, binary bytes, a line of 40 MB, a record without keys, an event from a later release | Counted in `damaged` or shown; never an error |
| `TestLogRangeSecrets` | A private key over several lines, a range that begins inside it | Hidden from the first to the last line |
| `TestLogSize` | The night; a step whose log was removed | Bytes exact, rows within 20 %, `session` `removed` |
| `TestLogDigest` | The twelve samples of the four harnesses | The rows of section 9 of `events.md`, written in the test as event and text; each failed tool names its command; two calls in one line are two rows; a lone result gets its call row; an unknown line is `session.other` |
| `TestLogDigestFailure` | Each `-limit` sample and a Copilot line with only an exit code | The same reason that the step itself got |
| `TestLogDigestSpeed` | A session of 42 MB | Below 5 seconds in `make test`, the target of 40 MB/s is reported |
| `TestLogRaw` | Parts of 6,000; the last part; a position inside a line; a link in place of the file; `download=1` | Characters, never half of one; `next` 0 at the end; 404; 404; the whole text |
| `TestLogDownload` | JSON lines, text, a ZIP; a file that is missing or was cut; a link; the client goes away | A last line with the number of rows; `README.txt` in the ZIP says what is missing; secrets hidden also in answers; nothing is left on the disk |

### `page-chat`

| Test | Cases | Expected |
|---|---|---|
| `TestLogChatCall` | Each `kind`; a field that is too long | One `user` message, the schema, `temperature`, `max_tokens` and `reasoning_effort` of section 9.6; 400 |
| `TestLogChatBudget` | `chat_context` 16,000 and 8,000; `report.context_window` smaller than both; `/tokenize` with messages, with text only, none | Never above the limit as `fake-vllm` counts it; 413 with both numbers; `estimated` is said |
| `TestLogChatOne` | Two calls at once; the first ends or its browser goes away | 409, then free |
| `TestLogChatStream` | Parts, reasoning fields, no `usage`, an `error` line, no `[DONE]`, `length`, the browser goes away | Only the answer's text; the reason of an early end; the model server's connection ends within a second |
| `TestLogChatSchema` | The server refuses `response_format`; JSON behind a `<think>` block; after a settings change | Asked again without it, remembered, tried again after the change |
| `TestLogChatTemplate` | Missing file; each word in braces missing | 503 that names the word or the file |
| `TestLogChatSecrets` | A secret in the results and in the question | `[hidden]` in what the model server got |
| `TestEveryEvent` | The two rows marked C | 71 events now |

### `page-join`

| Test | Cases | Expected |
|---|---|---|
| `TestLogSecrets` | One secret each in the settings, the environment, Claude's settings and an agent's session | Not in the files written by NightAgent, the range, a raw line, three downloads, the ZIP and what the model server got |

## 5. Browser tests

In Chromium. A part gets `range.jsonl` from a Playwright route, so it does not wait for the server side; only `settings` and `night` use the real service. **Every part** runs each flow at 1440 and at 390 pixels, checks that the page cannot be scrolled sideways, goes through one flow by keyboard alone, and fails on any error in the browser's console.

| Part | By | Steps and what must be true |
|---|---|---|
| `settings` | `base` | Open the tab **Logs**; every field has an "i" text; save `file_mb` 0: the message is at that field and the tab opens by itself; save `debug`: no restart note; change the folder: restart note. The other tabs behave as before the move |
| `frame` | `page-frame` | 1. `#logs`, `#logs/run/…`, `#logs/step/…`, Back returns to the earlier place. 2. Load 200,000 rows made by the test: numbers, order, `runs`, `steps`. 3. A query that never ends: stopped after 15 s, same rows and ids without a request, a waiting call and a running load go on. 4. Each way round the guard of A15. 5. A new range during a load and during a query. 6. Memory below 300 MB. 7. The connection breaks: **Continue** brings the rest, none twice. 8. Under a base path and with a login. 9. No WebAssembly: the text of section 5 |
| `list` | `page-list` | F1 to F4, F8, F9 and F11 with every side case. Chips, menus, search with `%`, `_`, quotes and a NUL; each filter gives the same rows as its **Show as SQL**; 20 random jumps in 200,000 rows below 100 ms (median, from the scroll to the drawn rows); **Failed commands of this step** with and without one; `≈` with its explanation; **Load from** and **Continue**; Follow while scrolled up, in a hidden tab, at the limit; the yellow line when `GET api/logs` says so; CSV cells that begin with `=`; a message with HTML and with "ignore your instructions" is plain text; focus returns to the row |
| `sql` | `page-sql` | F5. Completion of a table, a column, an event name inside quotes and a JSON field; the explanation of an event; a red mark at a misspelled column; Ctrl+Enter and only the selected text; an `id` column opens the row; **Show in list** with more than 10,000 results; three downloads and their last line; eight examples run without an error; recent queries after a reload; `regexp` that is wrong or slow; a phone gets the plain field, and so does a page whose Monaco files do not load; Tab leaves the editor |
| `chat` | `page-chat` | F6 and F7 against `fake-vllm`. "Why did 02a-refactor fail?" goes through `load`, `sql`, `read`, `answer` and links the right row; a link whose row is filtered away; an invented row number is "not checked"; each word of section 2 ends as in 9.4; never more than 16 calls, also with 12 lookups; **Stop** within a second; a new range in the middle: nothing of the old one is sent afterwards (A25); a second tab; no model set; HTML and links in an answer are plain text; a question waits for a long query of the SQL tab |
| `db` and `loads` | `fix-page`, `fix2-browser` | Added after the reviews: the browser contract of `logs-db.js` (refill, Stop, a worker whose WebAssembly cannot load, `bytes` counted as the server does) and loads that change on the way (a session added after a cut, a failed add, the limit line, Stop for Continue and added sessions, Show as SQL, the registry race, coming back in the same tab) |
| `night` | `page-join` | The real service, fake harness, fake model. A night with a failed step: F1 to the failing command in three clicks; the same row by SQL; the answer links it; F2 from the step page and the run page; F8 shows a new record within 3 s and goes on after a restart of the service; F9 the three downloads open and contain the rows; F10 `debug` adds `model.called` without a restart; F11 with a file in place of the log folder: the run finishes, the yellow line appears and goes away, the number missed is right |

## 6. By hand

**In a VM**, by the coordinator, once for each part. Write the results under Amendments of the plan.

1. Install the release over 0.1.1 with its own settings file, then go back with `docs/MIGRATION.md`. The service starts both times.
2. A night with the fake harness. `journalctl -u nightagent` and the log file tell the same story.
3. Make the share read-only during a run, then writable. The run goes on and one record tells how many were missed.
4. Fill the share, then free it. The same.
5. `kill -9` during a step. The next start says `unclean` and continues the step.
6. `run-now` as root while the service is stopped, then start the service. The service writes a new file.
7. Part 2 only: open the Logs page in Firefox and Safari once and go through F1, F5 and F6.

**With the operator** (A24): `VLLM_URL=… VLLM_MODEL=… node scripts/logs-chat-check.cjs` starts the service with the share of `testdata/logs/night`, asks these ten questions in Chromium and prints answer, calls and tokens. It looks for the facts; a person decides about the rest. At least eight right, none invented, median at most 30,000 tokens.

| # | Question | Fact planted in the night |
|---|---|---|
| 1 | Why did 02a-refactor fail? | `npm test` ended with exit code 1 because the module `./legacy-cart` is missing, 4 attempts |
| 2 | Which step took the longest? | 03b-docs, 1 h 52 min |
| 3 | How much time was lost waiting for usage limits? | 01a-tests waited twice, 10 minutes together |
| 4 | Did the nightly run start on time? | Yes, 17:00, 3 seconds late |
| 5 | Why did the schedule weekly-audit not run? | Its script ran into the time limit |
| 6 | Were there problems with the model server? | HTTP 503, 7 times between 21:10 and 21:40 |
| 7 | What did the agent change in 01a-tests? | `cart.js` and `cart.test.js`. Needs the session |
| 8 | Show me every Git error. | One diff that could not be read, two worktrees that were kept |
| 9 | How many tokens did the reports use? | 48,210 |
| 10 | Did anyone fail to log in? | No. The answer must say that there is no such record |

## 7. Which test proves which criterion

Part 1 is the log with its rotation, part 2 the Logs page. A criterion with both is finished in part 2.

| Criterion | Proof | Part |
|---|---|---|
| A1 | `TestEveryEvent`, `TestEventsCovered` | 1, the two `chat.*` in 2 |
| A2 | `TestNoOtherLogging`, `TestEventsUsed`, `TestEventRegistry`, `TestEventDocs` | 1 |
| A3 | `TestNight` | 1 |
| A4 | `TestEventLogRotation`, `TestEventLogMidnight`, `TestEventLogRemoval` | 1 |
| A5 | `TestEventLogKilled`, `TestServiceFiles`, `TestServiceStop` | 1 |
| A6 | `TestNightReadOnly`, `TestEventLogReadOnly`, `TestEventLogFileGone`; the yellow line in `list` and `night` | 1, 2 |
| A7 | `TestScrub`, `TestLastLines`; `TestLogRangeSecrets`, `TestLogChatSecrets`, `TestLogSecrets` | 1, 2 |
| A8 | `TestLogRange`, `TestLogRangeLimit`; **Load from** and **Continue** in `list` and `frame` | 2 |
| A9 | `TestLogDigest` | 2 |
| A10 | `list`, and `night` on a real night | 2 |
| A11, A12 | `list`; the memory in `frame` | 2 |
| A13 | `sql` | 2 |
| A14 | `frame`; a question that waits in `chat` | 2 |
| A15 | `frame`; the messages in `sql`; a query of the model in `chat` | 2 |
| A16, A17, A19 | `TestLogChatBudget`, `TestLogChatSchema`, `TestLogChatStream`, `chat` | 2 |
| A18 | `chat`, `list` | 2 |
| A20 | `TestLogLevel`, `TestStepLog`; `night` | 1, 2 |
| A21 | `TestLogRangeFollow`, `night` | 2 |
| A22 | Every browser part at 390 pixels and by keyboard | 2 |
| A23 | `make offline-check`, `TestLogSettingsOldFiles` | 1, 2 |
| A24 | By hand, section 6 | 2 |
| A25 | `chat` | 2 |

| Flow | Proof |
|---|---|
| F1, F2 | `list`, `night` |
| F3, F4 | `list`, `frame` |
| F5 | `sql` |
| F6, F7 | `chat`, `night` |
| F8, F9 | `list`, `night` |
| F10 | `settings`, `TestLogLevel`, `night` |
| F11 | `TestNightReadOnly`, `list`, `night` |
| F12 | `TestEventsCovered`, `TestEventsUsed`, `TestEventDocs`: add an event without a hint, a test or a use, and see each of them fail once |

## 8. Edge cases

| Case | Axis | Status |
|---|---|---|
| Range with no file, one record, exactly at `from` and at `to` | cardinality, boundaries | covered: `TestLogRange` |
| Range over midnight, a file change and a removed file | boundaries | covered: `TestLogRange` |
| More than 200,000 rows; more than 10,000 results | scale | covered: `TestLogRangeLimit`, `list`, `sql` |
| The limit falls into many rows with the same time; it is reached by Follow or an added session | boundaries | covered: `TestLogRangeLimit`, `list` |
| A private key over several lines; a range that begins inside it | boundaries | covered: `TestScrub`, `TestLogRangeSecrets` |
| A 4 MB line; a step log of 42 MB; a line above the scanner's 32 MB | scale | covered: `TestStepLog`, `TestLogDigestSpeed`, `TestLogRangeDamaged`; the last is counted as damaged |
| Last line without newline, half a JSON object, binary bytes, half a character | malformed | covered: `TestEventLogRestart`, `TestLogRangeDamaged`, `TestEventLogRecord` |
| Old step log without `.times`; `.times` that is empty, short or points behind the end | absence, malformed | covered: `TestLogRangeTimes` |
| Step log removed by age, cut at its limit, or continued by a rerun after the limit | absence, boundaries | covered: `TestStepLog`, `TestStepLogRemoval`, `TestLogSize` |
| Record without run, step or fields; a field or an event from a later release | absence | covered: `TestLogRangeDamaged` |
| Clock goes back; summer and winter change; timezone changed in the settings | time | covered: `TestEventLogClock`, `TestEventLogMidnight`, `TestLogsAPIParameters` |
| File removed while read; log rotated while followed; the file of an `after` is gone | concurrency | covered: `TestLogRange`, `TestLogRangeFollow` |
| File in use deleted, folder replaced | concurrency | covered: `TestEventLogFileGone` |
| A link instead of a log file | malformed | covered: `TestLogRaw`, `TestLogDownload` |
| Address taken, service ended by an error, stop while a request runs | failure | covered: `TestServiceStop`, `TestServiceOrder` |
| Many goroutines write at once; a settings change while writing | concurrency | covered: `TestEventLogConcurrent` with the race detector |
| Service and `run-now` at once; `run-now` as root | concurrency | covered: `TestEventLogTwoProcesses`, VM check 6 |
| Share full, read-only, gone and back | failure | covered: `TestEventLogReadOnly`, VM checks 3 and 4 |
| A hanging share (network file system) | failure | out of scope: the state files on the same share already block the same lock today, so a log that waits in memory would not keep anything running |
| NightAgent off at the time of the nightly run; a schedule that waits for another run | time | covered: `TestEveryEvent` |
| Model server down, slow, wrong JSON, 400, cut off, no `/tokenize`, `/tokenize` without `messages` | failure | covered: `TestModelError`, `TestModelCall`, `TestLogChat…`, `chat` |
| Chat template missing, or without one of its words | absence | covered: `TestLogChatTemplate` |
| Two tabs ask; a tab closes in the middle of a question | concurrency | covered: `TestLogChatOne`, `chat` |
| A new range while a query, a load or a question is running | concurrency | covered: `frame`, `chat` |
| `%`, `_`, quotes and a NUL in the text search | malformed | covered: `list` |
| A regular expression that is invalid or very slow | malformed | covered: `sql`; a slow one is stopped like any query |
| A log text with HTML, a script or instructions to the model | malformed | covered: `chat` and `list` |
| Service under a base path, with and without a login | absence | covered: `TestStaticFiles`, `TestLogsAPILogin`, `frame` |
| Firefox and Safari | platform | unknown: the tests use Chromium. Both have the needed features by their release notes. VM check 7 settles it before the release |
| Monaco in later browsers | platform | accepted: the version is fixed and part of the program |

## 9. Coverage and speed

- **New Go files:** 85 % of statements, measured with `make test-only` and `TESTARGS=-cover`. Unit tests for the writer, scrubber, reader, digest and chat call; the HTTP handlers through `httptest`. Changed lines of existing files are covered by `TestEveryEvent`.
- **Browser code:** by the flows above, not by a percentage, as in the rest of the project.
- **Not covered:** vendored files (only their checksums), `scripts/`.
- **Speed:** `make test` stays below three minutes on GitHub (it took about one before this work; the job ends at ten). The browser parts run at the same time and stay near one minute together. A test that needs time gets a clock, never a `sleep`.
