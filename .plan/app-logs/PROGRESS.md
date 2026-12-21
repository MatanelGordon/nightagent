# Progress: app-logs

**Status:** complete
**Branch:** `feat/app-logs` in `_worktrees/nightagent-logs`, from `d9df07d` (PR 2 with `main` merged in, not pushed by its session yet)
**Workers:** worktrees under `_worktrees/.wt-nightagent-logs/<slug>`, branches `sa/<slug>`, made with `wt.sh` from this worktree

## Environment
- Linux Go toolchains for `make dist`: `build/toolchains` of this worktree (downloaded and checked 11:40).
- Version is 0.2.0 in config.go, README and CHANGELOG since 11:42.
- Go: the system `go` (1.27.5 since 2026-12-19). Go 1.21.1 builds test binaries that this macOS refuses (`missing LC_UUID`). CI uses 1.26.11; `go.mod` stays at language 1.21.
- Browser tests: `NIGHTAGENT_PLAYWRIGHT=~/.hermes/hermes-agent/node_modules/playwright-core`. Port 18991 is held by an ssh forward of a Lima VM of another session, so every run sets `NIGHTAGENT_E2E_PORT` and `NIGHTAGENT_E2E_VLLM_PORT` from its own block (this worktree: 25210-25219).
- Nemotron: `CODEX_HOME=$HOME/.ori-codex ori codex --model nvidia/nemotron-3-ultra-550b-a55b:free`. Free models: 20 requests a minute, 1000 a day for this key.

## Baseline at d9df07d (before any change)
- `make test`: 136 top-level Go tests pass (74 s with Go 1.26.11).
- `make e2e`: passes on ports 25210/25211 ("Browser workflow, recurring prompts and 27 desktop/phone screenshots passed").

## Phases
| Wave | Worker | Tool | Worktree | State |
|---|---|---|---|---|
| 0 | base | Claude subagent | | **merged** 03:20 (d89788f): 154 Go tests, `make e2e`, `e2e-logs PART=settings` pass in its worktree; no contract changed |
| 0' | recorder (page-samples step 2: the four `*-tools.jsonl` recorded in the VM) | Claude subagent | Lima VM `nightagent-logs` (made for this plan) | **merged** 02:45: all four recorded (claude-code 2.1.353, codex 0.179.0, copilot 1.0.129, pi 1.10.0); shapes in `gates/record-tools.md` |
| 0' | standins2 | Claude (after two failed Nemotron tries) | | **merged** 04:35: fake-vllm in five files ≤ 219 lines, 18 subtests; SLOW checked by hand for 60 s |
| 1 | log-writer | Claude | | **merged** 04:05: 74 tests incl. race clean; BenchmarkEmit 21-35 µs; coverage eventlog 94 %, scrub 98.9 %; split into 7 files ≤ 285 lines on request. `log.write_resumed` is written at every level; run/step/schedule names are scrubbed too (A7) |
| 1 | log-runs | Claude | | **merged** 04:30: 196 tests and subtests, race clean, steplog 89.9 %. Merge clashes fixed by the coordinator (`removal` → `outputRemoval`, test helper `one` → `oneAbout`, duplicate `lockedBuffer`), and the settings part closes its pages before a restart. Merged branch: 180 Go tests, `make e2e` green |
| 1b | log-tidy (same agent) | Claude | | **merged** 05:25: `emitFrom(skip)` so step records name their caller; a leak fixed (a private key whose BEGIN line fell out of the kept lines was in `harness.test_failed`); engine/runner/report and their tests split, every file < 500 lines. Merged branch: 194 Go tests |
| 2 | log-join | Claude | | **merged** 05:55: 8 completeness and night tests (each of the four checks shown failing by hand), race step in CI, docs (LOGS, EVENTS generated, MIGRATION with the week of step output). Coordinator: CONFIG says `folders.logs` must go too before 0.1.1. **Part 1 is complete on the branch.** |
| 3 | page-reader | Claude | | **merged** 06:55: 20 tests, race clean, 85.8–99.1 % per file; range.jsonl regenerated with sessions (674 rows, `-update` on TestLogRangeFixture); digest ~100 MB/s; Follow over ten 40 MB sessions reads 5 MB |
| 3 | page-chat | Claude | | **merged** 07:35: 7 TestLogChat* and the chat events; chat part 4 runs in a row; coverage logschat 94.5 %, logschat_call 95.9 %; script split into 4 files ≤ 386 lines sharing `logsChatParts`; registry 71, EVENTS.md regenerated |
| 3 | page-list | Claude | | **merged** 08:05: split into 6 web files ≤ 397 lines (`logsListParts`) and 7 test files; coordinator added its CONTRACT line to the sql part. Under load (all five parts at once) its keyboard flow fails at 390 px; alone it passes → `list-fix` (same agent, `.wt-nightagent-logs/list-fix`, ports 27790-27799) running |
| R1 | review round 1 | 4 Claude + Nemotron | snapshot 1054ab5 | **done** 09:00: 64 findings (security 8, core 6, calls 9, page 32, nemotron 9): 1 CRITICAL (page-1), 14 HIGH. Rejected with reasons: nemotron-1 (the template is read per call by design, spec 9.5), nemotron-8 (6.1 cuts the longest field), nemotron-9 (`fs.ValidPath` already refuses `..`) |
| 3b | list-fix | Claude | | **merged** 09:20: two page bugs found under load: a 24 h range could become Custom and lose Follow; Show as SQL could use the filter before a pending search. Fixed with tests that fail without them; all five parts 3× in a row |
| F1 | fix-calls, fix-log, fix-reader | Claude | | **merged** 10:00–10:40: every finding of their briefs fixed with a test (see their reports in `agents/`); coordinator fixed a flaky report test (it raced `report.incomplete`, 60 runs green now) |
| F1 | fix-page | Claude | | **merged** 11:05: all its findings but part of page-6 (see round1.md); found Stop dropping rows before 1 MB. Coordinator: the chat's Stop test now times from the page's click; all eight parts 3× in a row |
| R2 | review round 2 | 5 Claude + Nemotron | snapshot f32f4ab | **done** 12:15: 48 findings — server 6 (1 CRITICAL), security 7 (2 HIGH), log 7, browser 10 (3 HIGH), docs 15 (1 HIGH), nemotron 3 (1 HIGH). Round 1's security fixes confirmed by both. Rejected: docs-14 (loopback address in screenshots). Done already: docs-15 (version) |
| F2 | fix2-reader, fix2-core, fix2-browser, fix2-docs | Claude | | **merged** (resumed after the usage limit): every finding of round 2 fixed with a test except docs-14 (rejected); coordinator closed the last gap of security-1 in the digest (`TestScrubStreamsReaders` with a plain line between). Round 2 closed in `reviews/round2.md` |
| PR2 | merge of `origin/feat/recurring-prompts` (446aee2) | coordinator | | **merged**: PR 2 moved on (Node instead of goja, the installer brings Node, older runs are followed). Conflicts in runner.go, check-dist.sh, docs/README.md, two Settings pictures resolved; the schedule event tests now use Node scripts; two hints speak of Node and AFTER. 289 Go tests and `make e2e` (9 parts) green |
| R2v | verification of round 2's CRITICAL and HIGH | Claude + Nemotron | | Nemotron (`nemotron-3.5-super-vl`, after `nemotron-3-ultra` answered 400 twice): all 8 FIXED (browser ones by reading). Claude: 6 FIXED, 2 NOT FIXED + 1 new HIGH → fix3-reader (kept key state, long secrets) and fix3-browser (partial sessions, non-JSON raw answers) **merged** at a7348e1. Claude verifier re-checking on `.wt-nightagent-logs/verify2` |
| V | vm-check | Claude | | **merged** 12:55 (scripts and RESULTS.md in `gates/vm/`): `make dist` 0.2.0 with Go 1.26.11; offline check PASS (network cut with `unshare --net`); checks 1–5 PASS; check 6 FAIL by a bug older than this work (F1: after `run-now` as root, run.json is root's 0600 and `recover` fails, so systemd restarts the service forever) — not fixed here, named in the PR; F2 (MIGRATION.md and the 0.1.1 zip in `release/`) sent to fix2-docs |
| 4 | page-join | Claude | | **merged** 10:45: night part (fails only on defect A until fix-page), TestLogSecrets (found defect B: a private key on stderr leaked into raw lines and the ZIP — fixed by the coordinator with a unit test), packaged check lines, docs, screenshots (Settings pictures retaken without a home folder). Merged branch: 260 Go tests |
| 3 | page-sql | Claude | | **merged** 07:20: sql part 5 runs in a row; CONTRACTs: e2e.cjs empty-area check (relaxed by the coordinator, also the frame part's "0 rows" under a base path), no `logsPage` call to bring a part to the front without input (Show in list clicks the List tab) |
| 1 | log-service | Claude | | **merged** 04:05: 328 tests and subtests pass; `log` kept only for `http.Server.ErrorLog` and terminal commands (TestNoOtherLogging must allow `main.go` usage and command errors, `service.go` serverLog). CONTRACT: `resultHasPage` is called only from `recover`, so no `request.failed` there |
| 1 | page-frame | Claude | | **merged** 05:05: vendored files match every checksum; `e2e-logs PART=frame` passes all 9 steps. Its CONTRACT patch applied by the coordinator (`TestLogsAPIRoute` expects real answers; the settings part knows the 3 chat settings). `session.*` live in `sessionEvents`, apart from `eventList` (69). Merged branch: 192 Go tests, `make e2e` with frame and settings green |
| 1 | page-samples | Claude | | **merged** 06:20 (3d73c8f): 416 records, 5 runs, 14 step logs of all four harnesses, generator `testdata/logs/make-night.py`; tests split into 9 files ≤ 376 lines. Clash fixed: log-join's `nightRecord` → `nightEntry` |

## Notes for the digest (page-reader) from the recorder
- Copilot: a failing command still has `success:true`; only `toolTelemetry.metrics.exit_code`, `shell_error_category: command_nonzero_exit` and the content's end show it.
- Claude: a failure has `is_error:true`, and `tool_use_result` is then a string.
- Codex: the command is `/bin/bash -lc '…'`, no call id; item numbers restart per session; `item_0` is a model-metadata `error` item.
- Pi: a failure has `isError:true` and `structuredContent.exit_code`; each message repeats in `message_start`, `turn_end`, `agent_end`.

## Open items for later workers
- Known issue for the PR (not fixed, older than this work): `run-now` as root leaves `results/<run>/.state/run.json` owned by root with mode 0600; the service then cannot recover it and restarts every 5 s (VM check 6, F1).
- VM check 7 (Firefox and Safari) was not run: the tests use Chromium. Ask the operator.
- docs/MIGRATION.md still says all three zips are called `nightagent-0.1.1.zip` (the "name trap", `ZIP=` lines ~251, ~574): the new one is `nightagent-0.2.0.zip` and prints 0.2.0. Fix with the docs findings of round 2.
- Review finding to raise: `secretKey` (`settingsmerge.go`) matches `auth` inside `GIT_AUTHOR_NAME`, so the scrubber hides an author name such as "NightAgent" in every record when the service's environment has it. The tests also read the real environment (they failed with `GIT_AUTHOR_NAME=NightAgent` exported). Never export the commit identity in a shell that runs tests.
- **Before the push:** two commits carry the account's name instead of the neutral author: `1c39267 docs: name the recorder's worktree` (coordinator) and `b433a1c style: format the reader's tests` (page-reader). Rewrite their author and committer once, after the last merge, over `d9df07d..feat/app-logs` (e.g. `git filter-branch --env-filter` that changes only those), then check with the gate. Not earlier: running workers' branches contain them.
- `testdata/logs/make-night.py` writes the records-only `range.jsonl`; after running it, run `go test -run TestLogRangeFixture -update`.
- `range.jsonl`: page-samples writes it for app=1 only; page-reader regenerates it with `app=1&steps=all` (`-update` on `TestLogRangeFixture`), so list and chat test against records and sessions together.
- VM checks 1-6 and `make offline-check` run once at the end, for both parts together (one pull request).
- The step page does not show `step.output` (cut or removed) yet (spec 7.3): `web/app.js`, after page-frame; give it to page-list or page-join.
- `TestNoOtherLogging` (log-join) must allow: `main.go` usage text and terminal command errors, `service.go` `serverLog` for `http.Server.ErrorLog`.
- Workers of one package clash on top-level names (types and test helpers). Merges are checked with `go vet` at once.

## Problems
- 2026-12-21: the Mac's swap was full (20 GB) with three VMs; browser runs froze for minutes. Stopped this plan's VM `nightagent-logs` (start it again for VM check 1 after the MIGRATION changes).
- 2026-12-19 ~13:00: the weekly Claude usage limit stopped all four round 2 fix workers; they were resumed after the reset (2026-12-21).
- 2026-12-19: the worker convention `HANDOFF.md` collides with the project's own `HANDOFF.md`. Briefs now use `WORKER-HANDOFF.md`.
- 2026-12-19: Nemotron reported DONE over placeholder code with tests that did not check it. Every Nemotron result is read line by line before merging.
- 2026-12-19: Go 1.21.1 test binaries abort on this macOS. Solved by the user's update to Go 1.27.5.
- 2026-12-19: port 18991 taken by an ssh forward. Solved by own ports per run.

## Tool per worker
Weight *highest* (base, log-writer, page-frame, page-chat) and the subtle *high* ones (log-runs, log-service, page-reader) go to Claude subagents; the others (standins, page-samples, page-list, page-sql, parts of the joins) to Nemotron, with Claude or the coordinator taking over a brief whose tests do not pass after one return. At most four at once, at most two with browser tests.

## VM
`nightagent-logs` (Lima, Ubuntu 24.04 arm64, 2 CPUs, 2 GiB), made 2026-12-19 for the recordings and the VM checks. The VMs `nightagent-check` and `nightagent-pages` belong to other sessions and are not touched. Delete with `limactl delete -f nightagent-logs` when the plan is complete.

## What shipped
Both parts on `feat/app-logs`: the log (71 events, files, rotation, removal, hidden secrets, step logs with times, limit and a week of keeping) and the Logs page (range, list, SQL with SQLite and Monaco, chat). Release `release/nightagent-0.2.0.zip`. Two review rounds and a verification, every finding closed (`reviews/round1.md`, `round2.md`, `round2-verify-*.md`). 22 of 23 gates pass; the last is the pull request's check on GitHub.

## Left on purpose
- VM check 6 fails because of a bug older than this work (root's run.json after `run-now` as root); named in the pull request.
- A24 (the ten questions against a real vLLM) and VM check 7 (Firefox, Safari) need the operator.

## After the pull request (2026-12-21)
Pull request #5 is open and "Unit tests" passed on 00f9e66. The operator then asked for the release to carry the tools to change its code on the machine (plan.md, Amendments): commit 4978bee adds `test.sh`, `dev.sh` and `install.sh --program`, with a part of `check-dist.sh` that proves them. Review: `reviews/tweak-claude.md`.

The review found 1 critical, 4 medium and 7 low; all fixed (`reviews/tweak-claude.md`, Outcomes). The VM runs also found a timing-dependent test of pull request 2 (`TestRecurringScriptFailures`), now fixed. The final zip `02f32c9aed75` passed `offline.sh` and is in `release/`. A full gate run under heavy load (other sessions) found the chat browser part asking the stand-in model before it listened; the harness now waits for it.

## Resume here
#2 and #4 were squash-merged into `main`. `feat/app-logs` (#5) merged #2's last commit and `main` (`98f72df`, "Unit tests" green, mergeable). `feat/release-dev-tools` (#6) holds the tools to change the code, and no stand-ins for Claude or vLLM (at the operator's word). It merged #5's update, and its zip `322edfc8bd7f` passed `offline.sh`. All 24 gates passed; `make e2e` failed once at a load of about 90 and passed again at normal load. A24 ran once against Qwen on OpenRouter: 6 of 10 (`gates/a24-qwen.md`). Merge order: #5, then #6. Still with the operator: the home-folder paths in 12 files of `.plan/app-logs/` that #5 pushed, VM check 7, and the old run-now-as-root bug.
