# Review round 2 gates: fix16-r2

- [x] Review R2.2: scheduling never queues a copy that an upload, delete or new folder made stale before the commit.
      CHECK: make test-only TESTS="TestPromptFilesSchedule"
      EVIDENCE: 2026-12-23, exit 0; files_changed_while_scheduling (upload, delete, first file) answered 201 with the stale copy first.
- [x] Review R2.3: an import never commits a prompt apart from its files or with a stale copy.
      CHECK: make test-only TESTS="TestPromptFilesImportRace TestPromptFilesWaitingImport TestQueueImport"
      EVIDENCE: 2026-12-23, exit 0; TestPromptFilesImportRace imported 1a-one.md without files (rename) and a stale copy (upload) first.
- [x] Review R2.4 and R2.5: a removal cut off at any step, or a delete whose files cannot all go, never separates a waiting prompt from its files or gives old files to a new prompt of that name.
      CHECK: make test-only TESTS="TestPromptFilesRemoval TestPromptFilesClear"
      EVIDENCE: 2026-12-23, exit 0; four TestPromptFilesRemoval cases failed first (start deleted a folder its prompt still owned; DELETE answered 400 with the prompt gone).
- [x] Review R2.6: the harness gets a checked copy of the archived files, never the archive, and a same-size change of the archive fails the attempt.
      CHECK: make test-only TESTS="TestPromptFilesHarness TestPromptFilesEndToEnd"
      EVIDENCE: 2026-12-23, exit 0; harness_edits_its_files saw "az" and archived_files_gone/same_size ran the harness first.
- [x] Review R2.7: the case-folding test fails without folding on every disk.
      CHECK: make test-only TESTS="TestPromptFilesShared"
      EVIDENCE: 2026-12-23, exit 0; with exact stems it failed at the filesSharer check, which does not depend on the disk.
- [x] Review R2.8: a test fails every time the dispatch loop reads the time before the lock.
      CHECK: make test-race TESTS="TestDispatchTimeUnderLock TestQueueJoinEndToEnd"
      EVIDENCE: 2026-12-23; 10 of 10 failed with the old read, 20 of 20 passed with the fix and 10 of 10 with -race.
- [x] Every round 2 finding has a reply; R2.1 stays open for the owner's choice of Go version.
      CHECK: jq -e 'length == 8 and all(.[]; (.id | test("^R2\\.[1-8]$")) and (.outcome | IN("fixed", "not_a_bug", "wont_fix")) and (.reply | length > 0))' ../../.wt-nightagent/.runs/overnight-2026-12-22/reviews/pr16-r2.replies.json
      EVIDENCE: 2026-12-23, exit 0.
- [x] The required critical path passes and the worktree is clean.
      CHECK: make test-only TESTS="TestPromptFiles TestPromptContext" && make test-race TESTS="TestPromptFiles TestQueue" && make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry" && make event-docs && git diff --exit-code docs/EVENTS.md && make test && test -z "$(git status --porcelain)"
      EVIDENCE: 2026-12-23 on c1079ed, the first four exit 0. The first make test failed: the whole suite hit go test's default 10-minute timeout while the Mac's load average reached 44 (every test about 1.46 times slower, none stuck; it was 4 s into TestRunGraphOldRuns). The rerun passed in 469 s with only the documented skips, and the tree was clean.

# Review round 1 gates: fix16-r1

- [x] Review R1.1: prompt-file routes and walks act on the folder that was checked, even when a parent is swapped for a link.
      CHECK: make test-only TESTS="TestPromptFilesResolve TestPromptFilesAPI TestPromptFilesStore TestPromptFilesWalk"
      EVIDENCE: 2026-12-23, exit 0; TestPromptFilesAPI/swapped_parent failed first on GET, PUT, DELETE and the walk.
- [x] Review R1.2: a queued prompt and its files come from one coherent source state during a concurrent rename.
      CHECK: make test-race TESTS="TestPromptFilesSchedule TestQueue"
      EVIDENCE: 2026-12-23, exit 0; TestPromptFilesSchedule/renamed_while_scheduling failed first (201 without files).
- [x] Review R1.3: a non-null archived files manifest cannot silently run without its directory.
      CHECK: make test-only TESTS="TestPromptFilesHarness TestPromptFilesArchiveLink"
      EVIDENCE: 2026-12-23, exit 0; TestPromptFilesHarness/archived_files_gone failed first for a missing, thinned and replaced copy.
- [x] Review R1.4: context validation compares the folders after resolving links, so a linked parent cannot hide an overlap.
      CHECK: make test-only TESTS="TestPromptContext"
      EVIDENCE: 2026-12-23, exit 0; TestPromptContext/linked_parent failed first for a linked context parent and a linked archive.
- [x] Review R1.5: prompts that map to the same files stem cannot mutate one another's attachments.
      CHECK: make test-only TESTS="TestPromptFilesShared TestPromptFilesEnqueue TestPromptFilesClear TestPromptFilesAPI"
      EVIDENCE: 2026-12-23, exit 0; all nine TestPromptFilesShared cases failed first (delete, stems that differ in case, files routes, rename, reorder, by-name clear, Put back).
- [x] Review R1.6: successful prompt-file uploads durably commit the file and newly-created directories.
      CHECK: make test-only TESTS="TestPromptFilesAPI TestPromptFilesStore"
      EVIDENCE: 2026-12-23, exit 0; TestPromptFilesAPI/durable_upload failed first with no folder synced.
- [x] Every review finding has an evidence-based reply and a per-finding commit when fixed.
      CHECK: jq -e 'length == 6 and all(.[]; (.id | test("^R1\\.[1-6]$")) and (.outcome | IN("fixed", "not_a_bug", "wont_fix")) and (.reply | length > 0))' ../../.wt-nightagent/.runs/overnight-2026-12-22/reviews/pr16-r1.replies.json
      EVIDENCE: 2026-12-23, exit 0; six findings, all fixed, each in its own commit.
- [x] The required critical path passes and the worktree is clean.
      CHECK: make test-only TESTS="TestPromptFiles TestPromptContext" && make test-race TESTS="TestPromptFiles TestQueue" && make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry" && make event-docs && git diff --exit-code docs/EVENTS.md && make test && test -z "$(git status --porcelain)"
      EVIDENCE: 2026-12-23 on 85246e5, every command exit 0 and the tree clean; make test skipped only the documented fixtures. TestQueueJoinEndToEnd/both_parents_finish had failed 13 of 30 race runs because the engine read the dispatch time before its lock; 85246e5 fixed that, 0 of 30 after.

# Phase 2 progress: p2-files-api

- [x] [p2] Prompt, queue, and history file routes satisfy the HTTP table and edge cases.
      CHECK: make test-only TESTS="TestPromptFilesAPI TestPromptFilesEndToEnd TestPromptFilesHistory"
      EVIDENCE: 2026-12-23, exit 0. Route, attachment, path, limit, retention, fake-harness and history-copy tests passed.
- [x] [p2] Prompt file writes and reads are race-clean.
      CHECK: make test-race TESTS="TestPromptFilesAPI"
      EVIDENCE: 2026-12-23, exit 0. Both staged uploads reached their body readers concurrently and the race detector stayed quiet.
- [x] [p2] Event registry, usage, coverage, and generated documentation stay synchronized.
      CHECK: make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"
      EVIDENCE: 2026-12-23, exit 0. The new write event, its causes and generated documentation agree.
- [x] [p2] The complete repository test suite passes on the Mac with only the two documented filesystem skips.
      CHECK: make test
      EVIDENCE: 2026-12-23, exit 0. The two unsupported filename fixtures skipped only on their macOS refusal errors.
- [x] [p2] Statement coverage of prompt_files_api.go is at least 85 percent.
      CHECK: make test TESTARGS="-coverprofile=build/cover.out" >/dev/null && awk -F'[: ]' 'NR>1 && $1 ~ /prompt_files_api\.go$/ {n[$1]+=$3; if ($4>0) c[$1]+=$3} END {for (f in n) if (100*c[f]/n[f] < 85) exit 1}' build/cover.out
      EVIDENCE: 2026-12-23, exit 0. The requested report measured 87.0 percent statement coverage.

Phase 2 fail-first evidence: `TestPromptFilesAPI` was run against the phase 1
stub and every route subtest answered 501. The combined API, fake-harness and
history command also failed before the route implementation; it passes above.

# Phase 1 progress: p1-files-core

The coordinator moved verification from the Codespace to the Mac after
the Codespace became unavailable. Use Node 24.3.0 and the worktree Go cache.
Browser scripts are left to the coordinator. Publishing belongs to the coordinator.

- [x] Event documentation is regenerated from the registry.
      CHECK: make event-docs
      EVIDENCE: 2026-12-23, exit 0. Regenerated locally.
- [ ] Prompt-file and context tests exist and pass.
      CHECK: make test-only TESTS="TestPromptFiles TestPromptContext"
      EVIDENCE: 2026-12-23, exit 2. macOS refused the path_length and names fixtures.
- [ ] Walk, context, and configuration contracts pass.
      CHECK: make test-only TESTS="TestPromptFilesWalk TestPromptContext TestConfigurationAndEnvironment"
      EVIDENCE: 2026-12-23, exit 2. The same two fixture setup failures.
- [x] Queue, take, by-name, clear, and full-night copies pass.
      CHECK: make test-only TESTS="TestPromptFilesSchedule TestPromptFilesTake TestPromptFilesByName TestPromptFilesClear TestQueue TestFullNight"
      EVIDENCE: 2026-12-23, exit 0 on direct and checker reruns after an intermittent failure.
- [x] Harness environment, placeholders, note, flags, presets, and validation pass.
      CHECK: make test-only TESTS="TestPromptFilesHarness TestHarnessCommand TestHarnessStepEnvironment TestHarnessPresetsMatchDocs TestHarnessValidation TestBranchInPromptAndNightNote"
      EVIDENCE: 2026-12-23, exit 0. Presets and documentation agree.
- [x] Enqueue, history, rename/delete, and HTTP regressions pass.
      CHECK: make test-only TESTS="TestPromptFilesEnqueue TestEnqueuePrompt TestHistory TestHTTPWorkflow"
      EVIDENCE: 2026-12-23, exit 0. Passed twice on the Mac.
- [x] Event registry, usage, coverage, and generated documentation pass.
      CHECK: make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"
      EVIDENCE: 2026-12-23, exit 0. Registry, generated file and causes verified.
- [x] Combined scheduling, harness, enqueue and history regressions pass.
      CHECK: make test-only TESTS="TestQueue TestFullNight TestHTTPWorkflow TestHarnessCommand TestHarnessStepEnvironment TestHarnessPresetsMatchDocs TestEnqueuePrompt TestHistory"
      EVIDENCE: 2026-12-23, exit 0. The combined regression command passed.
- [ ] Prompt files and queue paths are race-clean.
      CHECK: make test-race TESTS="TestPromptFiles TestQueue"
      EVIDENCE: 2026-12-23, exit 2. The same two fixtures failed. No race was reported.
- [ ] The complete repository test suite passes.
      CHECK: make test
      EVIDENCE: 2026-12-23, exit 2. The two walker fixtures and TestRecurringFilesPublish failed. 362 top-level tests passed.

## Fail-first evidence

Observed in the Codespace before production edits on 2026-12-23. The feature
prefix failed to compile on the missing `filesError`, `contextFolder`, and
`prepareContext` contracts. A per-test loop then ran each name separately and
observed the expected failure for `TestPromptFilesWalk`,
`TestPromptFilesSchedule`, `TestPromptFilesTake`, `TestPromptFilesByName`,
`TestPromptFilesClear`, `TestPromptFilesHarness`, `TestPromptContext`,
`TestPromptFilesEnqueue`, and `TestPromptFilesAPIStub`.

The local follow-up exposed a parent swapped for a link, a linked archive
container, an unsafe store name, empty-folder cleanup, incomplete queue
copies, an orphan rename target, a dry run writing to disk, stale environment
variables, a literal placeholder in a path, a content-type prefix and two
settings-save failures. A second review reproduced a symlink replacing a prompt
at move cleanup, adoption of an orphan folder at reorder and deletion of an
unrelated ordinary file with the folder name. Each regression test failed before
its corresponding fix. A separate failure at the archive directory sync showed
that the original commit test covered a failed queue update after a successful
run. The run now syncs the files tree before committing and the tests cover both
failure points.

## Local verification

- `TestPromptFilesWalk/path_length` cannot create a 1024-byte relative
  path plus the temporary directory prefix on macOS. The filesystem also
  refuses the invalid UTF-8 fixture in `TestPromptFilesWalk/names`. Both
  passed in the earlier Linux run. `TestPromptFilesResolve` passes the
  corresponding 1024/1025-byte and invalid UTF-8 checks without disk I/O.
- The existing `TestRecurringFilesPublish` expects the replacement directory
  to keep the setgid bit. macOS returned `drwxrwx---` instead of
  `dgrwxrwx---`. The existing `TestQueueNamesTable` skipped without
  `NIGHTAGENT_UNICODE_DATA`. No platform-specific tests were changed.
- The queue proof intermittently failed with only the end of the log visible
  in the checker. Both the direct rerun with full output and the final
  checker rerun passed. No individual failure was reproducible.
- The earlier Codespace feature and race runs passed. The first full run
  exposed the two events missing from the night fixture exemptions. The
  focused fixture and event tests passed after registration. The full
  Codespace recheck was interrupted before the coordinator moved testing
  to the Mac.
- `make test-only TESTS="TestQueue TestFullNight TestHTTPWorkflow TestHarnessCommand TestHarnessStepEnvironment TestHarnessPresetsMatchDocs"` passed. `make test-race TESTS="TestPromptFiles"`
  had the same two fixture failures as the combined race command.
- `make test TESTARGS="-coverprofile=build/cover.out"` reached 90.0% in
  `prompt_files.go`, 93.3% in `prompt_context.go` and 100% in the API
  stub before the final archive sync change. It failed on the three Mac
  fixtures above. The Makefile's separate JavaScript syntax checks passed
  with Node 24.3.0.

- `go test -mod=vendor -count=1 -coverprofile=build/prompt-files.out -run '^(TestPromptFiles|TestPromptContext|TestEveryEvent)' .` failed on the two Mac filename fixtures.
  The plan's statement counter measured 90.1% in `prompt_files.go`,
  93.3% in `prompt_context.go` and 100% in `prompt_files_api.go`.
- `go test -mod=vendor -race -count=1 -run '^(TestPromptFiles|TestQueue)' -skip '^TestPromptFilesWalk$/(path_length|names)$' .` passed. This diagnostic excludes the two unsupported
  filename fixtures. The required unfiltered race command still failed.
- `go test -mod=vendor -count=1 -run '^TestPromptFiles(Clear|Enqueue)$/(prompt_replaced_by_link|reorder_into_orphan|delete_beside_ordinary_file)$' .` and `go test -mod=vendor -count=1 -run '^TestPromptFilesTake$/commit_fails' .` each failed before the
  matching production changes and passed on rerun.

The checker returned 1. It repeated the final three checks while the evidence
lines above were being recorded. The combined regression command passed both
times. The race and full commands failed both times. Results above use the
latest run for each command, including the independent queue rerun.

## Contract reconciliation

- The scheduling worktree supplies the queue, run graph, history and Put back.
  The Go changes stay in the p1 file map. The three existing test files changed
  for the new calls or preset comparison are `harness_test.go`,
  `harnessenv_test.go` and `prompt_enqueue_test.go`.
- `TestPromptFilesWalk`, `TestPromptFilesResolve` and the store tests exercise
  path segments, depth, links, special files, file and byte limits, all seven
  refusal reasons, changing files, access modes and the sorted digest over
  100 seeded trees. The two Mac fixture failures are tracked above.
- Schedule, import, take, by-name and clear tests cover independent copies,
  name collisions, links and copy fallback, missing entries, both commit
  failures, rollback, changed originals and leftover staging directories.
  Queue rejection tests verify HTTP 422, `invalid_files`, the path and reason,
  `prompt.files_refused` and the waiting file. A by-name start uses
  `invalid_prompt`, as specified.
- Enqueue tests check the folder-first commit, conflict cleanup, Put back,
  rename, reorder and delete. History carries the step manifest. Its existing
  archive sweep removes the files with the run directory.
- Harness and context tests cover both environment variables, placeholders,
  the note before a join, opt-in folder flags, presets, live context, overlap
  on upgrade, explicit validation and retry on settings save.
- The handlers route prompt, queue and history files before the engine lock.
  `TestPromptFilesAPIStub` covers the reserved 501 response and the one binary
  PUT exception. The file endpoints and end-to-end tests belong to phase 2.
- Event cases use the existing registry and fixture extension points.
  Only `make event-docs` wrote `docs/EVENTS.md`. Configuration, presets, API,
  SSH limits, downgrade, decisions, examples, README and the bold upgrade
  warning in the changelog reflect phase 1.

## Artifact and delivery sweep

Checked the tracked diff and untracked files, callers of `stepEnv` and
`enqueuePrompt`, harness preset recipes and both configuration examples.
The distribution already includes the templates directory. No UI, vendor,
release, dependency, other plan, branch or commit changes. The only new
conditional skips are for unsupported FIFO and socket fixtures. Both ran
on this Mac. Browser scripts are left to the coordinator.
