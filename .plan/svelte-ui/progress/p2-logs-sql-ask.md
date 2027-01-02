# p2-logs-sql-ask progress

- [x] SQL and Ask component tests cover keyboard, ARIA, empty, error and loading states.
      CHECK: npm --prefix web test -- --coverage.enabled=false src/logs/sql/SqlTab.test.ts src/logs/ask/AskPanel.test.ts

- [x] The complete Svelte and TypeScript check reports no errors or warnings.
      CHECK: npm --prefix web run check

- [x] The complete Vitest suite passes (19 files, 113 tests).
      CHECK: npm --prefix web test

- [x] The production UI builds and remains inside the UI size and CSP budget (58,705 compressed bytes).
      CHECK: make ui && make ui-check

- [x] Repository tests pass with the rebuilt UI.
      CHECK: make test

- [ ] The SQL browser suite preserves the legacy flows at 1440 and 390 px under `/night/`.
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-logs PART=sql

- [ ] The Ask browser suites preserve chat and call-budget flows at both widths under `/night/`.
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-logs PART=chat && NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-logs PART=chat-calls

## Mount contract

- `SqlTab.svelte`: pass the engine `db` and `page`, whether the tab is `active`, and optional `onshowlist` / `onopenrow` callbacks. It registers the `sql` page part and does not import `page/**`.
- `AskPanel.svelte`: pass `db`, `page`, the engine `chat`, `open`, and `onclose`; optional navigation callbacks keep frame ownership outside this folder. It registers the `ask` page part and does not import `page/**`.

## Notes

- Monaco must be supplied by `monaco-editor@0.58.0` as Vite ESM imports. The dependency is absent and `web/package*.json` are off-limits to this owner; the plain editor remains functional until the coordinator adds it.
- `e2e-logs-chat-calls.cjs` and `logs-chat-check.cjs` need no selector changes: the new components retain their `data-chat` and `.chat-*` contract, so every assertion remains applicable.
- The SQL, chat and chat-calls browser commands reach the real service under `/night/`, then stop at `logsDB is not defined`. This branch has no Logs page mount yet; the coordinator must wire the contracts above before those gates can execute.
