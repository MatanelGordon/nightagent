# p1b-logs-engine progress

- [x] Stateless range, filter, chat-budget, and SQLite-language helpers match the legacy engine, including malformed and boundary cases.
      CHECK: npm --prefix web test -- --coverage.enabled=false src/logs/engine/parts.test.ts src/logs/engine/chat-budget.test.ts src/logs/engine/sqlite-language.test.ts

- [x] The database queue preserves load, refill, timeout, stop, replacement, raw-read, filtering, and export behaviour through the `window.logsDB` hook.
      CHECK: npm --prefix web test -- --coverage.enabled=false src/logs/engine/database.test.ts

- [x] The chat loop preserves call budgets, retries, stopping, range replacement, SQL/read/load/scan actions, and streamed answers through typed page hooks.
      CHECK: npm --prefix web test -- --coverage.enabled=false src/logs/engine/chat-loop.test.ts src/logs/engine/page-hooks.test.ts

- [x] The TypeScript worker gives the legacy engine's golden results for `testdata/logs/range.jsonl`, including `session`, `logs_session`, SQL guards, counts, rows, and exports.
      CHECK: npm --prefix web test -- --coverage.enabled=false src/logs/engine/worker-parity.test.ts

- [x] The complete UI typecheck and Vitest suite pass with at least 85% line coverage for the executable ported engine (the declaration-only `types.ts` is excluded).
      CHECK: npm --prefix web run check && npm --prefix web test -- --coverage.include='src/logs/engine/**/*.ts' --coverage.exclude='src/logs/engine/types.ts' --coverage.thresholds.lines=85

- [x] Vite emits the SQLite module worker as `assets/logs-worker.js` when the page consumes the engine, and the current shell remains within its size/CSP checks.
      CHECK: npm --prefix web test -- --coverage.enabled=false src/logs/engine/worker-build.test.ts && npm --prefix web run build && make ui-check

- [x] Repository tests remain green after the UI build.
      CHECK: make ui && make test

## Notes

- This owner supplies engine modules and compatibility hooks only; Svelte Logs pages and browser-suite adaptation remain with the phase-2 Logs page owners.
- `createLogsEngine()` installs both browser globals and registers the legacy `logsPage.part('sqlite')` language hook.
- sql.js is loaded from the existing `web/vendor/sqljs-1.17.0` assets, with no network dependency or package change.
- The phase-1 placeholder does not import this engine yet; the production worker build is exercised with the database module as its entry until the Logs page owner adds that consumer.
