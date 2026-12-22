# Plan: svelte-ui

**Status:** approved (2026-12-22)
**Branch:** `feat/svelte-ui`, made from #7 (which holds #5) with #6 and #8 merged in; `main` is merged in as those land.
**Design:** the sketch in `sketch/` (published as the artifact "NightAgent UI redesign"); `sketch/DESIGN.md` is the design brief.
**Review for the owner:** `review.md`.

## Goal

Rewrite NightAgent's whole web UI (the app and the Logs page, about 10,000 lines of plain JavaScript in 19 classic scripts) as a Svelte 5 + Tailwind v4 application, built by Vite into static files that Go embeds, with the new design of the sketch on every page, at desktop and phone width. The Go API, the offline runtime, the strict CSP, `server.base_path` and the hash addresses stay as they are.

**Success signal**
- Every view and behaviour listed in "What must survive" works in the new UI at 1440 and 390 px, in Chromium.
- The browser suites pass, adapted to the new markup, plus new component and unit tests.
- Under `/night/` with the real CSP, the built UI loads with no CSP violation and no request outside the server.
- Two release zips, both fully offline: the production zip installs and runs; the development zip also runs `test.sh` and `rebuild.sh`, including a UI rebuild, with the network cut off (the Linux VM check).
- A merge to `main` builds `web/dist` and commits it to `main` by itself.

**Out of scope:** changes to the HTTP API beyond serving the new files (D11's settings changes ship first, in their own pull request); new features (D12's Docker work is its own pull request); a light theme (the owner chose dark only); other languages; Firefox and Safari (Chromium only, as today); how reports are generated (only the look of `templates/report.html`).

## Decisions, each with its evidence

- **D1. Plain Svelte 5 + Vite, with a hash router of our own; not SvelteKit.** A probe built Vite 8.4 + Svelte 5.63 with `base: './'` and served it under `/night/` with NightAgent's exact CSP: no inline script, relative URLs, no `eval`, no violation. SvelteKit's hash mode turns prerendering off, its static fallback page carries an inline bootstrap script with absolute `/_app/` paths, and its hash routes must start with `#/`, which breaks `#logs` and the `#step/<run>/<step>` links that Go writes into reports (probe, SvelteKit docs, the `pad` project that rewrites index.html per request to add a nonce). Routers on npm (svelte-spa-router 5.1, sv-router 0.20) also require `#/`; ours is about 40 lines and keeps today's addresses.
- **D2. Tailwind v4.3 through `@tailwindcss/vite`.** One static CSS file, no runtime script, nothing for the CSP. The sketch's `@theme` tokens become `web/src/app.css` unchanged.
- **D3. Monaco from npm as ES modules, only the editor and SQL, loaded when the SQL tab opens.** The vendored AMD build is deprecated since 0.53 and "will be removed" (Monaco changelog and README). `MonacoEnvironment.getWorker` returns a `?worker` import, so the editor worker is a same-origin file: no `blob:`, no `unsafe-eval` (probe). Editor + SQL is a 5.3 MB lazy chunk; the app's entry stays about 44 KB.
- **D4. sql.js from npm in a module worker named exactly `assets/logs-worker.js` (no hash).** The wasm file is a hashed `?url` asset beside it. Go sends `'wasm-unsafe-eval'` only on that one name, as today (probe: the query ran with the policy on the worker response alone).
- **D5. `web/dist` is not committed on branches; a workflow builds it on every merge to `main` and commits it there** (the owner's choice). `go build` on `main` keeps needing only Go. On a branch, `make build` builds the UI first when Node 24 is there; CI always builds it before the Go tests. The bot commit has the neutral author and no attribution line.
- **D6. Two release zips, both fully offline** (the owner's choice).
  - `nightagent-<v>.zip`, production: the two NightAgent programs, Node for both architectures (JavaScript schedules need it at run time), installers, templates, docs, examples, systemd units, licences, checksums.
  - `nightagent-<v>-dev.zip`, development: the same, plus `src/` (Go source with `vendor/`, the UI source with its lockfile and built `web/dist`), the Go toolchains, and an npm cache for Linux x86-64 and ARM64. `dev.sh`, `test.sh` and `rebuild.sh` also build and test the UI from that cache with `npm ci --offline`. The cache must be filled once per platform (`--os linux --cpu x64|arm64`); a cache from macOS installs "successfully" on Linux without the native rolldown and lightningcss binaries and then fails (probe). Measured: about 79 MB for svelte, vite and tailwind on both Linux platforms, plus 29 MB for Monaco and sql.js.
- **D7. The browser tests keep their footholds.** The non-visual Logs code (range loading, the SQLite worker queue, the chat loop and budget) moves into TypeScript modules unchanged in behaviour, and the app keeps exposing `window.logsDB` and `window.logsPage` with the members the tests use (189 `evaluate` calls reach them). Roles, labels, `data-area`, `data-log`, `data-chat`, ids and the hash addresses keep their names, so most of the ~630 assertions carry over; selectors by CSS class are rewritten.
- **D8. The design of the sketch is the specification.** Its tokens, component recipes, shell and per-page layouts become `web/src/lib/ui` components and the pages.
- **D9. Chains are drawn as a left-to-right flow graph with Svelte Flow (`@xyflow/svelte`), on Tonight and Run** (the owner's choice, 2026-12-21). Svelte Flow is React Flow's Svelte sibling from the same team: 2.1.0 of 10 Dec 2026, MIT, peer `svelte ^5.25.0` (npm registry). It is read-only here: nodes are custom Svelte components (medium, about 232 × 108 px: name, state, one line of what happened, attempts, duration, waits, Log and Report links), and positions are computed by us (column = step order, row = chain; no layout library). Edges carry state (done, running, blocked after a failure) and leave room for dependency edges between chains later. Its stylesheet is bundled by Vite and its node positions are inline styles, which `style-src 'self' 'unsafe-inline'` already allows (`pages.go`). Below 620 px the same flow runs top to bottom as plain markup; a Flow · List switch keeps the plain list for keyboard and screen-reader use. Pin the version exactly; the chunk loads only on Tonight and Run, and its size (estimated 50–80 KB gzipped, not yet measured) is measured in p2 against the size budget.
- **D10. Time zones stay out of sight** (the owner's rule, 2026-12-22). Instants are already stored in UTC (`recurring.go`, `runner_complete.go`, `engine_start.go` call `.UTC()` before saving or emitting), so nothing changes on disk. The UI shows every time in the browser's zone (`Intl.DateTimeFormat().resolvedOptions().timeZone`) and prints no zone name: none in the top bar, no Time zone column or field, no "Jerusalem time". The one control is a clock-icon popover (`web/src/lib/ui/TimeZone.svelte`) after the time it governs:
  - **Rules:** in the schedule editor and the nightly start in Settings, it sets the rule's zone. A rule keeps its zone so 08:30 stays 08:30 across daylight saving time. A new rule still defaults to `service_timezone`, as today, and Go embeds `time/tzdata` (`config.go`), so any IANA zone the browser offers loads.
  - **Display:** on the Logs time bar it sets a per-browser display zone, kept in `localStorage`. Range times go to `api/logs` in RFC 3339 with their offset, which `logsTime` already accepts (`logsapi.go`).
  - **Differing zones:** a zone name appears only when a rule's zone differs from the viewer's, as a faint suffix on that one time.

  The design brief's "Time zones stay out of sight" holds the markup.

- **D11. NightAgent works for a whole machine, not one repository** (the owner's rule, 2026-12-22). This changes Go as well as the UI, so it ships as its own pull request (`feat/machine-wide`) before the UI rewrite:
  - **Removed:**
    - Go: `chains.repo`, `chains.base_branch`, `chains.git_command`, `chains.never_push`, `chains.cleanup_days`, `folders.worktrees`, the per-prompt `repo:` front matter;
    - the worktree and push-blocking code: `runner_git.go`, the repository branch of `harnessEnv` in `runner_attempt.go`, the repo grouping in `prompts.go`, and the worktree cleanup.
  - **Kept:**
    - Chains, as the order of steps;
    - `chains.max_parallel_chains`, shown as "Prompts at once" under Schedule;
    - `chains.branch_pattern`, shown as "Branch name" under Schedule. Its new role: a `{branch}` placeholder that `harness.go`'s replacer fills in the prompt and the night note. NightAgent never creates, checks out or pushes a branch;
    - `chains.pattern`, shown under Folders.
  - **Upgrades:** a config or prompt that still sets a removed key loads, logs one warning event naming the key, and the key is dropped on the next save. Tests cover each removed key, `{branch}` in the prompt and the night note, and a prompt with `repo:`.
  - **UI:** the sketch's Settings has no Chains & Git section.
- **D12. Optional Docker image that runs every prompt over SSH on another machine** (the owner's request, 2026-12-22). Its own pull request, `feat/docker-ssh`:
  - **Wrapper:** `remote/nightagent-ssh` goes in front of `harness.command`. It quotes the prompt safely, streams the session back, returns the remote exit code, and copies the step's remote files into its results folder. It works without Docker too.
  - **Image:** slim, with no harness and no Node inside (script schedules are off in the image). It runs as a non-root user, with volumes for the share folder and the config.
  - **Example and docs:** a compose example, and `docs/DOCKER.md`.
  - **Test:** an end-to-end test against a throwaway `sshd` container with a fake harness.
  - **Release zip:** the wrapper joins it once #6 has merged.

- **D13. Logs load two sources, System and Agent, and every row names its session** (the owner's ruling, 2026-12-22). The Sources picker of single sessions goes:
  - **Toggles:** the time bar gets two toggles, System (NightAgent's records) and Agent (every session in the range), both on by default, and at least one stays on. `api/logs` keeps its source parameters; the UI sends only NightAgent and "all steps".
  - **Go:** each row gains `session`, the agent session's id, in `logsread_session.go` (from the attempt's harness session) and `logsread_app.go` (the row's JSON). It is null on system rows. Downloads carry it too.
  - **List and SQL:** the worker's `logs` table gains `session text` with an index. The list shows the first 8 characters. The details drawer's narrowing group gains "Only this session".
  - **Ask:** its instructions (`templates/logs-chat.txt`) and the table description name the column, so Ask can query by it.
  - **Owner:** the Go side (`session` on rows and downloads, Ask's instructions, and the column in today's SQL tab) ships first as its own pull request, `feat/logs-session`, so the column is usable before the rewrite lands. p1b-logs-engine ports it into the TypeScript engine and owns the toggles and the list column.

These go into `docs/DECISIONS.md`; D1, D5 and D6 replace its first line ("Go serves an embedded HTML, CSS and JavaScript UI. Go and the vendored YAML module are sufficient for an offline rebuild.").

## Screens for history and sources (added 2026-12-23)

Two features are being built at the same time, each as its own pull request:
- `feat/history`: rerun, re-enqueue and a kept history of every prompt; plan in `.plan/history/plan.md`;
- `feat/sources`: several shared folders and S3-compatible stores, with priorities; plan in `.plan/sources/plan.md`.

Their screens belong to this rewrite. Each plan's "UI requirements" section is the specification, with the binding decisions X1–X4 at the top of each plan.

- **History** (history U1–U11). The History tab sits inside Prompts, at `#prompts/history` and `#prompts/history/<run>/<step>`; the rail stays one list.
  - U1–U4 (the tab, the list, the selection bar, the details) and U9: **p2-history-ui** owns `web/src/pages/prompts/history/**`.
  - U5–U7 and U11 (Run again on the Run, Step and Runs pages): **p2-run-flow**.
  - U10, the Settings section History: **p2-prepare**.
- **Sources** (sources "UI requirements"). Settings gets a Sources section with one card per connector: add, remove, configure, test the connection, priority, enabled. Secrets are never shown after saving.
  - **p2-sources-ui** owns `web/src/pages/settings/sources/**`, plus a `web/src/lib/sources/**` client.
  - It also owns the per-source parts of Prompts: a source column and a picker, as components under `web/src/pages/prompts/sources/**` that p2-prepare's page imports.
- **p2-prepare** provides the slots: the Inbox | History tabs in Prompts, and the Sources and History entries in Settings' section list. It imports the components the two owners above build.
- **Order:** p2-history-ui and p2-sources-ui start once `feat/history` and `feat/sources` (or at least their API endpoints) have been merged into `feat/svelte-ui`, and p2-prepare has merged. Their Vitest tests mock the API; the browser suites run against the real service.

## Scheduling prompts and joining chains (approved by the owner 2026-12-23)

The sketch is `sketch/prompts-schedule.html`, and the owner's verdict was "UI is PERFECT! go for it". The backend plan is `.plan/scheduling/plan.md`.

- **Files only wait.** A file in a folder or bucket waits. A prompt is scheduled only on the Prompts page or through the API (`POST /api/queue`). File names no longer decide chains.
- **The Prompts page has three tabs:** Queue (what the next run takes), Waiting (every source's waiting files) and History.
- **Add a prompt has three steps:**
  1. The file: drop a `.md`, with its folder of files, or pick a waiting file from a source.
  2. When it runs: "Schedule for the next run", or "Keep it waiting", which shows no canvas.
  3. What it waits for: a Svelte Flow canvas.
     - The chains are on the left, and only each chain's last step can be picked.
     - The new prompt is a lone node on the right.
     - One pick continues that chain, and several make a join.
     - A "New chain" toggle starts a chain of its own.
     - A sentence and the button label say what will happen.
     - On a phone the canvas becomes a list of last steps to tick.
- **Owner:** **p2-schedule-ui** (phase 2c) owns `web/src/pages/prompts/add/**`, `web/src/pages/prompts/queue/**`, `web/src/pages/prompts/waiting/**`, `web/src/lib/queue/**` and `scripts/e2e-schedule.cjs`. p2-prepare's Prompts page provides the three tabs and the Add a prompt entry point, and imports these pages. Until p2-schedule-ui merges, p2-prepare builds the editor and leaves the tabs as slots.

## What must survive (from the inventory of the current UI)

- **Addresses:** `#tonight` (and empty), `#runs`, `#run/<id>`, `#step/<run>/<step>[/rerun]`, `#report/…`, `#page/…`, `#raw/<run>/<step>`, `#night/<run>`, `#responses`, `#prompts`, `#schedules`, `#schedules/new`, `#schedules/<id>`, `#schedules/<id>/edit`, `#settings`, `#logs`, `#logs/run/<id>`, `#logs/step/<run>/<step>`; unknown → `#tonight`. Go writes `#step/…` and `#responses` links.
- **Calls:** every endpoint in the inventory, with `Content-Type: application/json` on non-GET calls; the SSE live log with `Last-Event-ID`; NDJSON streams for the range and the chat; `If-Match` on schedule saves.
- **Behaviour:**
  - polling of `api/status` every 1.5 s;
  - focus kept across live updates;
  - scroll kept per address;
  - the unsaved-draft warning;
  - confirmations for destructive actions, built into the page (no `confirm()`).
- **Keyboard:**
  - tabs move with arrows, Home and End;
  - Escape closes help, menus, the details and Ask;
  - the Logs list is a grid with Up, Down, Home, End, PageUp, PageDown, Enter, Space and Escape;
  - Ctrl or Cmd+Enter runs SQL;
  - Enter sends a question and Shift+Enter starts a new line, respecting IME composition;
  - the skip link.
- **Accessibility:** about 37 labels, `role=grid` with row counts, `role=status`/`alert`, live regions, `aria-current`, `inert` and `aria-busy` while a route loads.
- **Layout:** phone below 620 px; tablet 620–1099 px; desktop from 1100 px; `prefers-reduced-motion`; 44 px touch targets; no sideways scroll at 390 px.
- **Assets:**
  - fonts self-hosted;
  - SQLite and Monaco carried in the binary with their licences;
  - the favicon;
  - nothing loaded from outside, which the browser suites and a Go test check.

## File map (one owner per path)

| Path | Change | Phase | Owner |
|---|---|---|---|
| `web/package.json`, `web/package-lock.json`, `web/vite.config.ts`, `web/tsconfig.json`, `web/index.html`, `web/.gitignore` | new Vite + Svelte + Tailwind project, pinned versions, `base: './'`, worker naming | 1 | p1-foundation |
| `web/src/main.ts`, `web/src/App.svelte`, `web/src/app.css` | entry, tokens (`@theme` from the sketch), fonts | 1 | p1-foundation |
| `web/src/lib/ui/**` | components: Button, IconButton, Icon + sprite, Segmented, Tabs, Chip, Status, Table, Kv, Panel, Float, Sheet, Drawer, Menu, Popover, TimeZone (D10), Field, Toast, Empty, CommandPalette | 1 | p1-foundation |
| `web/src/lib/router/**`, `web/src/lib/api/**` | hash router; API client (base-relative fetch, JSON, SSE, NDJSON) | 1 | p1-foundation |
| `web/src/shell/**` | rail, top bar with run chip and palette, phone tab bar | 1 | p1-foundation |
| `web/src/lib/ui/*.test.ts`, `web/vitest.config.ts` | Vitest + Testing Library harness | 1 | p1-foundation |
| `webassets.go`, `webassets_test.go`, `pages.go` (policy), `server.go` (static routes) | embed `web/dist`, types (`.svg`), cache rules (hashed `assets/*` immutable, `index.html` no-cache), worker policy on `assets/logs-worker.js` | 1 | p1-foundation |
| `nightagent_test.go` (TestLocalAssetsAndRegex, TestHTTPWorkflow paths) | point at `web/dist` | 1 | p1-foundation |
| `Makefile` | `ui`, `ui-test`, `ui-check`; `build` runs `ui` when Node 24 is there | 1 | p1-foundation |
| `.github/workflows/tests.yml` | Node 24, `npm ci`, UI build and tests before `make test` (same job name "Unit tests") | 1 | p1-foundation |
| `scripts/e2e.cjs` → `scripts/e2e-app-runs.cjs`, `scripts/e2e-app-prepare.cjs` | split by page group so phase 2 owners do not share a file | 1 | p1-foundation |
| `web/src/logs/engine/**`, `web/src/logs/workers/logs-worker.ts` | port of logs-db, logs-db-parts, logs-worker, logs-chat-budget, logs-chat-loop, logs-sqlite language as TS modules; `window.logsDB`/`logsPage` hooks | 1b | p1b-logs-engine |
| `web/src/logs/engine/*.test.ts` | unit tests of the ported engine | 1b | p1b-logs-engine |
| `logsread_session.go`, `logsread_app.go`, `templates/logs-chat.txt`, their `_test.go` files | D13: `session` on every row, and Ask told about it | before 1 | `feat/logs-session` (own pull request) |
| `web/src/pages/tonight/**`, `runs/**`, `run/**`, `step/**`, `viewer/**`, `web/src/lib/flow/**`, `web/src/lib/logview/**`, `web/src/lib/timeline/**` | the run flow, with the chain flow graph (D9) and its List view, the live log viewer and the timeline | 2 | p2-run-flow |
| `scripts/e2e-app-runs.cjs` | adapted | 2 | p2-run-flow |
| `web/src/pages/prompts/**`, `schedules/**`, `reports/**`, `settings/**` | prepare, read and configure | 2 | p2-prepare |
| `scripts/e2e-app-prepare.cjs`, `scripts/e2e-schedules.cjs`, `scripts/e2e-logs-settings.cjs` | adapted | 2 | p2-prepare |
| `templates/report.html`, `report_make.go` (only if a field is needed), `report_test.go` expectations | the dark report design | 2 | p2-report |
| `web/src/logs/page/**` (frame, TimeBar, filters, list, details) | the Logs page and list | 2b | p2-logs-list |
| `scripts/e2e-logs-frame.cjs`, `e2e-logs-list.cjs`, `logs-list-flows-*.cjs`, `e2e-logs-db.cjs`, `e2e-logs-loads.cjs`, `e2e-logs-night.cjs` | adapted | 2b | p2-logs-list |
| `web/src/logs/sql/**`, `web/src/logs/ask/**` | SQL tab (Monaco ESM) and floating Ask | 2b | p2-logs-sql-ask |
| `scripts/e2e-logs-sql.cjs`, `e2e-logs-chat.cjs`, `e2e-logs-chat-calls.cjs`, `logs-chat-check.cjs`, `scripts/e2e-logs.cjs` (runner) | adapted | 2b | p2-logs-sql-ask |
| `scripts/dist.sh`, `scripts/check-dist.sh`, `scripts/fetch-go-toolchains.sh` → also the npm caches, `dev.sh`, `test.sh`, `rebuild.sh`, `install.sh`, `testdata/offline-check.sh` | two zips; UI rebuild offline | 2 | p2-release |
| `.github/workflows/ui-dist.yml` | build `web/dist` on merge to `main`, commit it as NightAgent | 2 | p2-release |
| `docs/README.md`, `README.md` (install and development sections), `docs/OPERATIONS.md`, `docs/DECISIONS.md`, `docs/MIGRATION.md` (zip names), `CHANGELOG.md` | docs | 3 | p3-finish |
| `web/*.js`, `web/*.css`, `web/vendor/**`, `web/fonts/**` (old) | deleted once nothing serves them | 3 | p3-finish |
| `docs/screenshots/**` | renewed from the browser suites | 3 | p3-finish |
| `.devcontainer/devcontainer.json` | the Codespace: Go, Node 24.24, Chromium and its libraries | 1 | p1-foundation |
| `web/src/pages/prompts/history/**`, `scripts/e2e-history.cjs` | the History tab (history U1–U4, U9) | 2c | p2-history-ui |
| `web/src/pages/settings/sources/**`, `web/src/pages/prompts/sources/**`, `web/src/lib/sources/**`, `scripts/e2e-sources.cjs` | Sources settings cards, the source column and picker | 2c | p2-sources-ui |
| `web/src/pages/prompts/add/**`, `web/src/pages/prompts/queue/**`, `web/src/pages/prompts/waiting/**`, `web/src/lib/queue/**`, `scripts/e2e-schedule.cjs` | Queue and Waiting tabs, Add a prompt with the chain canvas | 2c | p2-schedule-ui |
| `.plan/svelte-ui/**` | this plan, the sketch, progress | all | coordinator |

## Phases

1. **p1-foundation** (one worker). The scaffold, tokens, all shared components, shell, router, API client, the Go serving changes and their tests, Makefile, CI, and the split of `e2e.cjs`. It ends with the new shell rendering an empty page for every address, under `/night/`, with no CSP violation. Merge and test before anything else starts.
2. **In parallel after phase 1:** p1b-logs-engine, p2-run-flow, p2-prepare, p2-report, p2-release (five workers, disjoint paths).
3. **After p1b:** p2-logs-list and p2-logs-sql-ask, in parallel.
4. **p3-finish** (coordinator or one worker): delete the old UI, docs, screenshots, a full browser run at both widths, the CSP audit, `make dist`, both zips' offline checks in the Linux VM.
5. **Review:** two rounds, each with Claude reviewers by area (UI and accessibility, logs engine, Go serving and CSP, release and offline), a security reviewer, and a reviewer from another company (Nemotron through `ori codex`, run inside its sandbox). Every finding fixed with a test written first, or rejected with a reason.
6. **Pull request** to `main`, after #5–#8 and the Docker pull request have merged, and after the machine-wide change (D11) and the session column (D13) have their own pull requests.

Workers: Claude subagents for the phases that hold design and behaviour, and the CLI worker (`ori codex` in its sandbox, a cheap OpenRouter model) for mechanical parts such as test adaptation, under review. Every brief says: neutral author on the commit command only, no attribution lines.

## Test strategy

**Critical-path commands** (each worker's definition of done, and the merge gate):
```
npm --prefix web ci && npm --prefix web run check     # svelte-check + tsc
npm --prefix web test                                # Vitest
make test                                            # Go tests, after `make ui`
make e2e                                             # every browser suite, 1440 and 390 px (scripts/e2e*.cjs)
make dist && make offline-check                      # in the Linux VM, both zips, network cut
```

**Edge cases**

| Axis | Case | Status |
|---|---|---|
| Absence | no runs yet; empty inbox; no schedules; no report model set; no Node on the host | covered by the browser suites (empty states) |
| Cardinality | 200,000 log rows in the list; 20+ runs; 10 chains | covered (list speed test exists, runs pagination test) |
| Malformed | a schedule with invalid settings.json; a report page that cannot be read; a hash address with unknown parts | covered |
| Time | time zone of the service vs the browser; DST in schedule previews; the log's estimated times; a browser zone that differs from the service's (the suffix shows, the popover names both); no zone name visible anywhere when they match | the first three covered by existing Go and browser tests, kept; the last two by a new browser test in p1 (`TimeZone.svelte`) and one per page owner |
| Concurrency | live updates while typing in a form; two tabs editing a schedule (If-Match) | covered (focus and conflict tests kept) |
| Failure | server down (service offline state); 401; a stream cut mid-range; the model server 502 | covered |
| Base path and CSP | every page under `/night/` with the real CSP; no external request | covered: one Playwright check fails on any CSP violation or outside request |
| Scale | Monaco and sql.js chunks load lazily; first load under 200 KB gzipped without them | new check in p1 (size budget in `make ui-check`) |
| Flow graph | 1 chain of 1 step; 10 chains; a chain of 15 steps (scrolls inside its box, never the page); a failure mid-chain (blocked edges after it); every state on a node; 390 px (vertical flow); keyboard and screen reader through the List view; each node a link with a full `aria-label` | covered by p2-run-flow's browser tests at both widths and a Vitest test of the position function |
| Session column (D13) | a resumed attempt keeps its session; a fresh attempt gets a new one; rows before the harness reports its id; system rows (null); a step with no session at all; `group by session` in SQL; Ask filtering by session | covered by Go tests in p1b (`logsread_session_test.go`) and the logs browser suites; rows before the id is known: unknown until p1b reads real step logs, decide there and test it |
| Offline | `npm ci --offline` from the shipped cache on Linux x86-64 and ARM64 | covered by the VM check of the dev zip |

**Coverage:** the router, the API client and the logs engine at 85 % of lines by Vitest (error paths included); each shared component with one behaviour test (keyboard and ARIA); the pages through the browser suites at both widths. The design itself is checked by screenshots that a person reviews in each round.

## Risks and unknowns

- Q1: GitHub's ruleset on `main` refuses pushes of commits whose "Unit tests" did not pass, so the bot's `web/dist` commit may be refused: allow GitHub Actions to bypass the ruleset for that workflow, or let the workflow open a small pull request instead -> answered 2026-12-22: a pull request, always; nothing reaches `main` without one, the bot included.
- Q2: Run the browser suites on GitHub too (a second job, Chromium in Ubuntu), so they no longer run on your Mac, or keep them local only -> answered 2026-12-22: on GitHub, and all development (npm, builds, Chromium, Go tests) runs in a GitHub Codespace, not on the Mac.
- Q3: The development zip grows to about 350 MB (production about 140 MB) -> answered 2026-12-22: yes; up to 700 MB is acceptable.
- Risk: Svelte adds `svelte-<hash>` classes and keeps nodes briefly during outro transitions; selectors by class and exact DOM order break. Mitigation: D7, and no transitions on list rows.
- Risk: a behaviour of the old UI is lost in the rewrite. Mitigation: "What must survive" is a checklist that each worker ticks for its pages, and the browser suites carry over.
- Risk: Monaco's tree-shaken entry points change between releases; pin `monaco-editor` exactly.
- Risk: a graph is hard to use with a keyboard or screen reader. Mitigation: D9's List view and node links with full labels; the existing lane assertions move to the List view.
- Risk: Node 24 is required to build the UI. The Makefile checks the version and says which to use; the Codespace, CI and the dev zip use Node 24.24.

## Amendments

- 2026-12-23: the owner approved the scheduling design (`sketch/prompts-schedule.html`): files only wait; scheduling happens only on the Prompts page or through the API; chains are joined by picking last steps on a canvas. Added the section "Scheduling prompts and joining chains" and the owner p2-schedule-ui.
- 2026-12-23: added the screens of `feat/history` and `feat/sources` (section "Screens for history and sources") with two phase-2c owners. Every pull request gets two rounds of review by Codex (gpt-5.6-sol, xhigh), with findings posted as comments on the pull request and fixed between rounds (the owner's rule).
- 2026-12-22: #5–#8 merged (every commit kept; 30 attribution trailers were removed from #5's messages first). D13's Go side moved to its own pull request, `feat/logs-session`, which runs at the same time as D11 and p1-foundation. Two more features are being planned in `.plan/sources/` and `.plan/history/`; their UI joins this rewrite once the owner approves their plans and screens.
- 2026-12-22: the owner approved the design and answered Q1–Q3. Order of work: fix the logs tests on #5, merge #5–#8 and the Docker pull request, then D11 and D13 as their own pull requests, then this rewrite. Every change reaches `main` through a pull request. Development runs in a GitHub Codespace; the Mac keeps only the source.
- 2026-12-22: the owner replaced the per-session Sources picker with two toggles, System and Agent, and asked for a Session column to query by (D13).
- 2026-12-22: the owner ruled that NightAgent works for a whole machine (D11) and asked for Docker over SSH (D12). Also from the owner's screenshots: Run shows Steps and Events as tabs, the rail has no group labels, Ask says Clear, the Logs filters and search sit on one line, and the Settings save bar floats in one fixed place.
- 2026-12-22: the owner ruled that time zones stay out of sight. Added D10, the time edge cases, and `TimeZone.svelte` to p1-foundation's shared components. Ask opens from a quiet header button instead of a floating pill. Settings gets every section of today's settings UI.
- 2026-12-21: the owner asked for chains as a React Flow style graph instead of lanes. Added D9 (Svelte Flow), renamed `web/src/lib/lanes/**` to `web/src/lib/flow/**`, and added the flow graph's edge cases and accessibility risk. The sketch's Tonight and Run pages show it.
