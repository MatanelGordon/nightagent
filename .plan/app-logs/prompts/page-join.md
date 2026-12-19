# Task: worker `page-join` of the app-logs plan — the Logs page works as one thing, against the real service, and is documented (wave 4)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-join`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `page-join` in `.plan/app-logs/workers.md`, steps 1 to 4 (step 5, the release file, is the coordinator's, after the reviews). Read spec 4, 12, 15; the definition of done for part 2 in plan.md and its Amendments; `tests.md` section 4 / `page-join`, section 5 (row `night`) and section 7. Everything else of both parts is merged on your branch; read `docs/LOGS.md` and `docs/EVENTS.md` (part 1's documentation), the browser parts `scripts/e2e-logs-*.cjs`, `scripts/e2e-logs.cjs` (the harness `t`), `testdata/offline-check.sh`, `scripts/check-dist.sh`, `scripts/dist.sh`.

**Ports:** {PORT} to {PORT9}.

## Scope — what you own
`scripts/e2e-logs-night.cjs` (new), `logssecrets_test.go` (new), `scripts/check-dist.sh`, `testdata/offline-check.sh`, `docs/EVENTS.md` (only through `make event-docs`), `docs/LOGS.md`, `docs/README.md`, `docs/API.md`, `docs/OPERATIONS.md`, `docs/DECISIONS.md`, `docs/MIGRATION.md`, `docs/CONFIG.md` (only the chat settings' text if needed), `docs/screenshots/**`, `README.md`, `CHANGELOG.md`; your status file (slug `page-join`).

## Off-limits
Every other file. If the night test finds a defect in code, write the failing check, then report the exact place, a way to make it happen and the fix you propose under `CONTRACT` — the coordinator routes it.

## Steps (one commit each)
1. `scripts/e2e-logs-night.cjs`: the real service with the fake harness and the fake model; a night with a failed step: F1 to the failing command in three clicks; the same row by SQL; the chat's answer links it; F2 from the step page and the run page; F8 shows a new record within 3 s and goes on after a restart of the service (A21); F9 the three downloads open and contain the rows; F10 `debug` adds `model.called` without a restart; F11 with a file in place of the log folder: the run finishes, the yellow line appears and goes away, the number missed is right. At 1440 and 390 px, by keyboard, no console errors.
2. `TestLogSecrets`: one secret each in the settings, the environment, Claude's settings and an agent's session; none of them in the files NightAgent writes, the range, a raw line, the three downloads, the ZIP, or what the model server got (A7).
3. The packaged check: `scripts/check-dist.sh` checks that the release holds the licences of SQLite and Monaco (`LICENSES/sqljs.txt`, `monaco.txt`, `monaco-third-party.txt`) and that the program serves the Logs page's vendored files; `testdata/offline-check.sh` opens `api/logs` and one range of its small night. Do not run `make offline-check` (Linux only; the coordinator runs it in a VM); check the scripts with `sh -n`.
4. Documentation: `docs/LOGS.md` also covers the page (range, sources, list, filters, details, Follow, downloads), SQL with the eight examples, the chat (what reaches the model server: the question, the overview and the excerpts it looks up, only to `report.url`; that it can only read; that hiding secrets cannot be complete) and that the chat was not yet tried with a real model (A24 has not run). `docs/API.md` gets every `api/logs` path of spec section 11. DECISIONS gets the second line of plan.md "Decisions". CHANGELOG gets the Logs page under "Unreleased". README mentions the Logs page and its new files. New screenshots of the Logs page (desktop and phone, list with details, SQL, chat) through the browser test, without names, home folders or addresses; set `NIGHTAGENT_SCREENSHOTS=$PWD/docs/screenshots` only for the run that writes them, and commit only the new or changed pictures that belong to the Logs page and Settings.
5. `make event-docs` and commit `docs/EVENTS.md` if it changed (page-chat added `chat.*`).

## Acceptance criteria
1. `make e2e-logs PART=night` passes; `make e2e-logs` (all parts at once) passes.
2. `make test-only TESTS="TestLogSecrets TestEventDocs"` passes; `make test` passes.
3. `NIGHTAGENT_E2E_PORT={PORT} NIGHTAGENT_E2E_VLLM_PORT={PORT1} make e2e` passes.
4. `sh -n scripts/check-dist.sh testdata/offline-check.sh` passes.
5. No document or picture names a real person, home folder, address or key.
