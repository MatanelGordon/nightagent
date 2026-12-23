# p2-logs-list progress

- [x] `web/src/logs/page/LogsPage.svelte` creates `createLogsEngine()`, loads API metadata and ranges, and mounts the compatibility hooks.
- [x] The approved time bar, D13 source toggles, filters, virtual list, details sheet, downloads, Follow, partial-load notices, and responsive empty/error/loading states are implemented.
- [x] The List/SQL view switch and floating Ask launcher leave integration slots named `sql` and `ask`; no SQL/Ask implementation is imported.
- [x] Components have Testing Library coverage for source invariants, filters, virtual-grid keyboard behavior, ARIA, details actions, slots, and empty/error/loading states.
- [x] Owned browser flows are adapted for Svelte shell footholds, D10, D13, the floating Ask panel, the new action labels, and base-relative downloads without deleting their behavioral assertions.
- [ ] Production routes render the page and the real-service browser suites pass (blocked below).
- [x] `npm --prefix web run check && npm --prefix web test`, `make ui && make test`, `make ui-check`, and the shell/CSP `make e2e` gate pass in the Codespace.
- [ ] Owned real-service browser parts pass (the frame reaches the placeholder route and fails because `logsDB` is not installed; blocked below).

## Notes

- Slot contract for p2-logs-sql-ask: `page.mount('sql', element, frame)` targets `[data-slot="sql"]`; `page.mount('ask', element, frame)` targets `[data-slot="ask"]`.
- The time-zone name appears only inside the clock popover. The persistent summary and list contain no zone name.
- The details action row uses quiet icon actions and compact segmented narrowing, matching the approved sketch.

## Blocked

- The phase-1 route wrappers are placeholders and are outside this owner's allowlist. `web/src/pages/logs/LogsPage.svelte:1-2`, `LogsRunPage.svelte:1-2`, and `LogsStepPage.svelte:1-2` must import/render `web/src/logs/page/LogsPage.svelte`; until that happens `#logs`, `#logs/run/<id>`, and `#logs/step/<run>/<step>` cannot exercise this implementation or install `logsDB`/`logsPage`.
