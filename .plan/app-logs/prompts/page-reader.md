# Task: worker `page-reader` of the app-logs plan — the server sends exactly the chosen range, fast, and lets nothing else out (wave 3)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-reader`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `page-reader` in `.plan/app-logs/workers.md`. Read spec 6.5, 6.7, 7, 11, 12, 13, 14; `events.md` section 9; `tests.md` section 4 / `page-reader` and section 8. Read `.plan/app-logs/gates/record-tools.md` — how each of the four harnesses shows a tool call and its failure in the recorded samples `testdata/harness/*-tools.jsonl` (e.g. Copilot keeps `success:true` on a failed command; only `toolTelemetry.metrics.exit_code` shows it; Codex has no call id and wraps commands in `/bin/bash -lc '…'`).
Read the code that exists: `logsapi.go` (page-frame: routes, parameters, limits, `logQuery`, how it calls your functions), the stubs `logsread.go`, `logsdownload.go`, the log writer (`eventlog_*.go`: file names, `listLogFiles`, the record format), `steplog.go` (`.times`, `outputState`), `harnessoutput.go` (`harnessOutput`, which must decide a failed attempt's reason exactly as `execute` does), `scrub.go` (`events.scrubber()` — a new scrubber per file or text).

**Ports:** {PORT} to {PORT9}.

## Scope — what you own
`logsread.go`, `logsdownload.go`, `logsdigest.go` (new), `logsread_test.go`, `logsdigest_test.go`, `logsdownload_test.go` (new), `testdata/logs/range.jsonl` (correct it if it was wrong, and say so), new files `logsread_*.go`/`logsdigest_*.go`/`logsdownload_*.go` if a file would pass ~450 lines; your status file (slug `page-reader`).

## Off-limits — other workers own these right now
`web/**`, `scripts/**` (page-list, page-sql, page-chat); `logschat.go`, `templates/logs-chat.txt`, `eventslogs.go` (page-chat); `Makefile`, `docs/**`, `README.md`, `CHANGELOG.md`, `.github/**`, `eventscomplete_test.go`, `eventnight_test.go`, `testdata/offline-check.sh` (log-join); everything else not in your Scope, including `logsapi.go` — if its calls need another signature, use the smallest way round and mark it `CONTRACT`.

## Acceptance criteria
1. `make test-only TESTS="TestLogRange TestLogSize TestLogDigest TestLogRaw TestLogDownload"` passes with every case of tests.md section 4 / page-reader, including `TestLogRangeFixture` (equal to `testdata/logs/range.jsonl`), `TestLogRangeLimit`, `TestLogRangeFollow` (less than 10 MB read), `TestLogRangeTimes`, `TestLogRangeDamaged`, `TestLogRangeSecrets`, `TestLogDigestFailure`, `TestLogDigestSpeed` (42 MB below 5 s; report the MB/s).
2. A9: all four harness samples (`testdata/harness/*.jsonl`, including `*-tools.jsonl` and `*-limit.jsonl`) give the expected `session.*` rows, written in the test as event and text.
3. Files are opened without following links and only if regular; nothing from a request becomes a path; a new scrubber per file or text.
4. `make test` passes. New files reach 85 % statement coverage (`go test -mod=vendor -coverprofile` and report the numbers).
