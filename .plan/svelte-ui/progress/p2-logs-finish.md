# Gates: p2 Logs finish

- [x] Run and Step use only their parsed route parameters and never request a run named `run` or `step` while leaving for Logs.
      CHECK: npm --prefix web test -- --run src/pages/run-flow.test.ts --coverage.enabled=false
- [x] Settings preserves the report-model deep link and every `logs.*` field with the Svelte tab and save contracts.
      CHECK: npm --prefix web test -- --run src/pages/settings/SettingsPage.test.ts --coverage.enabled=false
- [x] The virtualized tail keeps the oldest row inside the viewport at 200,000 rows and covers end, pre-end, empty, and singleton boundaries.
      CHECK: npm --prefix web test -- --run src/logs/page/virtualizer.test.ts src/logs/page/page.test.ts --coverage.enabled=false
- [x] Svelte checks, all Vitest tests, UI build/budget, Go tests, and the application browser suite pass.
      CHECK: npm --prefix web run check && npm --prefix web test && make ui && make ui-check && make test && make e2e
- [ ] All nine real-service Logs parts pass under `/night/` with the installed Playwright and browser paths.
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers sh -c 'for p in frame list db loads night sql chat chat-calls settings; do make e2e-logs PART="$p" || exit; done'

## Notes

- The old Settings page's tab IDs, roles, selection state, report-model handoff, labels, and one-save behavior are the compatibility contract.
- The list keeps the capped scroll height; only its tail-window offset changes so physical rows cannot extend beyond the virtual space.
- The focused 200,000-row scrolling flow passes at 1440 and 390 pixels. The complete list part then finds stale rows when a new filter has the same count, outside the virtualizer-only allowance.
- The real-service `frame`, `db`, `loads`, `sql`, `chat`, and `settings` parts pass. `night` includes step-session rows in an app-only Follow comparison; `chat-calls` sees the failed step's session as loaded already. Those source/range behaviors are outside this worker's allowed pages.
