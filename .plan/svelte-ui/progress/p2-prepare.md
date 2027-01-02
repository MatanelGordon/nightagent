# p2-prepare

- [x] Prompts Queue uses today's API, groups chains, edits Markdown/front matter, and provides Waiting/History/Add slots.
- [x] Schedules list, detail, creation and editing preserve previews, ETags, conflicts, errors and draft warnings.
- [x] Reports renders real runs and report documents in the responsive three-pane layout.
- [x] Settings renders every machine-wide section, with History/Sources slots, masked secrets, tests and floating save bar.
- [x] Page components cover loading, empty, error, keyboard, ARIA and destructive confirmation behavior in Vitest.
- [x] Area browser suites retain a counterpart for every applicable legacy assertion under `/night/` and real CSP.
- [x] Codespace checks pass: UI check/tests, Go tests, area browser suites and size budget.

## NOTES

- The approved scheduling amendment supersedes prompt reordering and filename-derived chain behavior. Queue is read-only and chain assignment is deferred to `p2-schedule-ui`.
- Shared UI components and the API client are imported as-is; page-local behavior stays within the owned page folders.

## BLOCKED

- None.
