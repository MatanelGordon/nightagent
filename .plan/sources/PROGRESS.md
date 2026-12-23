# Gates: sources phase 1, p1-core

- [x] Source contracts, registry, shared types and errors compile and vet cleanly.
      CHECK: go vet ./...
      EVIDENCE: 2026-12-23, `TestSourceRegistry` passed and `go vet ./...` exited 0.
- [x] Source configuration parses, validates and applies environment overrides, and Settings saves preserve the top-level source list.
      CHECK: make test-only TESTS="TestSourceConfig TestSettingsKeepSources"
      EVIDENCE: 2026-12-23, the exact CHECK passed.
- [x] The folder kind passes the source contract while default-only prompt validation and full-night behavior remain unchanged.
      CHECK: make test-only TESTS="TestSourceContract TestSourceFolder TestPromptValidation TestFullNight"
      EVIDENCE: 2026-12-23, the exact CHECK passed.
- [x] Output publication is queued at step and report completion, and moving the prompt-list handlers does not change the HTTP workflow.
      CHECK: make test-only TESTS="TestQueuePublish TestHTTPWorkflow"
      EVIDENCE: 2026-12-23, the exact CHECK passed.
- [x] The test-only memory kind passes the same source contract.
      CHECK: make test-only TESTS="TestSourceContract"
      EVIDENCE: 2026-12-23, the exact CHECK passed for both folder and memory kinds.
- [x] Re-enqueue obeys binding decisions X1 and X4.1, including prompt files, and the existing dynamic event registry remains complete.
      CHECK: make test-only TESTS="TestEnqueuePrompt TestEveryEvent TestEventRegistry"
      EVIDENCE: 2026-12-23, the exact CHECK passed.
- [x] Waiting-file listing and scheduling work for the inbox and a memory source without holding the engine lock during source I/O.
      CHECK: make test-only TESTS="TestSourceWaiting TestQueueAPI"
      EVIDENCE: 2026-12-23, the exact CHECK passed.
- [x] The source route stub, polling, CLI validation, diagnostics, configuration docs and generated event docs are complete.
      CHECK: make event-docs && git diff --exit-code docs/EVENTS.md
      EVIDENCE: 2026-12-23, the exact CHECK passed after staging the generated document.
- [x] The complete Phase 1 gate passes and dependency files remain identical to the prompt-files base.
      CHECK: make test && make test-race TESTS="TestEventLog TestStepLog TestSource" && test -z "$(gofmt -l $(git ls-files '*.go' | grep -v '^vendor/'))" && go vet ./... && make event-docs && git diff --exit-code docs/EVENTS.md && git diff --exit-code origin/feat/prompt-files -- go.mod go.sum vendor
      EVIDENCE: 2026-12-23, the exact CHECK exited 0; the full suite and selected race suite passed, formatting and vet were clean, generated event docs matched, and dependency files were unchanged.

## NOTES

- The worktree starts at `origin/feat/prompt-files` (`f105d4d`), which already contains history, scheduling and prompt files.
- History already owns `prompt.Source`, `prompt.File`, `step.Source`, `step.File`, `step.sourceFile`, `engine.enqueueMu`, `errSourceUnavailable`, and `registerEventLines`; Phase 1 consumes those definitions and does not duplicate them.
- Binding decisions X1 and X4.1 override the older redirect prose: an unknown, disabled or read-only source returns `errSourceGone`; there is no `source.redirected` event.
- Prompt files extend `enqueuePrompt` with its landed `files string` argument. Folder and memory sources implement `promptFilesStore`, so scheduling and put-back keep their files.
- The original file map predates prompt files. Its landed `folderFiles` implementation in `prompt_files.go` gains only an optional root and limits so configured folder sources can reuse the inbox file-store contract without changing default behavior.
- The landed `effectiveWith` already has a `contextSet` argument. Its smallest compatible extension adds the source list after that argument instead of removing prompt-files behavior.
- The final dependency check compares with `origin/feat/prompt-files`, as required by this worker brief rather than the older plan's `main` comparison.
- The implicit/default waiting-file read keeps scheduling's landed error distinctions for links, folders, pipes, oversized files and in-place edits; configured sources use the new bounded source contract.
- Source settings live outside the section map already served by the landed Settings UI, so Phase 1 preserves and reopens them but leaves editing and masking to Phase 2's dedicated sources API.

## QUESTION

- Confirm after review that Phase 2 should keep the prompt-files-compatible `effectiveWith(path, stored, contextSet, sources)` signature introduced here.
