# Progress: app-logs

**Status:** executing
**Branch:** `feat/app-logs` in `_worktrees/nightagent-logs`, from `d9df07d` (PR 2 with `main` merged in, not pushed by its session yet)
**Workers:** worktrees under `_worktrees/.wt-nightagent-logs/<slug>`, branches `sa/<slug>`, made with `wt.sh` from this worktree

## Environment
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
| 0' | standins | Nemotron, 2 iterations | dropped | failed review twice; redone by `standins2` (Claude, `.wt-nightagent-logs/standins2`, running since 03:50) |
| 1 | log-writer | Claude | | **merged** 04:05: 74 tests incl. race clean; BenchmarkEmit 21-35 µs; coverage eventlog 94 %, scrub 98.9 %; split into 7 files ≤ 285 lines on request. `log.write_resumed` is written at every level; run/step/schedule names are scrubbed too (A7) |
| 1 | log-runs | Claude | `.wt-nightagent-logs/log-runs`, ports 29890-29899 | running since 03:22 |
| 1 | log-service | Claude | | **merged** 04:05: 328 tests and subtests pass; `log` kept only for `http.Server.ErrorLog` and terminal commands (TestNoOtherLogging must allow `main.go` usage and command errors, `service.go` serverLog). CONTRACT: `resultHasPage` is called only from `recover`, so no `request.failed` there |
| 1 | page-frame | Claude | `.wt-nightagent-logs/page-frame`, ports 27700-27709 | running since 03:22 |
| 1 | page-samples | Nemotron | | waits for standins2 (both own `logsfixtures_test.go`) |

## Notes for the digest (page-reader) from the recorder
- Copilot: a failing command still has `success:true`; only `toolTelemetry.metrics.exit_code`, `shell_error_category: command_nonzero_exit` and the content's end show it.
- Claude: a failure has `is_error:true`, and `tool_use_result` is then a string.
- Codex: the command is `/bin/bash -lc '…'`, no call id; item numbers restart per session; `item_0` is a model-metadata `error` item.
- Pi: a failure has `isError:true` and `structuredContent.exit_code`; each message repeats in `message_start`, `turn_end`, `agent_end`.

## Problems
- 2026-12-19: the worker convention `HANDOFF.md` collides with the project's own `HANDOFF.md`. Briefs now use `WORKER-HANDOFF.md`.
- 2026-12-19: Nemotron reported DONE over placeholder code with tests that did not check it. Every Nemotron result is read line by line before merging.
- 2026-12-19: Go 1.21.1 test binaries abort on this macOS. Solved by the user's update to Go 1.27.5.
- 2026-12-19: port 18991 taken by an ssh forward. Solved by own ports per run.

## Tool per worker
Weight *highest* (base, log-writer, page-frame, page-chat) and the subtle *high* ones (log-runs, log-service, page-reader) go to Claude subagents; the others (standins, page-samples, page-list, page-sql, parts of the joins) to Nemotron, with Claude or the coordinator taking over a brief whose tests do not pass after one return. At most four at once, at most two with browser tests.

## VM
`nightagent-logs` (Lima, Ubuntu 24.04 arm64, 2 CPUs, 2 GiB), made 2026-12-19 for the recordings and the VM checks. The VMs `nightagent-check` and `nightagent-pages` belong to other sessions and are not touched. Delete with `limactl delete -f nightagent-logs` when the plan is complete.

## Resume here
Wave 1 runs (four Claude workers, filled prompts in the scratchpad; templates in `prompts/`, `_common.md` appended). When the first one finishes, start `standins2` (Claude, brief `prompts/standins.md` from scratch on a fresh worktree), then `page-samples`. Merge order of wave 1: log-writer, log-runs, log-service, then page-frame; `make test` and `make e2e` after each merge.
