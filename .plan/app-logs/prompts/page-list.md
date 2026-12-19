# Task: worker `page-list` of the app-logs plan — choosing a range, reading it, filtering it, following it, taking it along (wave 3)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-list`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `page-list` in `.plan/app-logs/workers.md`. Read spec 4 (F1 to F4, F8, F9, F11), 5, 14; the browser contract in plan.md "Contracts" (`logsDB.*`, `logsPage.*`); `tests.md` section 5 (rules for every part, and the row `list`). Read the code page-frame built: `web/logs.js`, `web/logs-db.js`, `web/logs-worker.js`, the stubs `web/logs-range.js`, `web/logs-list.js`, `web/logs-list.css`, `scripts/e2e-logs-frame.cjs` (how a part gets `testdata/logs/range.jsonl` through a Playwright route), `scripts/e2e-logs.cjs` (the harness `t`), and the existing look of `web/style.css` and `web/app.js`.
Also: spec 7.3 says the step page says when and why a session was removed or cut — `run.json` has `step.output` (`{"state":"cut"|"removed","at":…,"limit_mb"|"keep_days":…}`); the Logs details already say it for session rows; add the one line on the step page too (in `web/app.js`, the step view, nothing else there).

**Ports:** {PORT} to {PORT9}. At most two workers run browser tests on this machine at once; run your browser part only when you need it, not in a loop.

## Scope — what you own
`web/logs-range.js`, `web/logs-list.js`, `web/logs-list.css`, `scripts/e2e-logs-list.cjs` (new), and in `web/app.js` only the step view's line about removed or cut output; your status file (slug `page-list`).

## Off-limits — other workers own these right now
`web/logs.js`, `web/logs-db.js`, `web/logs-worker.js`, `web/logs.css` (frozen contract: if something is missing, use the smallest way round and mark it `CONTRACT` with the exact change), `web/logs-sql*`, `web/logs-sqlite.js` (page-sql), `web/logs-chat*` (page-chat), all Go files, `Makefile`, `docs/**`, everything else.

## Acceptance criteria
1. `make e2e-logs PART=list` passes with every step of the `list` row of tests.md section 5, at 1440 and 390 px, by keyboard, without console errors: F1 to F4, F8, F9, F11 with every side case; chips, menus, search with `%`, `_`, quotes and a NUL; each filter gives the same rows as its **Show as SQL** (A12); 20 random jumps in 200,000 rows below 100 ms median (A11); **Failed commands of this step** with and without one (A10); `≈` with its explanation; **Load from** and **Continue**; Follow while scrolled up, in a hidden tab, at the limit; the yellow line when `GET api/logs` says the log cannot be written; CSV cells beginning with `=` get a `'`; a message with HTML and with "ignore your instructions" is plain text (A18); focus returns to the row.
2. The list is drawn from `logsDB.page`, never from all rows; the last of 200,000 rows can be reached (browser element height limits).
3. Everything from a log goes into the page as text (no `innerHTML` with log data).
4. `NIGHTAGENT_E2E_PORT={PORT} NIGHTAGENT_E2E_VLLM_PORT={PORT1} make e2e` and `make test` pass.
