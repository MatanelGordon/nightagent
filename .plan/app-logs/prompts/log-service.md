# Task: worker `log-service` of the app-logs plan — start, stop, requests, settings, prompts, tests and schedules leave the right record (wave 1)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/log-service`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `log-service` in `.plan/app-logs/workers.md`. Read spec 6.3 to 6.6; `events.md` sections 1, 5, the tests of 6, 7, and 10; `tests.md` section 2, section 3 rows marked S, section 4 / `log-service`.

**Ports:** {PORT} to {PORT9}. Start every server of your tests on a free port (`127.0.0.1:0`) or in this block.

## Scope — what you own
- `main.go`, `service.go`, `server.go`, `diagnostics.go`, `pages.go`, `pages_test.go`
- `recurring_dispatch.go`, `recurring_api.go`, `recurring_files.go`, and every other `recurring_*` file and test
- `service_test.go`, `eventcalls_service_test.go` (new)
- the entries of your own events in `events.go` (sections 1, 5, the S rows of 6 and 7), only if they need a fix
- your status file (slug `log-service`)

## Off-limits — other workers own these right now
`eventlog.go`, `scrub.go` and their tests (log-writer); `engine.go`, `runner.go`, `report.go`, `steplog.go`, `nightagent_test.go`, `harness_test.go`, `eventcalls_runs_test.go` (log-runs); `config.go`, `webassets.go`, `logsapi.go`, `eventslogs.go`, `logs*.go`, `web/**`, `scripts/**` (page-frame); `testdata/**`, `logsfixtures_test.go` (page-samples); everything else not in your Scope.
If you need a change in an off-limits file, do the rest and name the exact change under CONTRACT.

## Acceptance criteria
1. `make test-only TESTS="TestEveryEvent TestService TestRequestLogPaths TestRecurring TestResponsePages TestStatusETag TestHTTPWorkflow"` passes, with the cases of tests.md section 4 / log-service (TestServiceOrder, TestServiceStop, TestRequestLogPaths) and every S row of section 3 as `addEventCases` subtests.
2. No `log.Print*`, `log.Fatal*`, `fmt.Fprint*(os.Stderr…)` or `println` is left in the files you own, apart from terminal commands (doctor, setup, schedule, validate, diagnostics, claude-setup, claude-import) — list the ones you keep in the report.
3. The service opens its port before it starts any work (`TestServiceOrder`).
4. `make test` passes.

## Watch out (from the brief)
`login.refused` has the address without the port, never the typed name. An event of the dispatcher is written when something is new, not at each scan. `scan` clears `outage` before it knows whether everything works again, so remember the earlier one for `schedule.resumed`. `settings.changed` hides secret values and calls `events.configure` after a save.
