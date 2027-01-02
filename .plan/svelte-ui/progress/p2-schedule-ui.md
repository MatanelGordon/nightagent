# Gates: prompts scheduling UI

- [x] Queue and Waiting tabs, routed details, revisions, and typed queue API pass their automated contracts
      CHECK: cd web && ./node_modules/.bin/vitest run src/pages/prompts/PromptsPage.test.ts src/lib/queue/api.test.ts --coverage.enabled=false
      EVIDENCE: 8 focused assertions passed in the Codespace.
- [x] Every scheduling choice implemented in this package is dry-run before mutation and conflicts render in place
      CHECK: cd web && ./node_modules/.bin/vitest run src/pages/prompts/PromptsPage.test.ts src/lib/queue/api.test.ts --coverage.enabled=false
      EVIDENCE: focused conflict, revision, and mutation-order assertions passed.
- [x] The Add flow schedules a new chain, continuation, and multi-parent join on desktop and phone
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-schedule
      EVIDENCE: the real-service script passed at 1440 px and 390 px and observed the join edges.
- [x] The real-service schedule journey passes at both root and `/night/`
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-schedule
      EVIDENCE: both base paths passed with real CSP and no outside requests.
- [x] Svelte and TypeScript diagnostics have zero errors and zero warnings
      CHECK: npm --prefix web run check
      EVIDENCE: svelte-check reported 0 errors and 0 warnings.
- [x] The complete web unit suite passes
      CHECK: npm --prefix web test
      EVIDENCE: 154 tests passed with coverage above the configured threshold.
- [x] The production UI builds and stays within its size budget
      CHECK: make ui && make ui-check
      EVIDENCE: the compressed UI entry remained below the 204,800-byte limit.
- [x] The complete Go-backed test suite passes
      CHECK: make test
      EVIDENCE: the complete Go suite passed in 140 seconds.
- [x] The existing browser suite still passes against the real service
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e
      EVIDENCE: 21 routes passed at 1440 px and 390 px under both base paths.

## Implementation notes

- Original scope: S1–S10 and S14, only the allowlisted prompt, queue-client, schedule-e2e, Makefile, progress, and status files.
- The approved scheduling sketch and D1–D13/S1–S14/U1–U11 contracts are the source of truth.
- Route params also fall back to the hash until the off-limits App component passes `route.params`.
- BLOCKED: `web/src/App.svelte:46` omits route params. `web/src/lib/flow/ChainNode.svelte:34,41` and `ChainGraph.svelte:52-58` cannot render source chips or the S5/S14 `aria-pressed`, full "Run after …" labels, and `aria-disabled` semantics without an out-of-scope shared-component change.
