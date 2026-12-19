# Task: worker `page-sql` of the app-logs plan — writing a query feels like an editor, and its result leads back to the rows (wave 3)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-sql`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `page-sql` in `.plan/app-logs/workers.md`. Read spec 4 (F5), 8 (the database, the guard, examples, the editor); the browser contract in plan.md; the five lessons of `probe/` in plan.md "Background" and the code in `.plan/app-logs/probe/page.js` (Monaco with a language of our own, completion, hover, error marks, `MonacoEnvironment.getWorker`); `tests.md` section 5 (rules and the row `sql`). Read the code page-frame built: `web/logs.js`, `web/logs-db.js`, `web/logs-worker.js`, `web/vendor/monaco-0.58.0/`, the stubs `web/logs-sql.js`, `web/logs-sqlite.js`, `web/logs-sql.css`, `scripts/e2e-logs-frame.cjs` and `scripts/e2e-logs.cjs`.

**Ports:** {PORT} to {PORT9}. At most two workers run browser tests on this machine at once; run your browser part only when you need it.

## Scope — what you own
`web/logs-sql.js`, `web/logs-sqlite.js`, `web/logs-sql.css`, `scripts/e2e-logs-sql.cjs` (new); your status file (slug `page-sql`).

## Off-limits
`web/logs.js`, `web/logs-db.js`, `web/logs-worker.js`, `web/logs.css`, `webassets.go` (frozen contract: mark a needed change `CONTRACT` with the exact change), `web/logs-range.js`, `web/logs-list*` (page-list), `web/logs-chat*` (page-chat), all Go files, everything else.

## Acceptance criteria
1. `make e2e-logs PART=sql` passes with every step of the `sql` row of tests.md section 5 at 1440 and 390 px, by keyboard, without console errors or policy errors (A13): completion of a table, a column, an event name inside quotes and a JSON field; the explanation of an event; a red mark at a misspelled column with SQLite's message; Ctrl/Cmd+Enter and only the selected text; an `id` column opens the row; **Show in list** with more than 10,000 results; three downloads and their last line; the eight examples run without an error; recent queries after a reload; a `regexp` that is wrong or slow; a phone gets the plain field, and so does a page whose Monaco files do not load; Tab leaves the editor; the messages of A15 for each way round the guard.
2. Monaco loads only when the SQL tab opens for the first time.
3. `NIGHTAGENT_E2E_PORT={PORT} NIGHTAGENT_E2E_VLLM_PORT={PORT1} make e2e` and `make test` pass.
