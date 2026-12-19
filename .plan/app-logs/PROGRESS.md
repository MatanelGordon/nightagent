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
| 0 | base | Claude subagent | | not started |
| 0' | stand-ins (page-samples steps 1 and 5) | Nemotron | | not started |

## Problems
- 2026-12-19: Go 1.21.1 test binaries abort on this macOS. Solved by the user's update to Go 1.27.5.
- 2026-12-19: port 18991 taken by an ssh forward. Solved by own ports per run.

## Resume here
Commit the plan, dispatch `base` (Claude) and the stand-ins (Nemotron).
