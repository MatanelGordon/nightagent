# Who does what

Part of the [plan](plan.md). One brief per worker, to be copied into its prompt together with "Rules for every worker". A worker can be an agent or a person.

**Coordinator:** [steps](#what-the-coordinator-does) · [wrong contract](#when-a-contract-is-wrong) · [failed worker](#when-a-worker-fails)
**Part 1:** [base](#base) · [log-writer](#log-writer) · [log-runs](#log-runs) · [log-service](#log-service) · [log-join](#log-join)
**Part 2:** [page-samples](#page-samples) · [page-frame](#page-frame) · [page-reader](#page-reader) · [page-list](#page-list) · [page-sql](#page-sql) · [page-chat](#page-chat) · [page-join](#page-join) · [reviews](#reviews)

## Rules for every worker

1. Read your brief, the sections it names, "Background" and "Contracts" of the plan, and your part of [tests.md](tests.md). Then the code you will change.
2. Change only the files under **Owns**. If you need another one, stop that edit, finish the rest and say so in your report.
3. Test first: write the test of `tests.md`, see it fail for the right reason, then write the code. Never weaken or delete a test to make it pass.
4. Commit after each step that leaves your tests green. Conventional messages, author and committer as in `git log`, set by environment variables. No real names, home folders, addresses or keys in code, fixtures, pictures or messages.
5. Start servers only on your own ports. `NIGHTAGENT_E2E_PORT` and `NIGHTAGENT_E2E_VLLM_PORT` move the old browser test away from 18080 and 18991.
6. Run only your own tests while you work. Before you report, run `make test` once.
7. No new dependency, no reformatting of lines you do not need, no change to what an operator sees unless the specification asks for it.
8. Something unclear: the specification, then the plan, then the usual way of this code. Choose, go on, and name the choice.

**Report**, at most 200 words: `STATUS` (done, partial, blocked), files changed, each test command with its result, choices you made, what others must know, what stopped you.

## What the coordinator does

1. **Before anything:** the plan is `approved`, the answers to Q1 to Q7 are in it. `git fetch`; check that pull request 2 is in `origin/main`. (If the answer to Q1 is "now": leave out the `recurring_*` files, the 13 events that only recurring prompts write and their tests, and say in pull request 2 that they are missing.) Make `feat/app-log` from `origin/main`. This folder has to be in it, because a worker's worktree has only what is in Git: if it is not in the repository yet, it is the first commit, and the user is told, because the repository is public. Run `make test` and `make e2e` and write the numbers under Amendments.
2. **Before each wave:** check that the wanted tools are signed in and have enough left; ask the user before anything that costs extra. Read the reports of the wave before and correct the next briefs.
3. **For each worker:** its own worktree from the branch named in the brief, its own block of ten ports, its own `build/` folder. The prompt is: rules above, brief, the ports, the files that others own at that moment. Start all workers of a wave together.
4. **Choose the worker by the weight in the brief:** *highest* is concurrency, time, or a contract that many build on: the strongest coding model with the most effort. *High* is several files with clear rules: a strong model. *Normal* is mechanical or text: a cheaper model is fine.
5. **When a worker reports:** its word is not proof. In its worktree, run the commands under **Done when** and look at the list of changed files (`git diff --name-only`) against **Owns**. Then merge it, one worker at a time, and run `make test` and the browser parts that exist on the merged branch. Remove the worktree only after that.
6. **Order of merging:** wave 1 `log-writer`, `log-runs`, `log-service`; wave 3 `page-reader`, `page-list`, `page-sql`, `page-chat`. When `log-join` comes into `feat/logs-page`, and again after `page-chat`, run `make event-docs` and commit the result; until then `TestEventDocs` fails, and only that.
7. **Branches:** `base`, `log-*` merge into `feat/app-log`. Make `feat/logs-page` from it as soon as `base` is in. `page-*` merge there. When `log-join` is in `feat/app-log`, merge that into `feat/logs-page`, and again after each review fix. Do not wait for part 1 to reach `main`.
8. **Pull requests:** one per part, to `main`. The body says what changed, why, how it was tested, and what was not. The check "Unit tests" must be green. Merging is the user's decision.
9. **Keep a record:** who runs where, what came back, what is next, so that another session can go on. Corrections of the plan go under its Amendments.

On one machine, at most two workers run browser tests at the same time; more make the timing tests fail for no reason.

### When a contract is wrong

A worker finds that a signature, an event or a field of the plan does not fit:

- **An entry in `events.go` for one of its own events** (see the table in `tests.md`): it changes that entry, and names it in the report. Others have other entries, so this merges cleanly.
- **Anything else:** it uses the smallest way round, marks it with the word `CONTRACT` in the report, and goes on. The coordinator decides, makes the change on the branch of the part in one commit, tells the running workers, and writes it under Amendments. The specification wins over convenience; changing what an operator sees needs the user.

### When a worker fails

- *It stops halfway:* its commits are in the worktree. Start the same brief again in the same worktree with "continue, see `git log`".
- *Its tests do not pass:* send back the output of the failing command once. If that does not help, give the brief to a stronger model or do it yourself. Do not merge a part of it unless that part passes alone.
- *It changed files of others:* undo those files, then merge.

---

## base

**Goal:** everything that several workers would otherwise fight over, with no change for the operator except the new Settings tab.
**Weight:** highest. **Branch:** `feat/app-log`. **Waits for:** Q1.
**Read:** specification 6.1, 6.2, 6.5 (order at start and end), 10, 11 (first lines); all of `events.md`.

**Owns:** `config.go`, `nightagent.example.yaml`, `docs/CONFIG.md`, `web/settings-help.js`, `logsettings_test.go`, `web/settings.js`, `Makefile`, `scripts/run-tests.sh`, `scripts/e2e-logs.cjs`, `scripts/e2e-logs-settings.cjs`, `events.go`, `events_test.go`, `eventtest_test.go`, `eventlog.go`, `scrub.go`, `engine.go`, `runner.go`, `report.go`, `nightagent_test.go`, `harness_test.go`, `main.go`, `service.go`, `server.go`, `diagnostics.go`, `recurring_dispatch.go`, `recurring_dispatch_test.go`, `recurring_overlap_test.go`, `webassets.go`, `webassets_test.go`, `logsapi.go`, `web/index.html`, `web/app.js`, `scripts/e2e.cjs`, `pages_test.go`

**Steps**, one commit each:

1. `make test-only`, `make test-race`, `make e2e-logs` and the runners behind them. `make test` checks the syntax of every `web/*.js` and `scripts/*.cjs` by a pattern, so new files need no change here. *Proof:* `make test-only TESTS="TestFullNight"` passes, `TESTS="TestNothing"` fails, `make e2e-logs PART=nothing` fails.
2. Move Settings from `app.js` to `web/settings.js` and the list of static files to `webassets.go`, nothing else. *Proof:* `make e2e`, `TestStaticFiles`.
3. Settings `logs.level`, `file_mb`, `keep_days`, `total_mb`, `step_max_mb`, `step_keep_days` and `folders.logs`, with limits, "i" texts, example, `doctor`, `diagnostics`, CONFIG. `scripts/e2e.cjs` compares the tabs with a fixed list, so add the new one. *Proof:* `TestLogSettings…`, `TestLogFolder`, `make e2e-logs PART=settings`, `make e2e`.
4. `events.go` with all 69 entries and `foldKey`, the first bodies of `eventlog.go` and `scrub.go`, `captureEvents`, `wantFolds`. *Proof:* `TestEventRegistry`, `TestFoldKey`.
5. The signatures of the plan, used in the real code, without events: `transition`, `trigger`, `createRun`, `shutdown`, `serve`, `runNow`, `noteMissedNight` (empty), `startError`, `discardRun`, `lastLines`, `send` with the status and message of the server in its error, `outcome`, `testHarness`; `newEngine` opens the log between lock and recovery; `api/logs` goes to `logsapi.go`, which answers 404. Until the workers of wave 1 replace them, today's log lines stay. `manual().stop()` in the recurring tests must close the log too, and a second call must be harmless. *Proof:* `TestModelError`, `TestLastLines`, and all old tests with changes only where a signature changed.

**Done when:** `make test` and `make e2e` pass; `git grep -n 'openEngine(' -- '*.go'` shows no use in `serve`; an operator sees only the new tab. Because the settings already show limits that nothing follows yet, `base` is never merged into `main` alone.

## log-writer

**Goal:** records reach files, safely, for years. **Weight:** highest. **Branch:** from `feat/app-log` after `base`.
**Read:** specification 6 completely, 12 (secrets), 13, 14; `events.md` 8.

**Owns:** `eventlog.go`, `eventlog_test.go`, `scrub.go`, `scrub_test.go`

**Steps:**

1. `scrub.go`. 2. The record: order of keys, cutting, one line, level. 3. Files: name, size, midnight, continuing after a start, cutting off half a line, how the last stop went. 4. Removal by age and by size, outside the lock. 5. Folding. 6. Failing and coming back, the journal, `health`. 7. `tick` and its goroutine, `configure`, two processes, many goroutines.

**Watch out:** hide first, then cut. Keep the file open, but look every ten seconds whether it is still the one with that name (`os.SameFile`). Read the time of a file from its name. Nothing here may call the engine or wait for it.

**Done when:** `make test-only TESTS="TestScrub TestLogLevel TestEventLog TestEveryEvent"` and `make test-race TESTS="TestEventLog"` pass; `BenchmarkEmit` is in the report.

## log-runs

**Goal:** each run, step, worktree and report leaves the right record, and a step log has times, a limit and an age. **Weight:** high. **Branch:** from `feat/app-log` after `base`.
**Read:** specification 6.3, 6.4, 7; `events.md` 2 to 6, the nightly rows of 7, 10.

**Owns:** `engine.go`, `runner.go`, `report.go`, `nightagent_test.go`, `harness_test.go`, `steplog.go`, `steplog_test.go`, `eventcalls_runs_test.go`

**Steps:**

1. `transition` with events: `step.*` in `complete`, `dispatch`, `control`; the answer is saved before the state changes. 2. `run.*` in `trigger`, `createRun`, `control`, `recover`, `persist`. 3. `steplog.go` in `launch`. 4. Git: `step.diff_failed`, `worktree.*`, `git.command`. 5. `report.*`, `model.called` and the rest of `send` (`reasoning_effort`, streaming). 6. The nightly start: `schedule.triggered`, `schedule.state_failed`, `schedule.missed`, `prompt.kept`.

**Watch out:** `last_lines` come from `appendDiagnostic`, which cuts before anything is hidden. The patterns for usage limits must see the same text as today. A step is never logged as done and then as failed. `send` must give up when the caller does.

**Done when:** `make test-only TESTS="TestEveryEvent TestTransition TestStepLog TestModelCall TestBudgetText TestFullNight TestCrashRecovery TestStopAfter TestWorktrees TestLiveLogSSE TestLogTail TestHarness"` passes, and no `log.Print` or write to standard error is left in the files you own.

## log-service

**Goal:** starting, stopping, requests, settings, prompts, connection tests and recurring schedules leave the right record. **Weight:** high. **Branch:** from `feat/app-log` after `base`.
**Read:** specification 6.3 to 6.6; `events.md` 1, 5, the tests in 6, 7, 10.

**Owns:** `main.go`, `service.go`, `server.go`, `diagnostics.go`, `recurring_dispatch.go`, `pages_test.go`, `recurring_dispatch_test.go`, `recurring_overlap_test.go`, `pages.go`, `recurring_api.go`, `recurring_files.go`, the other recurring tests, `service_test.go`, `eventcalls_service_test.go`

**Steps:**

1. Order of start and stop, `service.*`, `server.problem`. 2. `request.*`, `login.refused`, `settings.changed` (and `events.configure` after a save). 3. `prompt.*` of the API, `model.test_*`, `harness.test_*`. 4. `schedule.*` of the dispatcher. 5. `schedule.*` of the API and the files.

**Watch out:** the service must not start work before its port is open. `login.refused` has the address without the port. An event of the dispatcher is written when something is new, not at each scan. `scan` clears `outage` before it knows whether everything works again.

**Done when:** `make test-only TESTS="TestEveryEvent TestService TestRequestLogPaths TestRecurring TestResponsePages TestStatusETag TestHTTPWorkflow"` passes, and no `log.Print` or write to standard error is left in the files you own, apart from terminal commands.

## log-join

**Goal:** part 1 is complete, documented and ready for its pull request. **Weight:** high. **Branch:** `feat/app-log`, after `log-writer`, `log-runs` and `log-service`.
**Read:** specification 6, 10, 14, 15; the definition of done for part 1.

**Owns:** `Makefile`, `eventscomplete_test.go`, `eventnight_test.go`, `.github/workflows/tests.yml`, `docs/EVENTS.md`, `docs/LOGS.md`, `README.md`, `CHANGELOG.md`, `docs/README.md`, `docs/API.md`, `docs/OPERATIONS.md`, `docs/DECISIONS.md`, `docs/MIGRATION.md`, `testdata/offline-check.sh`

**Steps:**

1. `TestEventsCovered`, `TestEventsUsed`, `TestNoOtherLogging`, `TestEventDocs` and `make event-docs`. Send what they find back to its worker, or fix it if that worker has ended. 2. `TestNight`, `TestServiceFiles`, `TestNightReadOnly`, `TestEventsTogether`. 3. `make test-race TESTS="TestEventLog TestStepLog"` as one more step of the job "Unit tests". The name of the job does not change. 4. The packaged check. 5. Documentation. `docs/LOGS.md` shows how to find the errors of last night with `grep`, because there is no page yet.

**Done when:** `make test`, `make e2e`, and `make offline-check` on Linux pass; the VM checks 1 to 6 of `tests.md` are noted; the pull request is open and its check is green.

## page-samples

**Goal:** the fixtures and stand-ins that the rest of part 2 is tested against. **Weight:** normal; recording the four programs needs a VM with them. **Branch:** from `feat/logs-page`.
**Read:** "Fixtures" and "Tool calls in samples" in the plan; specification 7, 9.5, 9.6, 11 (the range); `events.md` 9; `tests.md` 2 and 6.

**Owns:** `testdata/logs/night/**`, `testdata/logs/overview.txt`, `testdata/logs/range.jsonl`, `testdata/harness/*-tools.jsonl`, `testdata/fake-vllm/main.go`, `testdata/fake-claude/main.go`, `logsfixtures_test.go`

**Steps:**

1. Words of `fake-claude`. 2. The four recordings. 3. The night: `run.json`, records, step logs, `.times`, the ten facts. 4. `range.jsonl` by hand, `overview.txt`. 5. `fake-vllm`: schema, stream, `-window`, words, and the scripted way `load`, `sql`, `read`, `answer` for a question that begins with "Why did".

**Watch out:** the night must look like a real one, with about 400 records of which few are problems. The existing words and flags keep their meaning, because the old tests and the packaged check use them.

**Done when:** `make test-only TESTS="TestFixtureNight TestToolSamples TestFakeModel TestFakeClaudeTools TestHarness TestFullNight"` passes.

## page-frame

**Goal:** an empty Logs page with a working database, and every contract of part 2. **Weight:** highest. **Branch:** from `feat/logs-page` after `base`.
**Read:** specification 4 (F2, F3), 5, 8, 9.5, 10, 11, 12; the browser contract and the lessons of `probe/` in the plan; `events.md` 9.

**Owns:** `config.go`, `nightagent.example.yaml`, `docs/CONFIG.md`, `web/settings-help.js`, `logsettings_test.go`, `webassets.go`, `webassets_test.go`, `logsapi.go`, `logsapi_test.go`, `eventslogs.go`, `web/index.html`, `web/app.js`, `web/style.css`, `scripts/e2e.cjs`, `web/vendor/**`, `LICENSES/sqljs.txt`, `LICENSES/monaco.txt`, `LICENSES/monaco-third-party.txt`, `web/logs.js`, `web/logs.css`, `web/logs-db.js`, `web/logs-worker.js`, `scripts/e2e-logs-frame.cjs`, and as stubs: `logsread.go`, `logsdownload.go`, `logschat.go`, `templates/logs-chat.txt`, `web/logs-range.js`, `web/logs-list.js`, `web/logs-list.css`, `web/logs-sql.js`, `web/logs-sqlite.js`, `web/logs-sql.css`, `web/logs-chat.js`, `web/logs-chat.css`

**Steps:**

1. Vendored files with checksums, licences, type, cache and policy. 2. `logsapi.go` with every parameter and limit, the stubs behind it, the 15 `session.*` events, the three settings of the chat. 3. `logs-worker.js` and `logs-db.js`, copied from `probe/` where it fits. 4. `logs.js`: addresses, register, load, more, filter. 5. Navigation, the **Logs** buttons of the step and the run page, the empty areas.

**Watch out:** the five lessons of `probe/` in the plan. `app.js` catches every click on `button[data-action]` and `[role=tab]`. All addresses are relative to the page.

**Done when:** `make test-only TESTS="TestChatSettings TestLogsAPI TestVendored TestPolicy TestStaticFiles TestLogSettings"`, `make e2e-logs PART=frame` and `make e2e` pass; the page opens with empty areas.

## page-reader

**Goal:** the server sends exactly the chosen range, fast, and lets nothing else out. **Weight:** high. **Branch:** from `feat/logs-page`, wave 3.
**Read:** specification 6.5, 6.7, 7, 11, 12, 13, 14; `events.md` 9.

**Owns:** `logsread.go`, `logsdownload.go`, `logsdigest.go`, `logsread_test.go`, `logsdigest_test.go`, `logsdownload_test.go`, `testdata/logs/range.jsonl`

**Steps:** 1. Records of a range over files. 2. Times of a session. 3. The digest of the four harnesses. 4. All sources in time order, limits, `last` and `after`. 5. Size and raw line. 6. Downloads.

**Watch out:** the reason of a failed attempt comes from a `harnessOutput`, not from a second reading. A new scrubber per file or text. Files are opened without following links. If `range.jsonl` was wrong, correct it and say so in the report, because others test against it.

**Done when:** `make test-only TESTS="TestLogRange TestLogSize TestLogDigest TestLogRaw TestLogDownload"` passes.

## page-list

**Goal:** choosing a range, reading it, filtering it, following it, taking it along. **Weight:** high. **Branch:** from `feat/logs-page`, wave 3.
**Read:** specification 4 (F1 to F4, F8, F9, F11), 5, 14; the browser contract.

**Owns:** `web/logs-range.js`, `web/logs-list.js`, `web/logs-list.css`, `scripts/e2e-logs-list.cjs`

**Steps:** 1. Range and sources. 2. The list and its scrolling. 3. Filters and **Show as SQL**. 4. Details and their buttons. 5. Follow, the yellow line, downloads. 6. Phone, keyboard, screen reader.

**Watch out:** the list is drawn from `logsDB.page`, never from all rows. The height of a browser element is limited, so check the last row of 200,000. Everything from a log goes into the page as text.

**Done when:** `make e2e-logs PART=list` passes.

## page-sql

**Goal:** writing a query feels like an editor, and its result leads back to the rows. **Weight:** high. **Branch:** from `feat/logs-page`, wave 3.
**Read:** specification 4 (F5), 8; the browser contract; `probe/`.

**Owns:** `web/logs-sql.js`, `web/logs-sqlite.js`, `web/logs-sql.css`, `scripts/e2e-logs-sql.cjs`

**Steps:** 1. The plain field, run, stop, results. 2. Monaco with our language. 3. Completion and explanations from `logsPage.info`. 4. Error marks. 5. Opening a row, **Show in list**, downloads. 6. Examples and recent queries.

**Watch out:** Monaco loads only when the tab opens for the first time. SQLite gives a message without a position. Tab must leave the editor.

**Done when:** `make e2e-logs PART=sql` passes.

## page-chat

**Goal:** the model finds the answer with few tokens, and nothing it says is taken for more than it is. **Weight:** highest. **Branch:** from `feat/logs-page`, wave 3.
**Read:** specification 4 (F6, F7), 9, 11 (the chat), 12; the browser contract.

**Owns:** `logschat.go`, `templates/logs-chat.txt`, `web/logs-chat.js`, `web/logs-chat.css`, `eventslogs.go`, `logschat_test.go`, `scripts/e2e-logs-chat.cjs`, `scripts/logs-chat-check.cjs`

**Steps:** 1. One call on the server: template, secrets, counting, limit, one at a time. 2. Streaming. 3. The overview and the parts of a call in the browser. 4. The loop and its guards. 5. The panel: steps, answer, links, queries. 6. The two `chat.*` events. 7. The script with the ten questions.

**Watch out:** the parts of a call go from "never changes" to "changes each time". After every wait, compare `logsDB.state.load` with the value at the start. Log text never becomes HTML or an instruction.

**Done when:** `make test-only TESTS="TestLogChat TestEveryEvent"` and `make e2e-logs PART=chat` pass.

## page-join

**Goal:** part 2 works as one thing, is documented and ready for its pull request. **Weight:** high. **Branch:** `feat/logs-page`, after wave 3.
**Read:** specification 4, 12, 15; the definition of done for part 2.

**Owns:** `scripts/e2e-logs-night.cjs`, `logssecrets_test.go`, `scripts/check-dist.sh`, `testdata/offline-check.sh`, `docs/EVENTS.md`, `docs/LOGS.md`, `docs/README.md`, `docs/API.md`, `docs/OPERATIONS.md`, `docs/DECISIONS.md`, `docs/MIGRATION.md`, `docs/screenshots/**`, `README.md`, `CHANGELOG.md`, `release/**`

**Steps:** 1. `night` against the real service. Send what it finds back to its worker, or fix it if that worker has ended. 2. `TestLogSecrets`. 3. Licences and the Logs page in the packaged check. 4. Documentation and screenshots. 5. After the reviews: the release file, once, as the last commit.

**Done when:** `make test`, `make e2e`, and `make offline-check` on Linux pass; the VM checks of `tests.md` are noted; the operator was asked for A24; the pull request is open and its check is green.

## Reviews

For each part, after its join and before the user is asked to merge. Two passes by someone who wrote none of it, if possible with models of two different makers. Both read the whole change, not only the last fix.

- **Code:** does it do what the specification says, flow by flow; races and lock order; errors that are dropped again; tests that cannot fail.
- **Security:** hidden secrets in every way out, paths and links, the policy of the page, log text as HTML, CSV or instruction, the guard of the SQL, what reaches the model server.

A finding has a place, a way to make it happen and a weight. High ones are fixed, test first. A fix to the code means one more pass over the whole change. After four passes ask the user.
