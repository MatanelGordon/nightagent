# Phase 1 gates: p1-queue-core

Tests and builds run only in the phase worktree in the Codespace. A checked gate
means its `CHECK` was run there after the implementation and passed.

## Test-first evidence

- [x] Every p1 test named by the phase checklist and p1 edge-case rows existed and failed for the expected missing behavior before implementation.
      CHECK: test -f queue_test.go && test -f queue_store_test.go && test -f queue_start_test.go && test -f queue_import_test.go && test -f run_graph_test.go && test -f queue_events_test.go

## Phase checklist

- [x] Queue and run-graph tests pass.
      CHECK: make test-only TESTS="TestQueue TestRunGraph"
- [x] Old and new run rules preserve the established night, crash, retry, history, and saved-control behavior.
      CHECK: make test-only TESTS="TestRunGraph TestFullNight TestCrashRecovery TestStopAfterAndRetry TestHistoryRetryInPlace TestSavedBeforeControl"
- [x] Queue invariants, immutable updates, persistence, rollback, restart recovery, and sweeping pass.
      CHECK: make test-only TESTS="TestQueueStore TestQueueCheck TestQueueSplice TestQueueLabels TestQueueLoad"
- [x] Upgrade import, hold detection, fresh-install behavior, and races pass.
      CHECK: make test-only TESTS="TestQueueImport TestNight TestFixtureNight" && make test-race TESTS="TestQueueImport"
- [x] Queue starts, by-name compatibility, live settings, snapshots, clearing, and existing workflows pass.
      CHECK: make test-only TESTS="TestQueueStart TestFullNight TestHTTPWorkflow TestPromptValidation TestRunNowFinishes TestRecurringDispatchInboxFirst TestHistoryNightWaitsBehindRerun"
- [x] Put-back and prompt enqueue behavior pass with by-name on and off; no H3 stub remains.
      CHECK: make test-only TESTS="TestEnqueuePrompt TestHistory"
- [x] Join hook wiring, preamble, harness command behavior, template, and phase-2 stubs pass.
      CHECK: make test-only TESTS="TestHarnessCommand TestHarnessStepEnvironment TestBranchInPromptAndNightNote TestQueueJoinHook TestJoinNoteStub TestQueueAPIStub"
- [x] Queue events are defined, emitted, covered, registered, and documented from the generator.
      CHECK: make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry" && make event-docs
- [x] Queue API/configuration/decisions/operations/README/changelog documentation describes the phase-1 contract and upgrade/downgrade behavior.
      CHECK: test "$(grep -c '^## Queue' docs/API.md)" -eq 1 && ! sed -n '8p;22p' docs/DECISIONS.md | grep -E 'only the order|always makes a new run' && grep -q '\*\*.*schedule_by_name' CHANGELOG.md && grep -q 'downgrade' docs/OPERATIONS.md
- [x] The complete suite and required race selection pass.
      CHECK: make test && make test-race TESTS="TestQueue TestRunGraph"

## Phase-1 edge cases

- [x] Empty queue with by-name off reports nothing scheduled and the waiting count.
      CHECK: make test-only TESTS="TestQueueStart/empty TestQueueStart/off TestQueueStart/run_now"
- [x] Splicing any entry shape preserves graph invariants and stable order across 200 seeded graphs.
      CHECK: make test-only TESTS="TestQueueSplice"
- [x] Invalid or unreadable queue state faults starts without stopping the service; taken entries are dropped on restart.
      CHECK: make test-only TESTS="TestQueueLoad"
- [x] Store crash points and failed add, replace, take, and all-or-nothing commits preserve the last committed state and prevent duplicate runs.
      CHECK: make test-only TESTS="TestQueueStore TestQueueStart/take_fails"
- [x] Prompt bytes survive stage, queue, run, and archive unchanged across 200 seeded inputs.
      CHECK: make test-only TESTS="TestQueueBytesExact"
- [x] Queue and by-name prompts merge without duplicate same-digest source files; conflicts get deterministic lanes and names.
      CHECK: make test-only TESTS="TestQueueStart/merge TestQueueImport/holds"
- [x] Fresh installs do not import; upgrades import once, leave invalid chains named, recover idempotently, and allocate free chain ids.
      CHECK: make test-only TESTS="TestQueueImport"
- [x] Keep mode repeats by-name prompts, off mode leaves them waiting, and missing config/env/live overrides behave as specified.
      CHECK: make test-only TESTS="TestQueueStart/keep TestQueueStart/off TestQueueSettings"
- [x] Old runs without `after` match the previous rule across every chain fixture and 200 seeded status graphs.
      CHECK: make test-only TESTS="TestRunGraphOldRuns"
- [x] Joins wait for all parents, propagate the root blocker, respect stop time, hold one lane, and retry only graph descendants.
      CHECK: make test-only TESTS="TestRunGraphJoinWaits TestRunGraphJoinSkips TestRunGraphSlots TestRunGraphControl"
- [x] Join preamble runs only for a new multi-parent session; retry resumes without rebuilding the note.
      CHECK: make test-only TESTS="TestQueueJoinHook"
- [x] Recurring dispatch stays independent and an empty manual start preserves the established `no runnable prompts` prefix.
      CHECK: make test-only TESTS="TestRecurringDispatchInboxFirst TestRunNowFinishes TestQueueStart/run_now"
- [x] Put back with by-name off accepts any safe Markdown name and rename uses `-2`, `-3`, and so on.
      CHECK: make test-only TESTS="TestHistoryEnqueue"
- [x] An older release ignores `.queue` and `after`; queued entries remain for the newer release.
      CHECK: grep -qi 'older release\|downgrade' docs/OPERATIONS.md

## Contracts and scope

- [x] `join_note.go` and `queue_api.go` contain only the phase-2 contract implementations, with GET `/api/queue` returning 501; no other p2, `vendor`, `web`, or `release` path changed.
      CHECK: git diff --name-only --diff-filter=ACMRTUXB | grep -Ev '^(join_note(_test)?\.go|queue_api(_test)?\.go|prompts\.go|engine\.go|engine_start\.go|engine_dispatch\.go|engine_control\.go|runner_attempt\.go|harness\.go|config\.go|server_settings\.go|nightagent_test\.go|nightagent\.example\.yaml|docker/nightagent\.yaml|server\.go|pages\.go|prompt_enqueue(_test)?\.go|history_enqueue(_test)?\.go|history_(rerun(_test)?|api)\.go|events(_test|complete_test)?\.go|queue.*\.go|run_graph(_test)?\.go|templates/join\.txt|docs/(API|CONFIG|DECISIONS|OPERATIONS|EVENTS)\.md|README\.md|CHANGELOG\.md|\.plan/scheduling/PROGRESS\.md)$' | (! grep .)
- [x] Phase-1 acceptance holds: queue state survives restart, join graph behavior is correct, every unchanged test passes, and the queue router remains a deliberate 501 stub.
      CHECK: make test-only TESTS="TestQueueLoad TestRunGraphJoin TestQueueAPIStub" && make test

## Evidence log

- RED: the complete p1 tests were synced first; `make test-only TESTS="TestQueue TestRunGraph"` failed to compile on the absent queue and graph symbols. Later sweep regressions for out-of-order splicing, missing queue state, and concurrent staging each failed before their fixes.
- GREEN: every CHECK above passed in the Codespace; `make test` and `make test-race TESTS="TestQueue TestRunGraph"` were rerun after the final cleanup-race fix.
