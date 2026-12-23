# p2-logs-wire progress

- [x] The three Logs routes mount the shared Logs page with the correct all/run/step scope, and the page installs `logsDB` and `logsPage` by creating the engine.
      CHECK: npm --prefix web run check && npm --prefix web test

- [x] Monaco 0.58.0 loads only after the desktop SQL tab opens, keeps the entry bundle within budget, and runs under the real CSP with a same-origin module worker.
      CHECK: make ui && make ui-check && NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-logs PART=sql

- [ ] Every Logs browser part passes against the real service under `/night/`.
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-logs
      RESULT: chat, db, loads, settings and sql pass. Frame, list, night and chat-calls are blocked below.

- [x] The rebuilt service and all application routes pass their complete Go and browser suites.
      CHECK: make ui && make test && NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e

## Notes

- The page owns one production `createLogsEngine()` instance and passes its `db`, `page`, and `chat` objects directly to `SqlTab` and `AskPanel`. Injected engines remain isolated for tests.
- Monaco is dynamically imported with its ESM features and a cached same-origin `?worker` editor worker. The worker runs under the normal app policy: it needs neither `wasm-unsafe-eval` nor a special worker policy. Codicon is inlined only in Monaco's lazy CSS, so no new server asset type is exposed. The entry is 127,789 compressed bytes against a 204,800-byte limit.
- The static-asset test now compares each response with the policy selected by `assetFor`, preserving the existing SQLite worker exception while verifying ordinary Monaco assets use the app policy.
- Range/filter/view/SQL state survives route changes through the shared engine; explicit run and step routes still load their one-minute padded scope.

## Blocked

- `frame`: the off-limits Run/Step pages handle `#logs/run/...` as their own hash before unmount and request `/api/runs/run`, producing strict-console 404 failures.
- `chat-calls` and `night`: the off-limits Settings page has no report deep link (`#tab-report`) and no Logs section or `logs.level` control.
- `list`: the inherited p2-list virtualizer reports its bottom row at index 200001 and outside the viewport for a 200,000-row list. Fixing its virtualization algorithm is beyond this wiring-only area.
