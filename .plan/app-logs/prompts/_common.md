
## Rules, environment and reporting (the same for every worker of this plan)

**Read first:** `.plan/app-logs/workers.md` — "Rules for every worker" and your brief; `.plan/app-logs/plan.md` — "Background", "Contracts" and **Amendments** (the operator's answers and later corrections override older text); the sections of `spec.md`, `events.md` and `tests.md` that your brief names. They are inside your worktree and READ-ONLY. Then read the code you will change: `base` has already built the registry (`events.go`), the test tools (`eventtest_test.go`: `captureEvents`, `addEventCases`, `TestEveryEvent`, `wantFolds`), the first bodies of `eventlog.go` and `scrub.go`, `service.go`, `webassets.go`, `logsapi.go` and the signatures of the plan. Use them; do not re-invent them.

**What `base` left for you** (from its report; read the code for the rest):
- Event cases: `var _ = addEventCases(eventCase{event: "step.failed", variant: "cutoff", cause: func(t *testing.T, got *capturedEvents) {…}})`; `got.all()`, `got.named(event)`, `got.waitFor(event, timeout)`. `TestEveryEvent` runs them as `event/variant`.
- The journal writes to `io.Discard` during tests (`eventtest_test.go` `init`); a test that reads the journal sets `events.journal` itself and puts it back.
- Added beside the plan's signatures (no contract changed): `*startError`, `modelError{Endpoint, Status, Message}`, `modelReply{text, finish, usage}`, `reportModel.ask`, `gitError`/`failedGit`, `engine.startLoop`, the engine fields `mode`, `opened`, `previous`.
- `newEngine` and `shutdown` already close the log with `service.failed` / `service.stopped`; every `transition` still passes a nil event until `log-runs` names them. `lastLines` exists with tests but has no caller yet.
- Some existing tests keep two engines open at once, so `events.open` can come twice before `close`.
- Browser parts of `make e2e-logs` are `scripts/e2e-logs-<part>.cjs` exporting `{settings, run(t)}`; the head of `scripts/e2e-logs.cjs` documents `t`. `webassets.go` serves `web/` by extension through the `assetKinds` table (type, cache, policy).

**Test first.** Write the tests of `tests.md` for your brief, see each fail for the right reason, then write the code. Never weaken, skip or delete a test to make it pass. No test that uses the log may call `t.Parallel`.

**Environment.**
- Go: the system `go` (1.27.5); CI uses 1.26.11. `go.mod` is language 1.21: no range-over-int, no range-over-func, no packages newer than Go 1.21. No new dependency (GOPROXY is off, modules are vendored).
- `make test-only TESTS="TestA TestB"` runs Go tests by name prefix; `make test-race TESTS=…` with the race detector; `make test` runs everything (~2 minutes) — run it once before you report.
- Browser tests: `export NIGHTAGENT_PLAYWRIGHT=~/.hermes/hermes-agent/node_modules/playwright-core NIGHTAGENT_SCREENSHOTS=$PWD/build/screenshots`. Never let a test rewrite `docs/screenshots/`. `make e2e` needs `NIGHTAGENT_E2E_PORT` and `NIGHTAGENT_E2E_VLLM_PORT` from your port block (port 18991 is taken on this machine). The browser tests see a changed `web/` file only after `make build` (the make targets do it).

**When a contract is wrong** (workers.md): an entry in `events.go` for one of your own events — change it and name it in the report. Anything else — use the smallest way round, mark it `CONTRACT` in the report, go on.

**Commit** after each step that leaves your tests green, with the neutral author, conventional messages, no real names, home folders, addresses or keys anywhere:
```bash
git add -A && GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "<type>: <description>"
```
Finish with no uncommitted changes. Your branch's diff against its start must touch only your Scope.

**Progress reporting (required).** Overwrite your status file `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/<slug>.md` when you start, after each step or problem, and at the end (under 20 lines):
```
# <slug>
STARTED: <HH:MM>
STATUS: RUNNING | DONE | PARTIAL | BLOCKED
STEP: <now>
CHANGED: <paths so far>
TESTS: <command> -> pass|fail
NOTES:
- <decisions, CONTRACT changes>
QUESTION: <omit unless needed>
BLOCKED: <omit unless blocked>
```
It is the only file under `.plan/` you may write.

**Output contract.** Do not echo file contents, diffs or logs. Your final message, under 250 words:
```
STATUS: DONE | PARTIAL | BLOCKED
CHANGED: <paths>
TESTS: <each command> -> pass|fail (N passed)
NOTES: <=5 bullets — choices, CONTRACT changes, what others must know, numbers asked for (e.g. BenchmarkEmit)>
QUESTION: <omit unless needed>
BLOCKED: <omit unless STATUS != DONE>
```
