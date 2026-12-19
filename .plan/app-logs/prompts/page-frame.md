# Task: worker `page-frame` of the app-logs plan — an empty Logs page with a working database, and every contract of part 2 (wave 1)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-frame`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `page-frame` in `.plan/app-logs/workers.md`. Read spec 4 (F2, F3), 5, 8, 9.5, 10, 11, 12; plan.md "Background" (the five lessons of `probe/`, the vendored files with their sha512/sha256), the browser contract under "Contracts"; `events.md` section 9; `tests.md` section 4 / `page-frame` and section 5 row `frame`. Copy from `.plan/app-logs/probe/` where it fits (run it with `node run.cjs SQLJS MONACO` only if you need to).

**Vendored files:** download the two tarballs named in plan.md from registry.npmjs.org (network is allowed for this download only), check their sha512 integrity, extract only the eight files of the table into `web/vendor/sqljs-1.17.0/` and `web/vendor/monaco-0.58.0/` (keeping the `vs/...` paths), check each SHA-256 against the table, write `SHA256SUMS` beside them, and add the licence files `LICENSES/sqljs.txt`, `LICENSES/monaco.txt`, `LICENSES/monaco-third-party.txt` from the packages. Never change a vendored byte. If a checksum differs, stop and report it.

**Ports:** {PORT} to {PORT9}. Browser parts started by `make e2e-logs` choose free ports; `make e2e` uses `NIGHTAGENT_E2E_PORT={PORT}` `NIGHTAGENT_E2E_VLLM_PORT={PORT1}`.

## Scope — what you own
`config.go`, `nightagent.example.yaml`, `docs/CONFIG.md`, `web/settings-help.js`, `logsettings_test.go` (the three chat settings: `logs.chat_context`, `logs.chat_rounds`, `logs.chat_template`), `webassets.go`, `webassets_test.go`, `logsapi.go`, `logsapi_test.go`, `eventslogs.go`, `web/index.html`, `web/app.js`, `web/style.css`, `scripts/e2e.cjs`, `web/vendor/**`, `LICENSES/sqljs.txt`, `LICENSES/monaco.txt`, `LICENSES/monaco-third-party.txt`, `web/logs.js`, `web/logs.css`, `web/logs-db.js`, `web/logs-worker.js`, `scripts/e2e-logs-frame.cjs`, and as stubs only: `logsread.go`, `logsdownload.go`, `logschat.go`, `templates/logs-chat.txt` (the full text of spec 9.5), `web/logs-range.js`, `web/logs-list.js`, `web/logs-list.css`, `web/logs-sql.js`, `web/logs-sqlite.js`, `web/logs-sql.css`, `web/logs-chat.js`, `web/logs-chat.css`; your status file (slug `page-frame`).

## Off-limits — other workers own these right now
`eventlog.go`, `scrub.go` (log-writer); `engine.go`, `runner.go`, `report.go`, `steplog.go`, `nightagent_test.go`, `harness_test.go` (log-runs); `main.go`, `service.go`, `server.go`, `diagnostics.go`, `pages.go`, every `recurring_*` file (log-service); `testdata/**`, `logsfixtures_test.go` (page-samples); `Makefile`, `scripts/e2e-logs.cjs`, `scripts/run-tests.sh`; everything else not in your Scope.
`logsapi.go` reads the log's health through `events.health()` and the reader through the stub signatures of plan.md (`logSize`, `logRange`, `logRaw`, `logDownload`, `logChat`); `log-writer` fills `health()` meanwhile, so test with a `logHealth` you hand in.

## Acceptance criteria
1. `make test-only TESTS="TestChatSettings TestLogsAPI TestVendored TestPolicy TestStaticFiles TestLogSettings"` passes with the cases of tests.md section 4 / page-frame.
2. `make e2e-logs PART=frame` passes, with every step of the `frame` row in tests.md section 5 (at 1440 and 390 px, one flow by keyboard, no console error).
3. `NIGHTAGENT_E2E_PORT={PORT} NIGHTAGENT_E2E_VLLM_PORT={PORT1} make e2e` passes; the page opens `#logs` with empty areas.
4. The browser contract of plan.md (`logsDB.*`, `logsPage.*`) exists with those names and shapes, each part file is one self-calling function that leaves nothing global, and the parts register through `logsPage.register`.
5. Only `logs-worker.js` gets `'wasm-unsafe-eval'`; the page keeps `script-src 'self'`; every address is relative to the page (base path).
6. `make test` passes.

## Watch out (from the brief)
The five lessons of `probe/` in plan.md. `app.js` catches every click on `button[data-action]` and `[role=tab]`: the Logs page uses `data-log` or an early return. All addresses are relative to the page.
