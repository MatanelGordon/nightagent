# p2-history-ui progress

## Gates

- [x] History lists, filters, pages, selects, opens route details, and preserves exact kept text.
      CHECK: cd web && npm exec vitest -- run src/pages/prompts/history/HistoryTab.test.ts
      EVIDENCE: 2026-12-23 Codespace — 7 HistoryTab tests passed, including exact text and routed details.
- [x] Run again hands one run and its selected steps to the scheduling flow; missing or removed copies explain why they cannot be scheduled.
      CHECK: cd web && npm exec vitest -- run src/pages/prompts/history/HistoryTab.test.ts
      EVIDENCE: 2026-12-23 Codespace — callback payload and removed-copy tests passed.
- [x] Put back sends archived references without rewritten content, reports conflicts in place, and links its success toast to Prompts.
      CHECK: cd web && npm exec vitest -- run src/pages/prompts/history/HistoryTab.test.ts
      EVIDENCE: 2026-12-23 Codespace — restore, conflict, partial-retry, and linked-toast tests passed.
- [ ] The real service workflow passes under `/` and `/night/` at desktop and phone widths.
      CHECK: NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e-history
      EVIDENCE: BLOCKED — the off-limits PromptsPage still renders its History placeholder, so the real browser cannot reach this component.
- [x] The complete UI and service regression suites remain green and the UI budget holds.
      CHECK: npm --prefix web run check && npm --prefix web test && make ui && make ui-check && make test && NIGHTAGENT_PLAYWRIGHT=/workspaces/work/tools/node_modules/playwright-core PLAYWRIGHT_BROWSERS_PATH=/workspaces/work/tools/browsers make e2e
      EVIDENCE: 2026-12-23 Codespace — check 0/0, 157 tests, 128707-byte UI, Go suite pass, 21-route E2E pass.

## Notes

- History actions target the inbox explicitly (`source: ""`); conflict recovery can ask the server to choose the first free chain/name.
- Multi-select Run again is available only when all selected steps belong to one run, matching the queue `history_steps` contract.
- The Add flow owns editing before scheduling; `onschedule` carries only `{run, steps}` by its fixed contract.

