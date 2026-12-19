# Task: worker `log-runs` of the app-logs plan — runs, steps, worktrees and reports leave the right record (wave 1)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/log-runs`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `log-runs` in `.plan/app-logs/workers.md`. Read spec 6.3, 6.4, 7; `events.md` sections 2 to 6, the nightly rows of 7, and 10; `tests.md` section 2, section 3 rows marked R, section 4 / `log-runs`.

**Q3 was answered "a week":** `logs.step_keep_days` defaults to 7 (spec 7.3 and 10). `TestStepLogRemoval` must also show that the default removes the output of a run that finished 8 days ago and keeps one of 6 days.

**Ports:** {PORT} to {PORT9}.

## Scope — what you own
- `engine.go`, `runner.go`, `report.go`, `nightagent_test.go`, `harness_test.go`
- `steplog.go`, `steplog_test.go`, `eventcalls_runs_test.go` (new)
- the entries of your own events in `events.go` (sections 2–6 and the nightly ones of 7 that tests.md marks R), only if they need a fix
- your status file (slug `log-runs`)

## Off-limits — other workers own these right now
`eventlog.go`, `scrub.go` and their tests (log-writer); `main.go`, `service.go`, `server.go`, `diagnostics.go`, `pages.go`, every `recurring_*` file, `service_test.go`, `eventcalls_service_test.go`, `pages_test.go` (log-service); `config.go`, `webassets.go`, `logsapi.go`, `eventslogs.go`, `logs*.go`, `web/**`, `scripts/**` (page-frame); `testdata/**`, `logsfixtures_test.go` (page-samples); everything else not in your Scope.
If you need a change in an off-limits file (for example a setting or a recurring call site), do the rest, and name the exact change under BLOCKED/CONTRACT.

## Acceptance criteria
1. `make test-only TESTS="TestEveryEvent TestTransition TestStepLog TestModelCall TestBudgetText TestFullNight TestCrashRecovery TestStopAfter TestWorktrees TestLiveLogSSE TestLogTail TestHarness"` passes, with the cases of tests.md section 4 / log-runs and every R row of section 3 as `addEventCases` subtests.
2. `make test-race TESTS="TestStepLog"` passes.
3. No `log.Print*`, `log.Fatal*`, `fmt.Fprint*(os.Stderr…)` or `println` is left in the files you own (`git grep -nE 'log\.(Print|Fatal)|os\.Stderr|println\(' -- engine.go runner.go report.go steplog.go` prints nothing).
4. `make test` passes.

## Watch out (from the brief)
`last_lines` come from `appendDiagnostic`, which cuts before anything is hidden: hide first. The usage-limit patterns must see the same text as today. A step is never logged as done and then as failed: `complete` saves the answer before it changes the state. `send` must give up when the caller does. `transition` is the one choke point for a state change.
