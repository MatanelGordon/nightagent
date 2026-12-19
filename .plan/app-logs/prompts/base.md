# Task: worker `base` of the app-logs plan — the shared foundation (wave 0)

You are an autonomous coding subagent working in an isolated git worktree:
`~/Desktop/Projects/_worktrees/.wt-nightagent-logs/base` (branch `sa/base`).
Work only there. Implement this end to end. Do not ask questions — if something is ambiguous,
follow rule 8 below (specification, then plan, then the usual way of this code), choose, go on, and name the choice in your report.

## Context
NightAgent is a Go service (Go 1.21 language level, vendored modules, no network) with a plain-JavaScript web UI
embedded via `//go:embed web`. The plan directory `.plan/app-logs/` in your worktree is READ-ONLY context:

- `.plan/app-logs/workers.md` — read "Rules for every worker" and the brief **base** first. That brief is your task.
- `.plan/app-logs/plan.md` — read "Background", "Contracts, fixed by `base`" and **Amendments** (the operator's answers; they override older text).
- `.plan/app-logs/spec.md` — sections 6.1, 6.2, 6.5 (order at start and end), 10, 11 (first lines).
- `.plan/app-logs/events.md` — all of it (the registry you write).
- `.plan/app-logs/tests.md` — sections 1, 2, 3 and "4 / base".

Your output is the contract that six workers build on next, in parallel. Signatures must be exactly those of
"Contracts, fixed by `base`" in plan.md unless they cannot compile; then use the smallest change and mark it `CONTRACT` in your report.

Corrections from the coordinator that override the plan text:
- The operator answered Q3 with **a week**: `logs.step_keep_days` defaults to **7** (spec section 10 is already updated). 0 keeps the output.
- There is one branch `feat/app-logs` for both parts (Q7); ignore the names `feat/app-log` / `feat/logs-page`.
- The browser test writes screenshots into `docs/screenshots/` unless `NIGHTAGENT_SCREENSHOTS` names another folder. Always set
  `NIGHTAGENT_SCREENSHOTS=$PWD/build/screenshots` so you do not change the committed pictures.
- `scripts/e2e-logs.cjs` must give each part its own free ports (the plan says so); never use 18080/18991 — 18991 is taken on this machine.

## Environment
- Go: the system `go` (1.27.5). CI uses Go 1.26.11. Do not use language features newer than Go 1.21 (`go.mod` says 1.21; e.g. no range-over-int, no range-over-func).
- `make test` runs all Go tests (~75 s). Use `make test-only` (you build it in step 1) while working.
- Browser tests: `export NIGHTAGENT_PLAYWRIGHT=~/.hermes/hermes-agent/node_modules/playwright-core`.

## Ports
Your worktree owns ports 23840 to 23849. Other agents run the same project beside you on other ports.
For `make e2e` set `NIGHTAGENT_E2E_PORT=23840 NIGHTAGENT_E2E_VLLM_PORT=23841`. `make e2e-logs` must pick free ports by itself
(or from a base port you pass, e.g. `NIGHTAGENT_E2E_LOGS_PORT=23842`); never commit these numbers as defaults.

## Scope — what you own
This is an allowlist (the brief's **Owns** list). You may create/modify/delete ONLY:
- `config.go`, `nightagent.example.yaml`, `docs/CONFIG.md`, `web/settings-help.js`, `logsettings_test.go`, `web/settings.js`
- `Makefile`, `scripts/run-tests.sh`, `scripts/e2e-logs.cjs`, `scripts/e2e-logs-settings.cjs`
- `events.go`, `events_test.go`, `eventtest_test.go`, `eventlog.go`, `scrub.go`
- `engine.go`, `runner.go`, `report.go`, `nightagent_test.go`, `harness_test.go`
- `main.go`, `service.go`, `server.go`, `diagnostics.go`, `recurring_dispatch.go`, `recurring_dispatch_test.go`, `recurring_overlap_test.go`, `pages_test.go`
- `webassets.go`, `webassets_test.go`, `logsapi.go`
- `web/index.html`, `web/app.js`, `scripts/e2e.cjs`
- `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/base.md` (your status file — see below)

## Off-limits
Everything else, in particular `testdata/**` (another worker changes `testdata/fake-vllm` and `testdata/fake-claude` right now),
`logsfixtures_test.go`, every other `recurring_*` file, `docs/*` other than `docs/CONFIG.md`, `.github/**`, `.plan/**` (except your status file).
If your task seems to require an off-limits path, STOP that edit, finish everything else, and report it under BLOCKED.

## Acceptance criteria (the brief's "Done when", made exact)
1. `make test` passes (all existing Go tests plus yours; the 136 existing top-level tests still pass, changed only where a signature changed or a test calls `transition` directly).
2. `NIGHTAGENT_E2E_PORT=23840 NIGHTAGENT_E2E_VLLM_PORT=23841 NIGHTAGENT_SCREENSHOTS=$PWD/build/screenshots make e2e` passes.
3. `make test-only TESTS="TestFullNight"` passes, `make test-only TESTS="TestNothing"` fails, `make e2e-logs PART=nothing` fails, `make e2e-logs PART=settings` passes.
4. `make test-only TESTS="TestStaticFiles TestLogSettings TestLogSettingsOldFiles TestLogFolder TestEventRegistry TestFoldKey TestModelError TestLastLines"` passes, each test with the cases of tests.md section 4 / base.
5. `events.go` holds the 69 entries of events.md sections 1–8 without `chat.*`, with levels, meanings, hints (per cause where the table gives several), fields with `?`-optional marks, exactly seven folding events; `foldKey` as specified.
6. `captureEvents(t)`, `addEventCases(…)`, `TestEveryEvent` (runs the registered cases as subtests `event/variant`) and `wantFolds(t, records)` exist in `eventtest_test.go` and work as tests.md section 2 says.
7. `git grep -n 'openEngine(' -- '*.go'` shows no use in `serve`; `serve`/`runNow` live in `service.go`; `newEngine` takes the lock, opens the log, recovers, in that order.
8. `api/logs` (and paths under it) is routed to `logsapi.go` before `api()` and answers 404.
9. An operator sees nothing new except the **Logs** tab in Settings (and the `folders.logs` field). Today's journal lines stay until wave 1 replaces them.
10. `git diff --name-only d9df07d..HEAD` (excluding `.plan/`) lists only paths from your Scope.

## Critical-path tests
```bash
make test-only TESTS="TestStaticFiles TestLogSettings TestLogSettingsOldFiles TestLogFolder TestEventRegistry TestFoldKey TestModelError TestLastLines TestFullNight"
make e2e-logs PART=settings
NIGHTAGENT_E2E_PORT=23840 NIGHTAGENT_E2E_VLLM_PORT=23841 NIGHTAGENT_SCREENSHOTS=$PWD/build/screenshots make e2e
make test
```
Test first: write each test of tests.md, see it fail for the right reason, then write the code. Never weaken or delete a test to make it pass.
If a critical-path test cannot pass, report it under BLOCKED.

## Conventions
- Follow the surrounding code's style, naming, comment density and error handling. Read the code you change first.
- No new dependency. No reformatting of lines you do not need. No `log.Print` added.
- Small focused files over large ones; immutable updates where the code allows.

## Commit
Commit on your branch after each of the brief's five steps (and more often when green), with the neutral author:
```bash
git add -A && GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "<type>: <description>"
```
Conventional messages (feat, fix, refactor, test, docs, chore). No real names, home folders, addresses or keys in code, fixtures or messages.
Finish with no uncommitted changes (`build/` is ignored; check `git status`).

## Progress reporting (required)
Maintain `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/base.md`.
Write it when you start, after each step or problem, and when you finish. Overwrite it each time; under 20 lines:
```
# base
STARTED: <HH:MM>
STATUS: RUNNING | DONE | PARTIAL | BLOCKED
STEP: <what you are doing now>
CHANGED: <paths so far>
TESTS: <command> -> pass|fail
NOTES:
- <decisions, assumptions, CONTRACT changes>
QUESTION: <omit unless needed>
BLOCKED: <omit unless blocked>
```
This file is the ONLY thing under `.plan/` you may write.

## Output contract
Your final message must be under 250 words, exactly this shape:
```
STATUS: DONE | PARTIAL | BLOCKED
CHANGED: <comma-separated paths>
TESTS: <each command> -> pass|fail (N passed)
NOTES: <=5 bullets — choices made, CONTRACT changes, what the next workers must know>
QUESTION: <omit unless needed>
BLOCKED: <omit unless STATUS != DONE>
```
