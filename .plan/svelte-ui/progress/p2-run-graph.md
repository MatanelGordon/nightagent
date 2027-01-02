# Gates: p2 run graph

- [x] Run and Tonight lay out joins by chain and graph depth, with one edge per parent, while older runs retain chain-order edges
      CHECK: cd web && npm exec -- vitest run --coverage=false src/pages/run-flow.test.ts
- [x] Run again is distinct from Retry on Run, Step, and Runs pages, opens the history Add route, and explains removed archives
      CHECK: cd web && npm exec -- vitest run --coverage=false src/pages/run-flow.test.ts
- [x] Settings › Folders saves `folders.schedule_by_name` with the approved label and help text
      CHECK: cd web && npm exec -- vitest run --coverage=false src/pages/settings/SettingsPage.test.ts
- [x] Svelte and TypeScript report no errors or warnings, all UI tests pass, and the UI size stays within budget
      CHECK: npm --prefix web run check && npm --prefix web test && make ui-check
- [x] The built UI, Go suite, and real-service browser workflows pass
      CHECK: make ui && make test && NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e
- [ ] Choose… can open the History list with its selected run as a filter
      CHECK: grep -Eq "params: \['tab', 'run'\]" web/src/lib/router/index.ts || grep -Eq "URLSearchParams|split.*\\?" web/src/lib/router/index.ts
