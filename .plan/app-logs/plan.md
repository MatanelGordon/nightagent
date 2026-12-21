# Plan: app-logs

**Status:** complete
**Created:** 2026-12-18   **Base branch:** `feat/recurring-prompts` at `d9df07d` (pull request 2 with `main` merged into it), see Amendments

| File | For |
|---|---|
| [spec.md](spec.md), [events.md](events.md) | What to build. Where files disagree, they win |
| this file | How, in which order, who owns which file |
| [workers.md](workers.md) | One brief per worker, and what the coordinator does |
| [tests.md](tests.md) | Every test, with its cases and what must come out |

Write a correction of any of them under Amendments here.

## Goal

Today NightAgent writes six kinds of lines to the system journal and drops many errors. When this is done, every important moment and every error is one structured record in rotated files, and the app has a Logs page to filter a chosen time range, query it with SQL and ask the report model about it.

It worked when: after a night with one failed step, the operator opens **Logs**, finds the cause with three clicks, gets the same rows with SQL, and gets an answer from the model that links to those rows, while the service has never sent rows outside the range. Acceptance criteria A1 to A25 in the specification are the full list.

## Two parts, two pull requests

| Part | Contains | Useful alone? | Branch |
|---|---|---|---|
| **1. The log** | 69 events, files, rotation, removal, hidden secrets, step logs with times and a limit, the journal, settings with their tab, documentation | Yes: the files and `journalctl` tell what happened, where and when | `feat/app-log` |
| **2. The Logs page** | Range, list, details, download, SQL, chat | Needs part 1 | `feat/logs-page` |

Part 1 can be merged and used while part 2 is built (Q7).

## Out of scope

As in "Not included" of the specification. For the build also: no change to the step log format, to `harnessoutput.go`'s decisions about a step's result, to what a report contains, or to the existing live view. No new Go dependency. No bundler and no Node for the build.

## Background

- `main` is `bf1f241`. It contains pull request 3 (answers as pages, Claude's offline settings, tabs in Settings). Only pull request 2 is open (`feat/recurring-prompts`, `085bd79`). It conflicts with `main` in 14 files: `CHANGELOG.md`, `Makefile`, `config.go`, `main.go`, `server.go`, `docs/API.md`, `docs/DECISIONS.md`, `docs/OPERATIONS.md`, `docs/README.md`, `scripts/e2e.cjs`, `testdata/offline-check.sh`, `web/app.js`, `web/index.html` and `web/style.css`. This plan changes nearly all of them, so it starts after that merge. Begin with `git fetch` and `origin/main`; a local `main` may be older.
- **Every pull request to `main` must pass the check "Unit tests"** (`.github/workflows/tests.yml`, a rule of the repository). It runs `make test` with Go 1.26.11 and no network for Go modules. The rule finds the job by its name, so renaming the job blocks every merge. A branch that is behind `main` may be merged. A direct push to `main` is refused unless that commit has passed.
- The history of `main` has one neutral author. Keep it: set author and committer by environment variables for each commit (copy them from `git log`), and change no Git setting.
- Go 1.21 language level, vendored modules, `GOPROXY=off`. The UI is plain JavaScript in classic deferred scripts, embedded with `//go:embed web`, so **a browser test sees a changed file only after `make build`**. Browser tests use Playwright with Chromium (`NIGHTAGENT_PLAYWRIGHT` names the folder of `playwright-core`).
- Decisions in `docs/DECISIONS.md` that bind this work: no dependency that the offline build would need; one writer process, guarded by the lock in the results folder; JSON state and no database on the server; direct vLLM client without proxy or redirects; HTML from a harness is untrusted; the page keeps `script-src 'self'`. None is changed. Two are added (see Decisions). That a missing folder does not stop the service is decided there for the scheduled folder only. The log folder gets the same treatment: keep `logs` out of `shareFolders` in `config.go`, whose folders are required, and name it in `doctor` and `diagnostics` separately.
- `e.mu` guards the engine. `e.loop()` runs every 250 ms under it. `api()` holds it for a whole request, so long reads must be routed before `api()`, as `/api/status` is.
- The step log is read by byte offset in `stream` and by line in `makeReport`.
- `testdata/fake-vllm` answers `/tokenize` and `/v1/chat/completions` with fixed text. `testdata/fake-claude` is steered by words in the prompt, such as `[FAIL]` or `[BUDGET:2]`, and makes no tool calls yet.
- `app.js` listens on the whole page: every `button[data-action]` is sent to the run API and every `[role=tab]` switches a Settings tab. The Logs page needs its own names (`data-log`) or an early return in both.
- `server.go` has a fixed list of the static files that it serves. A new script is a 404 until it is in there.
- The service can run under a base path (`server.base_path`). Every address the new files use, including the worker, the WebAssembly file and Monaco's folder, is relative to the page.

**Tried out before writing this** (`probe/`, run `node run.cjs SQLJS MONACO`, all 22 checks pass in Chromium under the app's policy): SQLite with the `logs` table of the specification, the read-only guard with eight ways around it, the filter through a temporary table, **Show in list**, stopping an endless query and filling a new worker, and Monaco with a language of our own, completion, hover and error marks. It is a test of the two parts, not of the page: the range from the server, the other tables and SQLite's messages in the editor are proved by the browser tests. Copy from it. Five things it found that are easy to get wrong:

- `explain pragma query_only = off` switches the guard off while SQLite only prepares it. So the text is checked first, and SQL of a person or the model never runs while the guard is off.
- `vs/editor` alone has neither completion nor hover. `vs/toggleHighContrast-CmI6H2gJ` must be loaded with it.
- Monaco starts its worker from a `blob:` address, which the policy blocks, unless `MonacoEnvironment.getWorker` is set.
- `sql.js` keeps the database in JavaScript's memory, so the size of the WebAssembly memory alone says nothing.
- `query_only` also blocks temporary tables, so the worker switches it off for its own statements.

Vendored files, from `https://registry.npmjs.org/sql.js/-/sql.js-1.17.0.tgz` (sha512 `HNdo5+2eSTEm7iLcfXUd2mjZX3Oe+5mJ0uDgIpirS7gSLHhZIw9kWDWxNcDVeFGEIBxJlkgo525g0CZJoH8GgA==`) and `https://registry.npmjs.org/monaco-editor/-/monaco-editor-0.58.0.tgz` (sha512 `Lj5hlfT4zdM5GSG9VxTHslWnwibGBvO6d9Mq/+9zmb1CkTZnib4+uAZUKl1zg+tMHRgY2OGax6hHKZNBtldR1g==`):

| File | Folder in the package | SHA-256 |
|---|---|---|
| `sql-wasm.js` | sql.js, `dist/` | `d6a9cc234ef1104c49d5c3756bc5c85e312213e9d072fdcdb4523089a51d0fcd` |
| `sql-wasm.wasm` | same | `6918fd54c1192011b85af0365a819411285bb5579b9ae6a7308778a1750a2765` |
| `vs/loader.js` | monaco-editor, `min/` | `35b59df80b41a8b73bf1ceb159b44f040567c2ab53f4e77a3d002d9dc39d55d1` |
| `vs/editor.js` | same | `019232b4930e6434e03ca43dbc1f0d0f92ded55b9b53c25e60109772f176af49` |
| `vs/editor-CG9c2pE-.js` | same | `bc34aecdb29d5f51297784776a071dc9627c63b91f9e421d0c50d601f038227a` |
| `vs/toggleHighContrast-CmI6H2gJ.js` | same | `08fd9c9e3ae64576dad42660a76563cbe34f4981690883048e5ca8f2ecc3e17b` |
| `vs/editor/editor.main.css` | same | `16c2e264aab4c80edefa5cd7c51c9ef3fbac1c5bb7df5e152cad0d745516084d` |
| `vs/assets/editor.worker-Dpo8bqBT.js` | same | `b9b9b312faf356e4da70df94fa1a79c7657bc1dcfa9934dcc50e1b38decaa4b9` |

**Test baseline:** `main` at `bf1f241` has 57 Go tests and `feat/recurring-prompts` 116, both pass. `make test` takes about a minute on GitHub. `make e2e` passes on `main`. `base` writes the numbers of the merged state under Amendments before the first change.

## Approach

1. **Own small logger, no library.** The record has a fixed shape, so `encoding/json` and one mutex are enough. Rotation libraries rename the active file or need a newer Go. One package-level value, like Go's `log`, because functions such as `git` and `updateIndex` have no engine at hand.
2. **A typed registry in one file.** An event is a Go value with name, level, meaning, hint and fields. The only way to write a record is `events.emit(eventValue, …)`. Tests keep code, registry and documentation equal.
3. **One choke point for steps.** `transition` gets the run and the event, so no state can change without its record.
4. **Files stay the source.** The server has no log database. It reads files for a range and turns session lines into short rows.
5. **SQL and the chat loop live in the browser.** The range is already there, the server stays small, and a long query cannot slow down the runs.
6. **JSON actions instead of tool calling**, because they work on a vLLM without special start options.

Looked at and not chosen: the official SQLite build (ES modules only, larger), DuckDB (larger), CodeMirror (needs a bundler; Monaco was asked for), sending whole logs to the model (a session is millions of tokens), a log database on the server (a second source of truth and a dependency).

## Architecture

```text
engine, runner, report, server, recurring
        │ emit(event, …)
        ▼
 events.go ── eventlog.go ──► logs/nightagent-*.jsonl      runner ─► steplog.go ─► <step>.log + <step>.times
 (registry)   (scrub, fold,   journal (stderr)                                        │
               rotate, remove)        │                                               │
                                      └────────────► logsread.go ◄── logsdigest.go ◄──┘
                                                          │ JSON lines for one range, in time order
                                            logsapi.go (routes, size, raw, download)
 ─────────────────────────────────────────────────────────┼──────────────────────────────── browser
                                     logs-db.js (fetches the range, keeps it as blobs, promises, clock)
                                                          │ blocks, calls
                                     logs-worker.js (SQLite in memory)
                                                          │
                                     logs.js (page frame, what is loaded, how the parts talk)
                          ┌───────────────────────────────┼───────────────────────────────┐
              logs-range.js, logs-list.js       logs-sql.js, logs-sqlite.js        logs-chat.js (loop)
                                                                                          │ one model call
                                                                  logschat.go ─► report.url (vLLM)
```

### Contracts, fixed by `base`

`base` commits these names and signatures with the simplest body that compiles and changes nothing. Then several workers can build on them at once. A worker who needs another signature does not change it alone (see [workers.md](workers.md), "When a contract is wrong").

**Go**

```go
// events.go: types and the 69 entries of events.md without chat.*, grouped by area
type eventDef struct {
	Name, Level, Meaning string
	Hint    string            // or Hints, by the value of one field
	Hints   map[string]string // "cause=cutoff" → text
	Fields  []fieldDef        // Name, Meaning, Optional, Cause (part of the key for folding)
	Folds, Retired bool
}
func define(d eventDef) *eventDef // adds it to the registry
var stepFailed = define(eventDef{Name: "step.failed", Level: "error", …})

type where struct{ Run, Step, Schedule string }
type fields map[string]any
type record struct{ … } // one line of the file, section 6.1 of the specification

func (d *eventDef) foldKey(at where, f fields) string // event, run, step, schedule, err and the fields marked as Cause

// eventlog.go. `base`: emit writes the journal line and calls `seen`. `log-writer`: everything else
func (l *eventLog) emit(d *eventDef, at where, message string, f fields) // never blocks on the engine, never fails
func (l *eventLog) open(s *settings) lastRecord                          // after the lock is held
type lastRecord struct{ Stop string; At time.Time }                      // clean, failed, unclean or none; time of the newest record
func (l *eventLog) configure(s *settings)                                // a settings change, at once
func (l *eventLog) tick(now time.Time)                                   // every 10 s: file still there, folded records due, files to remove
func (l *eventLog) close(d *eventDef, message string, f fields)          // writes what was folded, then this last record. A second call does nothing; without open() the record goes to the journal only
func (l *eventLog) scrubber() *scrubber                                  // a new one with the current and all earlier secrets; for range, raw line, ZIP and chat
func (l *eventLog) health() logHealth                                    // for GET api/logs
// l.now is the clock. l.seen gets every record in tests, of every level and before folding
var events = newEventLog(os.Stderr)                                      // files only after open()

// scrub.go. `base`: hides the given values. `log-writer`: the rest of section 6.7
func newScrubber(values []string) *scrubber // secret values: settings from 4 characters, environment and Claude settings from 8
func (s *scrubber) line(text string) string // whole line first, cut afterwards. Remembers an open private key, so one scrubber per file or text

// service.go: serve and runNow moved out of main.go, shutdown out of engine.go
func serve(ctx context.Context, s *settings, listen func(network, address string) (net.Listener, error)) error
func runNow(ctx context.Context, s *settings) error
func (e *engine) shutdown(reason string, err error) // signal or finished; with err it ends in service.failed. Also for an engine whose loop never ran
func (e *engine) close()                            // stays: shutdown("finished", nil)
// the engine gets `mode` (serve, run-now), `opened` (time.Time) and `previous` (lastRecord) for these records

// engine.go
type change struct {
	event *eventDef // nil is allowed only in recover, which writes one run.recovered per run
	state, note, message string
	fields fields
}
func transition(r *run, p *step, c change, at time.Time)
func (e *engine) trigger(by string, now time.Time) (*run, error) // schedule or manual. The one way to start the inbox: server, run-now and the nightly start call it
func (e *engine) createRun(now time.Time, items []prompt, source *origin, audit map[string][]byte, by string) (*run, error)
func (e *engine) noteMissedNight(last, now time.Time)
type startError struct{ Reason, File string; Leftover []string; Err error } // what trigger and createRun return: run_active, nothing, invalid_prompt, error
func (e *engine) discardRun(id string) []string                         // removes the folders of a failed start, returns what stayed
// resetStep keeps its parameters; control calls transition itself

// runner.go: outcome gets `started bool` (the program ran) and `git string` (the Git command that failed)
func lastLines(diagnostics string, s *scrubber) []string // hides, then cuts: 8 lines of 300 characters. For steps and the harness test
// server.go: testHarness returns the whole outcome

// report.go: one way to call the model server, for reports, the test and the chat
type modelCall struct {
	purpose string            // report, chat, test
	input   map[string]any    // the body; the chat adds response_format, stream, stream_options
	onText  func(string)      // set: the answer is streamed
}
func (m *reportModel) send(ctx context.Context, c modelCall) (modelReply, error) // text, usage; the error has status and the server's message
```

These come later, from the worker that is named:

```go
// steplog.go, log-runs
type outputState struct{ State string; At time.Time; LimitMB, KeepDays int } // step.Output in run.json: cut or removed
func openStepLog(path string, limit int64, at where) (*stepLog, error) // limit: bytes this attempt may add, 0 is none
func (l *stepLog) write(line string)
func (l *stepLog) close() error

// logsread.go, logsdownload.go, logschat.go: page-frame commits them as stubs, page-reader and page-chat fill them
type logRow struct{ … } // the row of the specification, section 11
func (e *engine) logSize(q logQuery) (logSize, error)
func (e *engine) logRange(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error)
func (e *engine) logRaw(ref, view string, offset, length int) (logText, error)
func (e *engine) logDownload(w http.ResponseWriter, r *http.Request, q logQuery)
func (e *engine) logChat(w http.ResponseWriter, r *http.Request)
```

- `newEngine` takes the lock, opens the log and recovers the runs, in this order. If the recovery fails it closes the log with `service.failed` and then gives the lock back. `serve` and `runNow` write `service.failed` for every error that comes without an engine; after the first one, `close` does nothing more. `serve` uses `newEngine` instead of `openEngine`, listens, writes `service.started`, and then starts the loop and the schedules. It waits for the goroutine that shuts the web server down before it closes the engine.
- Lock order: `recurring.files`, then `e.mu`, then the log's own lock. The log never calls the engine.
- `1 MB` in every `logs.*` setting is 1,048,576 bytes.
- `logsapi.go` reads and checks every parameter, holds the limit of four requests, and calls the functions of the reader and the chat. `base` routes `api/logs` to it before `api()`; until `page-frame` it answers 404.
- `webassets.go` decides which files of `web/` are served, with type, cache and policy, so `server.go` needs no change for a new file.

**Browser** (classic scripts, like the existing files; fixed by `page-frame`)

```js
// logs-db.js, logs-worker.js. Every call but sqlOf returns a promise.
// One call runs at a time, the others wait. When a worker has to be ended, a new one gets the blobs and the view again,
// and the waiting calls run then. The page reads the network, so a load goes on meanwhile.
logsDB.load({from, to, app, steps, allSteps}, onProgress) // replaces all rows → {rows, damaged, complete, moreFrom, note, reason}
logsDB.loadFrom(onProgress)           // "Load from 02:14": replaces all rows, goes on behind the last ones
logsDB.add({app, steps, allSteps}, onProgress) // Continue, Follow, a session. Uses `last` of each source by itself → the same plus {events: {name: n}}
logsDB.stopLoad()
logsDB.query(sql, {limit, timeout, owner}) // owner: 'sql' or 'chat' → {columns, rows, more, ms}
                                      // rejects with {kind: 'sql'|'time'|'stopped'|'refused'|'memory'|'replaced', message}
logsDB.check(sql)                     // → null or {message}
logsDB.stopQuery(owner)               // only the calls of this owner
logsDB.view(filter)                   // → {count}; the list shows this filter from now on
logsDB.page(from, count)              // → rows of the view
logsDB.place(id)                      // → position in the view, or -1
logsDB.row(id)                        // → the row, also when the view hides it
logsDB.counts(filter)                 // → {levels, events, runs, steps} for the chips and menus
logsDB.sqlOf(filter)                  // the text behind "Show as SQL"
logsDB.export(sql, 'csv'|'jsonl')     // → {blob, rows, complete}
logsDB.state                          // {load, range, rows, bytes, sources, complete, moreFrom}; `load` grows with every new range

// filter: {text, levels: [], events: [], run, step, schedule, from, to, sql}. `sql` is a query whose ids limit the list.

// logs.js. The frame, the addresses #logs…, and how the parts talk. Parts know only this.
logsPage.register(name, part)         // name: 'range', 'list', 'sql', 'ask'
// part: {open(element), leave(), show(input), stop()}. All four are optional.
//   show: 'sql' gets {sql, run}, 'ask' gets {text}, 'list' gets {id}, 'range' gets {from, to, app, steps, allSteps}
//   stop: ends what the part has running and resolves when it has ended
logsPage.load(range)                  // 1. stop() of all parts 2. event 'load' 3. logsDB.load, with event 'progress' 4. event 'rows'
logsPage.more(kind)                   // 'continue' or 'from', with 'progress' and 'rows'
logsPage.addStep(run, step)           // → {rows, events, session}
logsPage.showRow(id) ; logsPage.openSql(sql, {run}) ; logsPage.ask(text) // bring the part to the front and call its show
logsPage.setFilter(filter)            // logsDB.view, then event 'filter'
logsPage.on('load'|'progress'|'rows'|'filter'|'info', listener) // 'progress' has {rows, bytes}
logsPage.info                         // GET api/logs and api/logs/events, read again every minute and after a failure
```

Each file of `page-list`, `page-sql` and `page-chat` is one function that calls itself and leaves nothing global: two classic scripts with the same top-level `const` make the second one fail completely. Go helpers of part 2 begin with `logRead`, `logDigest`, `logDownload` or `logChat`. The chat compares `logsDB.state.load` before each step with the value at the start of the question and ends when it differs (A25).

**Fixtures** in `testdata/logs/`: `night/` (a share with one night: records with every event that can be in a file, except `login.refused`, because question 10 needs a night without it, and `chat.*`, which the registry gets last; step logs of the four harnesses with `.times`, `run.json`, the facts of the ten questions in [tests.md](tests.md)), `range.jsonl` (the exact answer of `api/logs/range` for it) and `overview.txt`. `page-samples` writes `range.jsonl` by hand from the specification; after that it belongs to `page-reader`, whose tests must produce it. The browser tests of list, SQL and chat get it through a Playwright route. So the workers test against the same truth without waiting for each other. A test that starts the service on `night/` works on a copy with `logs.keep_days: 0`, because the night has a fixed date and would be removed one day.

**Tool calls in samples.** The eight files in `testdata/harness` have none. `page-samples` records four more, `<harness>-tools.jsonl`, with one command that works and one that fails: `.plan/harness/gates/mock-provider.py` answers a prompt with `[RUN: command]` by calling the harness's own shell tool, and `check-vm.sh` beside it shows how the four real programs are started against it. The stand-in makes one tool call per session, so each program is recorded twice, once with each command, and the two are put in one file. Remove names, home folders and ids that are not needed. `fake-claude` gets `[TOOL:command]` and `[TOOLFAIL:command]`, which write the same lines as the Claude sample. If a program cannot be recorded, take the shape from its published source, name the source in the test, and say so under Amendments.

## How the work is split

![Workers, what each waits for, and the two pull requests](diagrams/work.svg)

| Wave | Workers at the same time | Starts when | Ends when |
|---|---|---|---|
| 0 | `base` | Q1 is settled and the base is green | `make test` and `make e2e` pass, nothing has changed for the operator except the new tab **Logs** in Settings |
| 1 | `log-writer`, `log-runs`, `log-service`, and for part 2 `page-frame`, then `page-samples` | `base` is merged | Each one's tests pass on the branch of its part |
| 2 | `log-join` | `log-writer`, `log-runs`, `log-service` are merged | **Pull request "part 1"** is reviewed and green |
| 3 | `page-reader`, `page-list`, `page-sql`, `page-chat` | `log-join`, `page-frame` and `page-samples` are on `feat/logs-page` | Each one's tests pass on `feat/logs-page` |
| 4 | `page-join`, then the reviews | All of wave 3 are merged | **Pull request "part 2"** is reviewed and green |

- Never more than four at once. In wave 1 `page-samples` takes the first free place, because nobody waits for it before wave 3.
- The longest chain is `base`, `page-frame`, `page-list` or `page-chat`, `page-join`. If there are only two places, give them to `page-frame` and the `log-*` workers first.
- One person alone takes the workers in the order of the table. Nothing else changes.

### Who owns which file

At any time a file has one owner. "Later" names who owns it after the first one is merged. Everything not in a worker's rows is off-limits for that worker.

| Path | Change | First owner | Later |
|---|---|---|---|
| `config.go`, `nightagent.example.yaml`, `docs/CONFIG.md`, `web/settings-help.js` | `folders.logs` and `logs.*` without the three of the chat | `base` | `page-frame`: the three of the chat |
| `logsettings_test.go` | new | `base` | `page-frame` |
| `web/settings.js` | new: Settings moved out of `app.js` (787 lines), in a commit of its own | `base` | |
| `Makefile` | the targets of [tests.md](tests.md); then the one for the event list | `base` | `log-join` |
| `scripts/run-tests.sh`, `scripts/e2e-logs.cjs`, `scripts/e2e-logs-settings.cjs` | new: runner of chosen Go tests, runner of the browser parts, the first part | `base` | |
| `events.go`, `events_test.go` | new: registry | `base` | each `log-*` worker for the entries of its own events, see the rule in [workers.md](workers.md) |
| `eventtest_test.go` | new: `captureEvents`, `addEventCases`, `TestEveryEvent` | `base` | |
| `eventlog.go`, `scrub.go` | new: write, fold, rotate, remove, journal, health; hide secrets | `base` | `log-writer` |
| `eventlog_test.go`, `scrub_test.go` | new | `log-writer` | |
| `engine.go`, `runner.go`, `report.go`, `nightagent_test.go`, `harness_test.go` | signatures, then events of runs, steps, worktrees, reports and the nightly start | `base` | `log-runs` |
| `steplog.go`, `steplog_test.go`, `eventcalls_runs_test.go` | new: step log with times, limit and removal; rows of the event table | `log-runs` | |
| `main.go`, `service.go`, `server.go`, `diagnostics.go`, `recurring_dispatch.go`, `pages_test.go`, `recurring_dispatch_test.go`, `recurring_overlap_test.go` | signatures, routing; then events of the service, requests, prompts, tests and schedules | `base` | `log-service` |
| `pages.go`, `recurring_api.go`, `recurring_files.go`, and the other recurring tests | events | `log-service` | |
| `service_test.go`, `eventcalls_service_test.go` | new | `log-service` | |
| `eventscomplete_test.go`, `eventnight_test.go` | new: nothing is missing, a whole night with real files | `log-join` | |
| `.github/workflows/tests.yml` | one more step in the same job: the race detector | `log-join` | |
| `docs/EVENTS.md`, `docs/LOGS.md` | new; the first is generated | `log-join` | `page-join` |
| `README.md`, `CHANGELOG.md`, `docs/README.md`, `docs/API.md`, `docs/OPERATIONS.md`, `docs/DECISIONS.md`, `docs/MIGRATION.md`, `testdata/offline-check.sh` | part 1 | `log-join` | `page-join` |
| `testdata/logs/night/**`, `testdata/logs/overview.txt`, `testdata/harness/*-tools.jsonl`, `testdata/fake-vllm/main.go`, `testdata/fake-claude/main.go`, `logsfixtures_test.go` | new fixtures and samples; new words of the stand-ins | `page-samples` | |
| `testdata/logs/range.jsonl` | new: the exact answer for the night | `page-samples` | `page-reader` |
| `webassets.go`, `webassets_test.go` | new: static files; then vendored files, cache and the worker's policy | `base` | `page-frame` |
| `logsapi.go` | answers 404; then routes, parameters, limits, `GET api/logs`, `GET api/logs/events` | `base` | `page-frame` |
| `logsapi_test.go` | new | `page-frame` | |
| `eventslogs.go` | new: the 15 `session.*` events; then the two `chat.*` | `page-frame` | `page-chat` |
| `web/index.html`, `web/app.js` | script tags without Settings; then navigation, routes, **Logs** buttons | `base` | `page-frame` |
| `scripts/e2e.cjs` | it has a fixed list of the Settings tabs; then navigation | `base` | `page-frame` |
| `web/style.css` | navigation | `page-frame` | |
| `web/vendor/**`, `LICENSES/sqljs.txt`, `LICENSES/monaco.txt`, `LICENSES/monaco-third-party.txt` | the eight files above, unchanged, in `sqljs-1.17.0/` and `monaco-0.58.0/`, with `SHA256SUMS` | `page-frame` | |
| `web/logs.js`, `web/logs.css`, `web/logs-db.js`, `web/logs-worker.js`, `scripts/e2e-logs-frame.cjs` | new: frame, state and database, the browser contract | `page-frame` | |
| `logsread.go`, `logsdownload.go` | stub, then reader, files and ZIP | `page-frame` | `page-reader` |
| `logsdigest.go`, `logsread_test.go`, `logsdigest_test.go`, `logsdownload_test.go` | new: session line to rows; tests | `page-reader` | |
| `web/logs-range.js`, `web/logs-list.js`, `web/logs-list.css` | stub, then range, sources, list, filters, details, follow, yellow line, download menu | `page-frame` | `page-list` |
| `web/logs-sql.js`, `web/logs-sqlite.js`, `web/logs-sql.css` | stub, then editor, language, results | `page-frame` | `page-sql` |
| `logschat.go`, `templates/logs-chat.txt`, `web/logs-chat.js`, `web/logs-chat.css` | stub and the text of section 9.5, then one model call, loop and panel | `page-frame` | `page-chat` |
| `scripts/e2e-logs-list.cjs` | new | `page-list` | |
| `scripts/e2e-logs-sql.cjs` | new | `page-sql` | |
| `logschat_test.go`, `scripts/e2e-logs-chat.cjs`, `scripts/logs-chat-check.cjs` | new: tests, the ten questions | `page-chat` | |
| `scripts/e2e-logs-night.cjs`, `logssecrets_test.go`, `scripts/check-dist.sh`, `docs/screenshots/**`, `release/**` | one test of everything with the real service; secrets in every way out; licences in the release; pictures; the release file | `page-join` | |

`docs/EVENTS.md` is written by `make event-docs` and never by hand. `page-frame` and `page-chat` add events, so the coordinator runs that command and commits the result when `log-join` comes into `feat/logs-page` and again after `page-chat`.

## Test strategy

[tests.md](tests.md) has every test with its cases, a row for each event that says how a test causes it, the browser parts, the checks by hand, and the edge cases with their status. In short:

```bash
make test                        # every merge, and the required check on GitHub
make e2e                         # every merge; also runs all logs parts
make test-only TESTS="TestA"     # while working: Go tests by name; fails if a name fits none
make e2e-logs PART=sql           # while working: one browser part
make offline-check               # on Linux, before each of the two pull requests
```

The first two and the last exist today, the others come with `base`. `make offline-check` starts the packaged Linux programs, so it needs a Linux machine or VM, and once `make toolchains` with a network before it.

- **Each event has a test that causes it**, and three tests compare registry, code, cases and documentation, so none can be forgotten.
- **Nothing waits for the clock.** The log has its clock as a function and one `tick`.
- **The browser parts do not need the server side.** They get the fixture through a route; one part at the end uses the real service.
- **Coverage:** 85 % of statements in new Go files; browser code by flows. Vendored files only by checksum.

## Definition of done

**Part 1**

- The criteria that [tests.md](tests.md), section 7, gives to part 1 have passed, and the VM checks 1 to 6.
- `docs/LOGS.md` says where the files are, how to read them, what is hidden and what that cannot promise; `docs/EVENTS.md` lists every event; CONFIG, OPERATIONS (replaces the `journalctl` advice as the first step), DECISIONS, MIGRATION (new settings, going back to an older release), README and CHANGELOG are up to date.

**Part 2**

- A1 to A23 and A25 have a passing test or a recorded check, and A24 was run with the operator or they chose to skip it.
- `docs/LOGS.md` also covers the page, SQL examples and what reaches the model. New screenshots without names, home folders or addresses.

**Both**

- Two review passes over the whole change by someone who did not write it, the last one without an open finding of high weight. One of the passes looks only at security.
- The release builds offline and contains the licences. The file in `release/` is 150 MB, so it is built again once, at the end of part 2, with Go 1.26.11. Ask the user for the version number then: three files called 0.1.1 already exist, and older releases refuse a settings file with a `logs` section.
- Merging a pull request is the user's decision.

## Risks and unknowns

- Which model the operator's vLLM runs, and with which context, is not known. A small model may write wrong SQL -> examples in the instructions, SQLite's own message back, limits, and A24 before release.
- Monaco's loader for pages without a bundler is marked as outdated by its authors, and one needed file has an internal name -> the version is fixed, its checksum is tested, and the plain text field is the fallback. Nothing depends on later versions.
- Pull request 2 changes the same files -> this starts after it is merged (Q1).
- Five workers in wave 1 build on signatures that nobody has used yet -> `base` uses every one of them in real code before it ends, and [workers.md](workers.md) says how a wrong one is changed.
- A record is written while the engine lock is held -> one short write without waiting for the disk, measured by `BenchmarkEmit`. Removing old files runs outside the lock.
- Hiding secrets cannot be complete -> said in the documentation and on the chat panel.
- The program grows by 5.7 MB with part 2 -> accepted, the release file is 150 MB because of the Go tools in it.
- The lines of Copilot and Pi for tool calls are not recorded yet -> `page-samples` does it before the digest is written; an unknown shape becomes `session.other` and nothing breaks.
- Q1: On what should the work start: `main` after pull request 2 is merged, or `main` as it is now without the events of recurring prompts -> your call; recommend after pull request 2; default after pull request 2
- Q2: What may the chat read: NightAgent's records and the agents' sessions in the chosen range, or only NightAgent's records -> your call; recommend both, because the reports already send session text to the same server; default both
- Q3: How long is the agents' full output kept: forever as today, or removed 90 days after the run (answers and reports stay) -> your call; recommend 90 days, because it is by far the largest log and you asked for rotation everywhere; default forever, because an update should not delete anything you did not agree to. Either way one attempt stores at most 200 MB
- Q4: Did "when an evil happened" mean an eval, the script of a recurring schedule being run: yes or something else -> your call; recommend yes; default yes
- Q5: Where is the chat history kept: only until the page is reloaded, or saved on the server -> your call; recommend until reload; default until reload
- Q6: Should commands that are typed in a terminal (doctor, setup, schedule) be logged too: no or yes -> your call; recommend no, they print their result there and only one process may write the files; default no
- Q7: Should the log and its rotation be merged by themselves, before the Logs page is ready: yes, as two pull requests, or no, everything together -> your call; recommend two, because the log is useful alone and each change is easier to review; default two

## Decisions

The project records decisions in `docs/DECISIONS.md`, not in `.adr/`. Two lines are added there, the first with part 1, the second with part 2:

- Logs are files in the share with one typed event per record, and there is no log database on the server. SQL runs in the browser on a range the operator chose.
- SQLite and Monaco are shipped as unchanged files with fixed versions and checksums, and only the SQLite worker may compile WebAssembly.

## Amendments

- 2026-12-19: changed after the first review round (Copilot with `gpt-6.3-astra`, and a fresh reviewer): time order across sources, limits per call and per question, start and stop order, folding only for seven events, the browser contract, tool-call samples, who proves what.
- 2026-12-19: changed after the second round (Copilot with `gpt-6.2-sol`, and a fresh reviewer): the guard for SQL, loading in the page instead of the worker, limits for all rows together, steadier times for sessions, folding for ten minutes with all causes apart, last record after a failed start, `schedule.waiting` and `schedule.missed`, optional fields, the order of phase 1, how the parts of the page reach each other.
- Suggested in round 2 and not taken: a log that writes from memory in the background (the state files block the same lock on the same share); a question to the operator before the chat reads a session (Q2 covers it, and the chat shows it); fixing the model server's address for one question (only the operator can change it); logging evals of a preview (their result is on the page).
- 2026-12-19: pull request 3 was merged and `main` got its required check, so the base changed. The one large foundation was split: signatures first (`base`), then workers by file, in two parts that can be merged one after the other. Tests moved to `tests.md`, briefs to `workers.md`. A fresh reviewer then walked each brief against the code: the workers of wave 1 no longer need folding or hiding from each other, `TestEventsTogether` proves both with the real parts, and four tests were described in a way that could not work. New: Q7, `trigger` as the one way to start the inbox, `lastRecord`, `tick`, `service.go`, `webassets.go`.
- 2026-12-19, **answers of the operator**, before the first change:
  - Q1: start now, stacked on pull request 2. The branch `feat/app-logs` starts from `d9df07d`, the merge of `main` into `feat/recurring-prompts` that another session made and had not pushed yet. If that branch moves, `feat/app-logs` is rebased onto it.
  - Q2: both, records and sessions. Q4: yes. Q5: until reload. Q6: no.
  - Q3: **a week**. `logs.step_keep_days` defaults to 7, 0 keeps the output. The specification is changed to say so. Because an update now removes old step output, `CHANGELOG.md` and `docs/MIGRATION.md` say it plainly.
  - Q7: **one pull request with both parts**, on one branch `feat/app-logs`. The waves stay as planned; `feat/app-log` and `feat/logs-page` are not made, every worker merges into `feat/app-logs`. "Pull request part 1" in the waves means: part 1 is complete and green on the branch.
  - The release file is rebuilt as `nightagent-0.2.0.zip`.
  - Workers: codex has no allowance and Copilot bills overage, so the operator chose `ori codex` with the free Nemotron model (`nvidia/nemotron-3-ultra-550b-a55b:free`). Following the operator's own routing rule (Claude for orchestration and complex work, codex for simpler tasks), workers of weight *highest* run as Claude subagents and the others on Nemotron. Every review round has a Claude reviewer and a Nemotron reviewer.
- 2026-12-19, **text parts of a chat call**, fixed by the coordinator so that `fake-vllm` (stand-ins worker) and `page-chat` agree: in `{results}` a result is one header line with the column names and one line per row, columns separated by ` | `. `{work}` has one line per lookup that begins with `- `, then the action, then its target or query, then `: ` and the result in short, e.g. `- load 2026-12-18_1700/02a-refactor.md: 2,812 rows`, `- sql select …: 9 rows`, `- read 2210: part 1 of 2`. The overview keeps the lines `RUNS <run>: …` and `FAILED [#<id>] <step> …` of section 9.5.
- 2026-12-19, **after review round 1** (fix-calls): `transition` saves first (a `save` function in `change`) and writes its record only when the save worked; a session id that cannot be saved gives `run.state_failed` and no step record; a `run.json` with an unsafe step name stops the start like an invalid run id; `request.handled` leaves out the polls of the Prompts and Schedules pages; `resultHasPage` at start gives `run.overview_failed`. events.md and tests.md are changed to match.
- 2026-12-19, after review round 1 (fix-log): the scrubber's rule for secret names of environment and Claude variables is a whole-word rule of its own (`secretName`), not the broader `secretKey` of the settings page, which stays as it was; spec 6.7 says so. `logs.total_mb` has an upper limit.
- 2026-12-19, after review round 1 (fix-reader): a session read with `after` goes on from the state of the previous read (spec 7.2 changed); a raw download takes one of the four places, a raw part waits for one; a log file the service may not read is skipped with a note.
- 2026-12-21: pull request 2 moved on (Node instead of goja); its latest (`446aee2`) is merged into this branch. Two commits of this branch that carried the account's name were given the neutral author by `git filter-branch` over `origin/feat/recurring-prompts..feat/app-logs` only, so pull request 2's commits keep their hashes. The release is `release/nightagent-0.2.0.zip` (250 MB with Node), built with Go 1.26.11; the 0.1.1 zip is gone from `release/`.
- 2026-12-21, after the pull request was opened, **the operator asked for the release to carry enough tools to change its code on the machine**. The zip already had the source, Go and Node, but only `rebuild.sh` used them. Added: `test.sh` (the checks of `make test` on `src/`, offline, without Make), `dev.sh` (any command in `src/` with those tools), `install.sh --program FILE` (installs a rebuilt program after checking that it is a NightAgent that runs here), and a part of `check-dist.sh` that proves it on the zip: the tests of the source, a change of the version, its rebuild and installation, a refused file, and the way back. Browser tests (Playwright, Chromium) and the race detector (a C compiler) stay out of the zip. Reviewed by a fresh Claude reviewer; the Nemotron run was refused by this session's permission rules. The operator then said "open a pr when you're done", so it goes as its own pull request from `feat/release-dev-tools`, stacked on #5 as #5 is on #2. #5 stays as it was reviewed.
