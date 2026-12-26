# Logs browser checks

Local verification on 2026-12-23 used Node 24.3.0, Go 1.27.5 and the installed Chromium. Set NIGHTAGENT_PLAYWRIGHT and PLAYWRIGHT_BROWSERS_PATH to the installed paths and NIGHTAGENT_SCREENSHOTS to the worktree's build/screens folder. Run npm --prefix web ci and make ui && make build fixtures first.

- [x] The UI type checks and all Vitest tests pass, including Step retention and Logs sources.
      CHECK: npm --prefix web run check && npm --prefix web test
- [x] The UI fits the entry budget and the service tests pass.
      CHECK: make ui && make ui-check && make test
- [x] Shell routes work at both base paths and widths.
      CHECK: NIGHTAGENT_E2E_SHELL_PORT=18880 NIGHTAGENT_E2E_SHELL_BASE_PORT=18880 make e2e
- [x] All nine Logs parts pass.
      CHECK: for p in frame db loads sql chat settings list night chat-calls; do NIGHTAGENT_E2E_LOGS_PORT=18880 NIGHTAGENT_E2E_LOGS_MODEL_PORT=18891 make e2e-logs PART="$p" || exit 1; done

## Results

- Svelte checked 597 files with zero errors and zero warnings. Vitest passed 162 tests in 25 files.
- The compressed entry was 131,085 bytes against a 204,800-byte limit. The Go suite and JavaScript syntax checks passed.
- Shell checks passed for 21 routes at 1440 and 390 px for both `/` and `/night/`. Logs passed frame, db, loads, sql, chat, settings, list, night and chat-calls. The list exercised 20 jumps in 200,000 rows at each width.
- The first local loads run exposed a stale session message after an external filter change. The first night run exposed an unwrapped filesystem error on phones. Both passed after the fixes. A repeat of list also caught delayed Download focus and a fixture race. A late toggle now preserves menu navigation, and the empty response hook is registered before reload. The full list passed again at both widths.

## Decisions

- The initial 24-hour range requests System and Agent together (`app=1&steps=all`). This uses the existing ordered stream, as required by D13 and the frame check. Follow continues behind the last reference of each source.
- The night comparison now asserts both sources and checks the same sequence against both on the server. The source-switch fixture starts with both enabled. The two Ask failure and retry cases explicitly switch to System before requesting an unloaded session. Their refusal, partial-read and continuation assertions are intact.
- Filter changes invalidate the virtual grid even if the count stays constant. Search retains the focused draft while earlier queries return. Step output notices include the cut or removal time, and the Logs details flow waits for the matching output metadata.
- The model port hook defaults to the next port when unspecified. The local matrix ran sequentially on app port 18880 and model port 18891.
- No service API, settings, events or dependencies changed. Suggested release note for the integration owner at `CHANGELOG.md:3` — Logs refreshes equal-sized filter results and follows both sources. Step shows when output was cut or removed.

## Reactivity follow-up

- [x] Reactivity audit covers same-scope navigation, step options and external event selections with passing type checks and Vitest.
      CHECK: npm --prefix web run check && npm --prefix web test
      EVIDENCE: 2026-12-23, 597 files, zero errors and warnings, 167 tests passed in 25 files.
- [x] Reactivity audit changes fit the UI entry budget.
      CHECK: make ui && make ui-check
      EVIDENCE: 2026-12-23, compressed entry 131,126 of 204,800 bytes. Vite warned about chunks larger than 500 kB.

Browser checks for this follow-up are left to the coordinator. The browser results above describe the earlier changes.

- Before the route fix, both navigation tests kept the first run selected. A separate test reproduced a late error from a previous run. The page now uses the shared hash parser for the displayed filter and range lookup, ignores stale responses, and clears the scoped address when the user chooses a general range.
- The step and event fixes had already landed in `51e7ba9`. Both new regression tests failed against the preceding version of `Filters.svelte` and passed with the merged version. They change the run and counts independently and replace and clear the event filter through the page engine.
- Suggested release note for `CHANGELOG.md:3` — Following a link between runs or steps in Logs updates the filters and time range without a page refresh.
