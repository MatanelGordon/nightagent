# Progress: history

**Status:** H1, H2 and H4 merged into `feat/history`; H3 replaced by scheduling's Add dialog (stub removed)
**Branch:** `feat/history`, from `643adaf` (D11 `feat/machine-wide` plus the two plans)

## Baseline at 643adaf (before any change)
- `make test` passes in the Codespace (Go 1.27.3 with `GOTOOLCHAIN=local`, about 105 s).
- `go.mod` is language 1.21: no `range` over an integer, no `math/rand/v2`.
- `registeredEvents` in `events_test.go` has 72 lines (the plan said 71; D11 added `settings.key_removed`).

## Phases
| Package | Worker | State |
|---|---|---|
| H1 record | p1-h1-record | **done**: records, settings, read API, `enqueuePrompt` (inbox body), stubs, the in-place refusal (X3), events, docs. `make test` green in the Codespace. |
| H2 retention | p2-h2-retention | **merged** into `feat/history` |
| H3 run again | p2-h3-run-again | **replaced** by scheduling's Add dialog (`POST /api/queue` with `history`); stub, route and test removed |
| H4 put back | p2-h4-enqueue | **merged** into `feat/history`: makes a waiting file again |

## What phase 2 gets from H1 (do not edit; report a wrong one)
- Types: `rerunOf`; `prompt.Source`, `prompt.File`, `prompt.RerunOf`; `step.Source`, `step.File`, `step.RerunOf`, `step.sourceFile()`; `run.Trigger`, `run.Archive` (`*outputState`); `e.enqueueMu`.
- `writeRun(…, by)` records `Trigger`, `Source`, `File`, `RerunOf`, and `Digest` for recurring runs and reruns. `createRun(…, "rerun")` writes `run.started` with `trigger: rerun` and `rerun_of`.
- `unfinishedInbox` skips `Trigger == "rerun"`.
- `history.go`: `historySince`, `historyRemovesAt`, `archivedPath`, `historyItem` (400, 404, 410 `prompt_removed`, 410 `prompt_missing`, or a share error), `historyPrompt`; `historyStep` finds a step without reading its copy; `openArchived` is the hook that opens copies.
- `history_api.go`: `historyRef`, `historyHandler`, the router. A handler that writes its own status (H3's 201) returns `(nil, nil)`.
- `prompt_enqueue.go`: `enqueuePrompt(ctx, sourceID, name, raw)` with `errPositionTaken`, `errSourceGone`, `errSourceUnavailable`, `fs.ErrExist`, `wrongInput`. The caller must not hold `e.mu`. It records no event: H4 writes `prompt.enqueued` and `prompt.enqueue_failed`.
- `engine_control.go` already refuses in-place retry and rerun of a run with `Archive` set, and of a step whose copy is missing (`TestHistoryRetryInPlace`). H2 does not edit that file.
- Tests: `history_fixtures_test.go` has `historyInboxPrompt`, `finishedHistoryRun`, `historyCall`, `archiveBytes`, `countArchiveOpens`. Event lines go through `registerEventLines` in each package's own `*_events_test.go`.
- Stubs to replace: none left: H2 filled `removeOldPrompts`, H4 filled `historyEnqueue`, and the `historyRun` stub with `TestHistoryRunStub` is removed.

## Notes for the seam with the sources plan
- `TestEnqueuePromptInbox` is the contract test every body must pass. Its subtest `unlocked` holds the first use of `ctx` and takes `e.mu` there, so a body must copy the settings before it looks at `ctx`.
- `TestEnqueuePromptFolder` tests this body's folder write through the hook `linkPrompt`. A body that drops the hook drops or moves that test with it.
- `enqueuePrompt` treats only `""` as the inbox; `"default"` is the sources plan's to add.
