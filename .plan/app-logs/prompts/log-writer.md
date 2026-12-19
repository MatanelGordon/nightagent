# Task: worker `log-writer` of the app-logs plan — records reach files, safely, for years (wave 1)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/log-writer`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `log-writer` in `.plan/app-logs/workers.md`. Read spec sections 6 (all), 12, 13, 14; `events.md` section 8; `tests.md` section 2, section 3 rows marked W, and section 4 / `log-writer`.

**Ports:** {PORT} to {PORT9}. You need none for Go tests; any server you start uses only these.

## Scope — what you own
- `eventlog.go`, `eventlog_test.go`, `scrub.go`, `scrub_test.go`
- the entries of `log.removed`, `log.remove_failed`, `log.write_failed`, `log.write_resumed` in `events.go` (only if they need a fix)
- your status file (slug `log-writer`)

## Off-limits — other workers own these right now
`engine.go`, `runner.go`, `report.go`, `steplog.go`, `nightagent_test.go`, `harness_test.go`, `eventcalls_runs_test.go` (log-runs); `main.go`, `service.go`, `server.go`, `diagnostics.go`, `pages.go`, every `recurring_*` file, `service_test.go`, `eventcalls_service_test.go`, `pages_test.go` (log-service); `config.go`, `webassets.go`, `logsapi.go`, `eventslogs.go`, `logs*.go`, `web/**`, `scripts/**`, `LICENSES/**` (page-frame); `testdata/**`, `logsfixtures_test.go` (page-samples); everything else not in your Scope. Nothing in `eventlog.go` may call the engine or wait for it.

## Acceptance criteria
1. `make test-only TESTS="TestScrub TestLogLevel TestEventLog TestEveryEvent"` passes, with every case of tests.md section 4 / log-writer (TestScrub, TestEventLogRecord, TestLogLevel, TestEventLogRotation, TestEventLogMidnight, TestEventLogRemoval, TestEventLogRestart, TestEventLogKilled, TestEventLogPrevious, TestEventLogClock, TestEventLogFold, TestEventLogReadOnly, TestEventLogFileGone, TestEventLogJournal, TestEventLogTwoProcesses, TestEventLogConcurrent) and the W rows of section 3 (`log.removed`, `log.remove_failed` for records, `log.write_failed`, `log.write_resumed`) added with `addEventCases`.
2. `make test-race TESTS="TestEventLog"` passes.
3. `BenchmarkEmit` exists; its ns/op is in your report (target below 0.1 ms).
4. `make test` passes.
5. The signatures of `eventLog` in plan.md "Contracts" are unchanged (or marked `CONTRACT`).

## Watch out (from the brief)
Hide first, then cut. Keep the file open, but every ten seconds check with `os.SameFile` that it is still the one with that name. Read the time of a file from its name. Removal runs outside every lock of the engine; nothing here calls the engine. Records are written without fsync.
