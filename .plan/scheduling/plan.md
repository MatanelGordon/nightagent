# Plan: scheduling

**Status:** approved 2026-12-23 (the owner approved the design and the sketch: "UI is PERFECT! go for it")
**Created:** 2026-12-23   **Base branch:** `main` after `feat/history` has merged (see [Build order](#build-order))
**Delivery:** one pull request, `feat/scheduling`, holding the whole feature (the owner prefers one pull request per whole feature). Three work packages build it on that branch.
**Review for the owner:** [review.md](review.md) · **Approved sketch:** [sketch/prompts-schedule.html](sketch/prompts-schedule.html) (the coordinator also puts it at `.plan/svelte-ui/sketch/prompts-schedule.html` in the Svelte plan)
**Replaces:** the file-name design of chain joins (`3a2b-merge.md`), which the owner dropped on 2026-12-23. No `chain-joins/` folder was written.

## Goal

Today a file dropped into `folders.inbox` is scheduled by its name: `scanPrompts` reads `^(\d+)([a-z]?)…\.md$`, the number is the step, the letter the chain, and the nightly start runs every file it finds. After this plan:

- A file in a folder (or, once the sources plan lands, an S3 bucket) only **waits**. A prompt is **scheduled** only through the Prompts page or `POST /api/queue`.
- Scheduling copies the prompt's bytes, byte for byte, into NightAgent's **queue** (`results/.queue/`). Later edits or deletes of the waiting file change nothing.
- The queue is a graph: an entry runs **after** the last step of one chain (it continues that chain), after the last steps of several chains (a **join**), or starts a **new chain**.
- A join waits for every parent, then runs once in a **new session** given every parent's answer. A failed parent skips the join and what follows it. After a join, the joined chains continue as one chain.
- The next start (nightly or Run now) takes the whole queue as one run, exactly as it takes the inbox today.
- Existing installs keep working: the old inbox is imported into the queue once by its old names, and keeps "schedule new files by their name" on.

**Success signal**
- `POST /api/queue` three times (a new chain from `1a.md`, a new chain from `1b.md`, then `merge.md` with `after: ["1a","1b"]`) answers 201 each; `GET /api/queue` shows two chains and one join. The next start makes one run whose `merge.md` step has `after: ["1a.md","1b.md"]`, starts only after both finished, runs in a fresh session (`step.started` has `resuming: false`) and its harness prompt begins with both answers (`TestQueueJoinEndToEnd`, fake harness).
- With `1a.md` failing, `merge.md` and everything after it end `skipped`, `step.skipped` names `1a.md` as `because` (`TestRunGraphJoinSkips`).
- Editing or deleting the waiting file after scheduling changes nothing in the run: the archived bytes equal the bytes at scheduling time (`cmp`; `TestQueueBytesExact`, `TestQueueAPI/source changed`).
- A configuration file without `folders.schedule_by_name` behaves as today: every existing test passes unchanged, and a file dropped into the inbox runs at the next start.
- On the first start of this release the inbox's runnable prompts appear in `GET /api/queue` with `from: "upgrade"`, and `queue.imported` is in the log; the next start runs each of them exactly once (`TestQueueImportUpgrade`).
- `make test` passes in a Codespace after each work package merges into `feat/scheduling`, and the "Unit tests" check is green on the pull request's exact head before it merges.

## Out of scope

- Any UI code. The old `web/*.js` gets nothing. The Svelte plan absorbs [UI requirements](#ui-requirements-for-the-svelte-plan) (owner `p2-schedule-ui`).
- Adding a step to a run that has already started (Q2).
- Reordering chains in the queue, and per-chain priority (Q1). Chains start in the order they were scheduled.
- Forks: an entry can only follow last steps, so no step ever has two successors.
- Joins by file name (`3a2b-x.md`): dropped by the owner. File names no longer decide chains, except in the "by name" compatibility option.
- Giving an ordinary (single-parent) step its parent's answer (Q3).
- A `nightagent` command that schedules or prints the queue: the owner named the Prompts page and the API as the only two ways.
- Per-prompt files and the shared `context/` folder: the sibling plan `../prompt-files/`. This plan reserves `files/` in each entry's folder for it and nothing more.
- Several sources and S3: the sources plan, amended below. This plan knows one source, `folders.inbox` (`""`).
- Release zips (`release/`), and `docs/MIGRATION.md`.

## Background

Read at `feat/history` `643adaf` with H1's work in progress, since committed as `b52610b` and `a4b024c`; `feat/history` is `main` `1513fe5` plus D11 (`14fcde9`, no Git management, prompts run in a working folder).

**How a prompt reaches a run today**
- `engine_start.go:dispatchInbox` (under `e.mu`) → `trigger(by, now)` → `snapshotInbox(now, by)` → `scanPrompts(s, inbox)` → `createRun(now, items, nil, nil, by)` → `writeRun` → in `move` mode `clearInbox(id, items)`. `POST /api/runs` (`server.go:230`) and `nightagent run-now` (`service.go:167`) call the same `trigger("manual", …)`.
- `scanPrompts` (`prompts.go:100`): `os.ReadDir`, skips non-`safeName` and non-regular entries (so folders are already ignored), parses each name with `chains.pattern` (default `^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$`), marks a non-matching name `Ignored`, sorts by chain then order, and marks a duplicate step of a chain with an `Issue`. One issue refuses the whole start (`invalid_prompt`). A name such as `3a2b-merge.md` does not match today and is ignored.
- `writeRun` writes each `p.Raw` into `archive/<run>/<name>` (mode 0600, through a `.snapshot-*` folder and a rename), then `results/<run>/.state/run.json`, the commit point. H1 added `Trigger`, `Source`, `File`, `RerunOf` and digests for reruns.
- `clearInbox` removes an original only while its bytes equal `p.Raw`; a changed one stays (`prompt.kept`). `keep` and `copy` leave originals, so they run every night.

**How chains run today** (`engine_dispatch.go:advance`)
- One pass over `r.Steps` in order. `chainState[p.Chain]` is `""` (ready), `pending` or `blocked`; a step launches when its chain's state is `""`. After a failed, canceled or skipped step the chain is `blocked` and every later step is `skipped`, with `because` = the first blocker (`blocker[chain]`).
- `active[p.Chain]` marks chains holding a slot (running, retrying, waiting for budget). A new chain starts only while `len(active) < chains.max_parallel_chains` (shown as "Prompts at once" after D11).
- Steps do **not** share sessions. Each step starts a new session; `step.Session` is resumed only by that step's own retries, with `templates/continue.txt` as the prompt (`harness.go:commandArgs`). `docs/DECISIONS.md` line 8: "A chain is only the order of its steps."
- In-place Retry and Rerun (`engine_control.go:control`) requeue a step and the later steps of its chain (`q.Chain != p.Chain → continue`).
- `{branch}` is `chains.branch_pattern` with `{chain}` = `p.Chain` (`harness.go:branchName`).
- A step's `workdir` is its own front matter, else `harness.workdir` (`runner_attempt.go:stepWorkdir`). No step inherits another's.

**Conventions to follow**
- New APIs that manage the lock themselves are dispatched in `server.go:api` before `e.mu` is taken (`schedules`, `history`) and use `scheduleError{error, code, fields, retryable}`, `respondError`, `readScheduleBody` (8 MiB, UTF-8, strict JSON), and `ETag` / `If-Match` (`recurring_api.go:requiredTag`).
- Non-GET requests need `Content-Type: application/json` (415) and are refused with `Sec-Fetch-Site: cross-site` (403).
- Atomic writes: `atomic(path, b, mode)` (temp file, fsync, rename, fsync of the folder). Staged folders with a rename are the pattern of `recurring_files.go` and the history sweep.
- Events: `define()` anywhere; every event needs a use, a case (`addEventCases`) and a line in the registry; history's H1 makes the registry extendable with `registerEventLines` (binding decision X2). `docs/EVENTS.md` is generated (`make event-docs`), never merged by hand.
- Settings: a key in `config.go:defaults()` is valid everywhere; `validate` errors start with the key; environment `NIGHTAGENT_<SECTION>_<KEY>`. Older releases refuse unknown keys.
- The repository keeps decisions in `docs/DECISIONS.md` (no `.adr/`).

**Prior decisions honoured**
- `run.json` is the commit point; one run works at a time; the oldest unfinished run owns the slot (`docs/DECISIONS.md` lines 5, 20).
- History (`.plan/history/plan.md`, binding decisions X1–X4): the archive plus `run.json` is history; `prompt.Source`, `prompt.File`, `step.sourceFile()`, `RerunOf`, `enqueuePrompt` (never replaces, the caller does not hold `e.mu`), `registerEventLines`.
- D9 of the Svelte plan: chains are drawn with Svelte Flow; node positions are computed by us.

**Test baseline:** `make test` passes on `main`; in a Codespace it takes about 2 minutes (Go tests about 100 s plus `node --check`). CI's required check "Unit tests" (`.github/workflows/tests.yml`) runs `make test` and `make test-race TESTS="TestEventLog TestStepLog"`. Not re-run on this Mac.

## Approach

1. **The queue is NightAgent's state, beside the runs.** `results/.queue/queue.json` is its commit point, one folder per entry holds its bytes. It lives under `results/`, so the single-writer lock (`results/.nightagent.lock`) protects it, and `recover()` skips it (dot name). Rejected: a queue folder in the share root, which invites hand edits that break byte fidelity; keeping entries in the source, which breaks "later edits change nothing".
2. **A run is still made from a list of prompts.** `snapshotInbox` keeps its name and signature. It now builds that list from the queue, plus the by-name files of the inbox when the inbox schedules by name, and hands it to `createRun` in an order in which every step comes after its parents. `createRun`, `writeRun`, the archive, history and reports stay as they are.
3. **Steps wait for steps, not for chain letters.** A step gains `after` (the names of the steps it waits for). `advance` computes each step's state from its parents instead of from `chainState[chain]`. For a run whose steps have no `after` (every run before this release, recurring runs) the parents are the previous step of the same chain, which gives exactly today's behaviour. Slots stay per chain lane, so a join holds one slot.
4. **Only last steps can be followed.** `POST /api/queue` accepts `after` only for entries that have no successor yet. So every entry has at most one successor, no cycle can form, removal can splice the graph, and each lane is a path. The API still validates the graph on every load and change.
5. **Compatibility is one per-source switch.** `folders.schedule_by_name` keeps today's behaviour: at each start the inbox's files are scheduled by name, in memory, together with the queue. Its default is `true` for configuration files that lack it (every upgraded install), and the example configuration that fresh installs get sets it to `false`. A one-time import shows the old inbox in the queue right after the upgrade.

Rejected:
- A join by file name: dropped by the owner.
- Resuming a parent's session in a join: the owner chose a new session with every parent's answer, and no step resumes another step's session today.
- Forks after a join (`4a` and `3b` both after `3a2b`): the canvas lets a prompt follow only last steps, so the joined chains continue as one.
- Persisting the by-name files into the queue at each start: a start that fails after that would leave both the files and their entries, and the next start would run them twice.

## Architecture

### Words

| Word | Meaning |
|---|---|
| waiting file | a Markdown file in a source (today only `folders.inbox`). It does nothing by itself, unless its source schedules by name. |
| entry | a scheduled prompt in the queue: its own copy of the bytes, a name, a chain and `after`. |
| chain | a lane of entries. A new chain gets the lowest free id `a`…`z`, then `aa`…; a continuation takes its parent's chain; a join takes the chain of its first parent in queue order. |
| last step | an entry that no other entry names in `after`. Only last steps can be followed. |
| label | `<position><chain>`, such as `2a`: the entry's place along its chain, counted from 1. Labels are for people and may change when an entry is removed; ids never change. |
| join | an entry with two or more `after`. |

### Data on disk

| Where | What | Written by | Removed by |
|---|---|---|---|
| `results/.queue/queue.json` | `{"version":1,"revision":"<16 hex>","chains":["a","b"],"entries":[…]}`; mode 0600 | every queue change, atomically | never |
| `results/.queue/<id>/prompt.md` | the entry's bytes, exactly; mode 0600 in a 0700 folder | `queueStage` then `queueCommit` | the start that takes it, or `DELETE` |
| `results/.queue/<id>/files/` | reserved for `../prompt-files/` | — | with its entry |
| `results/.queue/.staging-*`, `.removing-*` | an entry on its way in or out | `queueStage`, `queueDrop`, `queueReplace` | the caller of `queueDrop` or `queueReplace`; leftovers by `queueSweep` at start and hourly |
| `results/.queue/imported` | RFC 3339 time of the first start of this release | `queueImportOnce` | never |
| `run.json` step `after` | names of the steps it waits for; omitted when empty | `writeRun` from `prompt.After` | — |
| `run.json` step `entry` | the queue entry id it came from; omitted for by-name steps | `writeRun` from `prompt.Entry` | — |

An entry in `queue.json`:

```json
{"id":"7c1e0b9a4f2d6e83","name":"merge-report.md","chain":"a","after":["5d0a…","91be…"],
 "digest":"<sha256 hex>","bytes":2140,"added":"2026-12-23T19:40:00Z",
 "from":"source","source":"","file":"merge-report.md","rerun_of":null,
 "title":"Merge the two reports into one"}
```

`from` is `upload` (content sent in the request), `source` (a waiting file), `history` (a kept copy), `import` (`POST /api/queue/import`) or `upgrade` (the one-time import). `source` and `file` name the waiting file, `rerun_of` the kept copy (`{run, step, edited}`, history's type). `title` is the first line of the body, at most 120 characters, as history's, set when the text is added or changed, so listing the queue reads no entry file.

**Chain ids.** A new chain gets the lowest free id `a`…`z`, then `aa`… (`queueNewChain`). `queueFromNames` (import) keeps a chain's letter when it is free and gives the lowest free id otherwise; the empty letter (today's chain `default`) gets the lowest free id. By-name prompts at a start, which never enter the queue, keep today's chains, `default` included.

**Invariants**, checked by `queueCheck` on load and before every commit:
1. Ids are 16 lower-case hex characters, unique.
2. Names are `safeName`, end in `.md`, are unique, and are at most 200 bytes (as the sources plan's step names).
3. Every `after` id exists, is not the entry itself, appears once in that list, and appears in no other entry's `after` (at most one successor).
4. The graph has no cycle.
5. Every entry's chain is in `chains`; an entry with one parent has its parent's chain; a join has the chain of one of its parents.
6. At most `queueMaxEntries` = 1000 entries.

**Commit protocol** (the same shape as `writeRun` and the history sweep):
- Add (one entry or several at once, all or nothing): stage each entry's bytes in its own `.staging-<random>/prompt.md` (fsync) outside `e.mu`; under `e.mu` check `If-Match` and the invariants of the whole next state, rename every staging folder to its `<id>`, write `queue.json`. If a rename or the write fails, rename the folders already moved back to `.staging-*` and answer 500; the in-memory queue changes only after a successful write. `queue.added` is recorded per entry after the write.
- Replace (a `PUT` of new text): stage as above; under `e.mu` rename `<id>` to `.removing-<id>-<random>`, the staging folder to `<id>`, write `queue.json` (new digest, bytes, title); on failure undo both renames. `queue.changed` after the write.
- Remove and take: under `e.mu` write `queue.json` without the entries, then rename each folder to `.removing-<id>-<random>` and return those paths. The API handlers remove them after releasing `e.mu`; `trigger`, which is called with `e.mu` held (`server.go:224`, `service.go:166`), removes them before returning, since they are local folders bounded by the queue's size. `queueSweep` removes any left over. `queue.removed` per removed entry (not for a take: `run.started` reports that).
- Load (`loadQueue`, at `newEngine` after `recover`): read and check `queue.json`; drop every entry whose id is the `entry` of a step in any loaded run (a crash came between a run's commit and the queue's write) and write the queue again; then `queueSweep`. An unreadable or invalid file sets `e.queueFault`: the API answers 503 `queue_unavailable` with the reason, every start is refused with `run.not_started` reason `error` naming the file, and `queue.state_failed` is recorded. Removing or fixing the file and restarting clears it.
- A failed queue write after a run committed (the run exists, the queue still holds its entries) also sets `e.queueFault`, so nothing runs twice; the restart's load drops those entries.

### Scheduling an entry

`POST /api/queue`, body (strict JSON, at most 8 MiB):

```json
{"name":"merge-report.md",
 "content":"…",
 "source":"", "file":"merge-report.md",
 "history":{"run":"2026-12-18_1700","step":"2a-x.md","content":"…"},
 "history_steps":{"run":"2026-12-18_1700","steps":["1a-x.md","2a-y.md"]},
 "after":["2a","2b"],
 "new_chain":false,
 "dry_run":false}
```

- Exactly one origin: `content` (an upload; `name` required), `file` (a waiting file of `source`, `""` = the inbox; `name` defaults to `file`), `history` (one kept copy; `name` defaults to the step's `sourceFile()`; `content` optional edited text), or `history_steps` (several kept copies of one run, which keep the links they had among themselves and must use `new_chain: true`).
- Exactly one of `after` (1 to 26 ids or labels of last steps) and `new_chain: true`.
- `If-Match: "<revision>"` is optional. With it, a changed queue gives 412 `queue_changed`; labels in `after` are then read against that revision. Without it, labels are read against the current queue.
- `dry_run: true` validates and answers 200 with the entry and the queue as they would be, writing nothing. The canvas calls it to show the sentence under it.
- The bytes: `content` as sent; a waiting file read with `os.Open` + `Lstat` of the inbox file (a regular file only, never a link), at most 8 MiB; a kept copy read with history's `historyItem`, or `content` when edited.
- The bytes are parsed as `runner_attempt.go:archivedPrompt` parses an archived prompt (`parsePrompt(snapshotPattern, "0"+name, raw)`), so names do not need to match `chains.pattern`. An issue gives 422 `invalid_prompt` with `fields`.
- Success: 201 with `{"entry":…,"queue":…}` and `ETag`; `queue.added` is recorded.

Errors (shape of `scheduleError`):

| HTTP | `code` | When |
|---|---|---|
| 400 | `invalid_request` | Bad JSON, unknown field, no origin or two, a bad name, `after` and `new_chain` both or neither, more than 26 `after`, a duplicate in `after`. |
| 404 | `not_found` | No such waiting file, entry, run or step. |
| 405 | `method_not_allowed` | See `Allow`. |
| 409 | `name_taken` | Another entry has this name. `fields.name`. |
| 409 | `not_last_step` | An `after` id or label names an entry that already has a successor. `fields["after[i]"]`. |
| 409 | `unknown_step` | An `after` id or label names no entry. |
| 409 | `queue_full` | 1000 entries. |
| 410 | `prompt_removed`, `prompt_missing` | The kept copy is gone (history's codes). |
| 412 | `queue_changed` | `If-Match` names an older revision. |
| 413 | `too_large` | Body or prompt over 8 MiB. |
| 422 | `invalid_prompt` | The text would not run. |
| 500 | `internal_error` | See the log (`queue.save_failed`). |
| 503 | `queue_unavailable` | `e.queueFault`; retryable after a restart. |

The other routes:

| Method and path | What |
|---|---|
| GET /api/queue | `{revision, chains:[{id, entries:[id…]}], entries:[{…, label, last, title}], by_name:{source:"", waiting:N}, issue}`; `ETag`. Quiet (polled). `title` as history's (first body line, 120 characters). |
| GET /api/queue/{id} | One entry plus `content` (null when not UTF-8 or over 8 MiB), `utf8`, `digest`, `options`. |
| GET /api/queue/{id}/raw | The bytes, `text/markdown; charset=utf-8`, as an attachment. |
| PUT /api/queue/{id} | `{"content":"…","name":"…"}` (either or both). Replaces the text or renames; links stay. `If-Match` optional as above. 200 with the entry; `queue.changed`. |
| DELETE /api/queue/{id} | Send `{}`. Removes the entry; its successor's `after` takes the removed entry's `after` in its place (splice). 200 with the queue; `queue.removed`. |
| POST /api/queue/import | `{"source":""}`. Schedules every runnable waiting file of the source by its name, as by-name scheduling would (chains by letter, steps by number), as new chains. All or nothing: any issue gives 422 with `fields` per file. Files the queue already holds (same source, file and digest) are skipped. 200 with the entries; `queue.imported` with `why: "api"`. |
| GET /api/queue/waiting | The inbox's waiting files: `{source:"", by_name, items:[{name, bytes, modified, title, issue, queued}]}`. `issue` is a front matter problem; with `by_name` also today's pattern and duplicate issues. `queued` says an entry holds the same source, file and digest. Quiet (polled). |

The sources plan later adds `?source=<id>` to `/api/queue/waiting` and to `POST /api/queue` (see [Amendments](#amendments-needed-in-other-plans)).

### Taking the queue at a start

`snapshotInbox(now, by)` keeps its name, signature and its callers. Its new body, all under `e.mu` as today:

1. With `e.queueFault` set: `startError{Reason: "error"}` naming `queue.json`.
2. If `folders.schedule_by_name` is true: `scanPrompts` as today; an issue refuses the start as today (`invalid_prompt`). Skip each file the queue already holds with the same source, file and digest (`queueHolds`). The rest become by-name prompts: `After` = the previous prompt of the same chain, `File` = the file name.
3. The queue's entries become prompts (`queuePrompts`): `Raw` read from `results/.queue/<id>/prompt.md` (a read failure refuses the start with reason `error`), parsed the same way (an issue refuses the start with `invalid_prompt`, as an inbox issue does), `Name` = entry name, `Chain` = entry chain, `After` = the names of its parents, `Entry` = id, `Source`/`File`/`RerunOf` from the entry.
4. Merge: queue chains first, in queue order, then by-name chains in name order. A by-name chain whose letter a queue chain already uses takes the next free letter. A by-name step whose name an entry already uses becomes `<stem>-2.md` (then `-3`…), with `File` still the file name.
5. `orderPrompts` sorts them so every prompt follows its parents, keeping that chain order. Nothing runnable: `startError{Reason: "nothing", Err: errors.New("no runnable prompts: nothing is scheduled")}` (the words "no runnable prompts" stay, `engine_start_test.go:95` checks them); `run.nothing_to_start` carries `waiting`, the count of `.md` files in the inbox when it does not schedule by name.
6. `createRun(now, prompts, nil, nil, by)` as today.
7. After the commit: `queueTake(ids)` (write `queue.json` without them, rename their folders), then remove the renamed folders.
8. `clearInbox(r.ID, items)` for the prompts whose source schedules by name, in `move` mode: by-name ones, and entries scheduled from such a source (`from` `source`, `import` or `upgrade`). It compares with the bytes and removes `p.File` when it is set, else `p.Name` (the prompt-level twin of `step.sourceFile()`).

Recurring runs (`recurring_dispatch.go:startRun`) never use the queue.

### The one-time import

`queueImportOnce(now)` runs from `newEngine`, after `loadQueue`, when `results/.queue/imported` does not exist. It imports only when a run of an earlier release exists (`len(e.runs) > 0` after `recover`), so a fresh install, whose example configuration does not schedule by name, never runs files it was only given to wait; in every case it then writes `imported`. `testSettings` (`nightagent_test.go`) writes `imported` too, so no existing test sees an import; `TestQueueImport*` removes it.
- It scans the inbox with `scanPrompts` and imports every chain whose prompts all have no issue, as new chains, in name order, with `from: "upgrade"`. A chain with an issue stays a waiting file; the import names it in `left`.
- It writes `queue.json`, then `imported`. A crash between them imports again, and `queueHolds` skips what is already there.
- It records `queue.imported` (`why: "upgrade"`, `entries`, `chains`, `left`) when it imported or left anything.
- With `schedule_by_name` on, step 2 of the next start skips these files (`queueHolds`), the queue runs them, and `move` removes them afterwards, as today. So nothing runs twice and nothing stops running.

### Joins at run time

- `runner_attempt.go:launch` copies the parents' names into `attemptInput.parents`, and the run's lanes into `attemptInput.lanes` (name → chain), under the lock.
- `attempt` (outside the lock) calls `makeJoinNote(s, j.run, in.parents, in.lanes)` (a variable set to `joinNote`, so p1's `TestQueueJoinHook` can replace it) when there are two or more parents and sets `input.Preamble`. The join note reads each parent's answer `results/<run>/<stem>.md`, at most `joinAnswerBytes` (16 KiB) each and `joinNoteBytes` (64 KiB) in all, cut at a UTF-8 boundary with "[cut: the whole answer is in <absolute path>]". A missing answer reads "(no answer was saved)".
- `harness.go:commandArgs` puts `p.Preamble` before the body for a new session only, after `{branch}` is filled in the body, so an answer's text is never changed. A resumed attempt gets the continue prompt as today: the session already has the note.
- The template is `harness.join_note` (default `templates/join.txt`, new): `{count}` and `{answers}`. Empty setting: no note. An unreadable template fails the attempt, as an unreadable night note does.
- The limits keep `{prompt}` well under Linux's 128 KiB limit on one argument (`MAX_ARG_STRLEN`).
- The join gets a new session like every step. Its workdir is its own front matter, else `harness.workdir`, like every step. Its `{branch}` is that of its chain (its first parent's).

### Run graph (`run_graph.go`)

```go
// runParents gives, for each step of r by index, the indexes of the steps it waits for:
// those named in its After, or, when no step of r has After (runs before this release,
// recurring runs), the previous step of its chain.
func runParents(r *run) [][]int
// runAncestors and runDescendants follow those links, in r.Steps order.
func runAncestors(r *run, i int) []int
func runDescendants(r *run, i int) []int
// orderPrompts returns items so that each comes after the prompts its After names,
// chains in their first appearance, otherwise stable. errQueueGraph on a cycle or unknown name.
func orderPrompts(items []prompt) ([]prompt, error)
```

`advance` keeps its shape. In place of `chainState`/`blocker` per chain it keeps `state[i]` and `because[i]` per step, computed in the same single pass (parents come first):
- `previous` is `blocked` when a parent's state is `blocked` (`because` = that parent's `because`), else `pending` when a parent's state is `pending`, else `""`.
- After the step's own switch, which is unchanged: failed, canceled or skipped → `blocked` (`because` = the inherited one, else the step's name); `not_started` → `pending` unless `blocked`; `done` → `previous`; anything else → `pending` unless `blocked`.
- For parents from chain order this gives today's states exactly. `TestRunGraphOldRuns` proves it two ways: the chain shapes of `TestFullNight`, `TestStopAfterAndRetry` and `TestCrashRecovery` built without `after`, and a property test of 200 seeded runs (1 to 4 chains, 1 to 5 steps, random statuses) in which the states and `because` of `advance` with `runParents` equal those of a copy of today's per-chain rule kept in the test.
- `active` stays keyed by `p.Chain`. A join therefore holds one slot, its chain's.

`engine_control.go` (`retry`, `rerun`): the steps that must be done are `runAncestors`, the steps that must have ended are `runDescendants`, and the affected steps are the step plus its descendants (for `retry`, only those skipped or not started). Messages: "requeue the first unfinished step before it"; "wait for the steps after it to finish".

### Contracts (phase 1 fixes these; phase 2 codes against them)

```go
// prompts.go
type prompt struct {
	// … existing fields, H1's Source, File, RerunOf …
	After    []string `json:"after,omitempty"` // names of the prompts it waits for, in this run
	Entry    string   `json:"-"`               // the queue entry it came from
	Preamble string   `json:"-"`               // text before the body of a new session: the join note (prompt-files adds its note)
}

// engine.go
// step gains:
After []string `json:"after,omitempty"`
Entry string   `json:"entry,omitempty"`
// engine gains:
queue      *queueState // under mu
queueFault error       // the queue cannot be read or saved; under mu

// queue.go
type queueEntry struct {
	ID, Name, Chain string
	Title           string
	After           []string // entry ids
	Digest          string
	Bytes           int64
	Added           time.Time
	From            string   // upload, source, history, import, upgrade
	Source, File    string
	RerunOf         *rerunOf
}
type queueState struct {
	Revision string
	Chains   []string
	Entries  []queueEntry
}
const queueMaxEntries = 1000
func queueDir(s *settings) string                                   // results/.queue
func (e *engine) loadQueue() error                                  // newEngine, after recover
func queueCheck(q *queueState) error                                // the invariants
func queueLabels(q *queueState) map[string]string                   // id → label
func queueLast(q *queueState) map[string]bool                       // id → is a last step
func queueResolve(q *queueState, refs []string) ([]string, error)   // ids or labels → ids; scheduleError
func queueWith(q *queueState, add queueEntry) (*queueState, error)  // a new state; never changes q
func queueWithout(q *queueState, id string) *queueState             // a new state, spliced
func (e *engine) queueHolds(source, file, digest string) bool       // under mu
func queueNewChain(q *queueState) string                            // the lowest free chain id
func promptTitle(raw []byte) string                                 // history's title rule
// queue_store.go
func queueStage(s *settings, raw []byte) (staged string, err error)           // outside mu
// queueCommit makes next the queue, moving each staged folder (entry id → staging path) into place; all or nothing.
func (e *engine) queueCommit(next *queueState, staged map[string]string) error // under mu; records queue.added
func (e *engine) queueReplace(next *queueState, id, staged string) error       // under mu; records queue.changed
// queueDrop and queueTake write the queue without ids and return the renamed folders for the caller to remove.
func (e *engine) queueDrop(ids []string) ([]string, error)                     // under mu; records queue.removed
func (e *engine) queueTake(ids []string) ([]string, error)                     // under mu, after a run commits
func queueSweep(s *settings, q *queueState)                                   // outside mu
// queue_start.go
func (e *engine) queuePrompts() ([]prompt, error)                             // under mu
func byNamePrompts(items []prompt) []prompt                                   // After from chain order
// queue_import.go
func (e *engine) queueImportOnce(now time.Time)
// queueImport schedules every runnable waiting file of a source by its name, as new chains, all or nothing
// (skipping what queueHolds); it serves the one-time import and POST /api/queue/import. Records queue.imported.
func (e *engine) queueImport(sourceID, from, why string, now time.Time) (added []queueEntry, left []string, err error) // caller does not hold mu
func queueFromNames(q *queueState, items []prompt, from string) (*queueState, []queueEntry)
// join_note.go (p2-join-note; phase 1 leaves a stub that returns "", nil)
func joinNote(s *settings, runID string, parents []string, lanes map[string]string) (string, error)
// runner_attempt.go
var makeJoinNote = joinNote // tests replace it
// queue_api.go (p2-queue-api; phase 1 leaves a router stub answering 501)
func (e *engine) queueAPI(w http.ResponseWriter, r *http.Request, parts []string)
```

`queueWith` and `queueWithout` return new values and never change their input (the coding rules ask for immutable updates); handlers swap `e.queue` only after the write succeeds.

### Settings

| Key | Default | Allowed | Effect |
|---|---|---|---|
| `folders.schedule_by_name` | `true` (see below) | bool | At each start, schedule the inbox's files by their names (`1a-…` before `2a-…`, chain by letter), as before this release. Off: files in the inbox only wait. |
| `harness.join_note` | `templates/join.txt` | a path or empty | The text before a join's prompt, with `{count}` and `{answers}`. Empty: none. |

`defaults()` gives `true`, so every configuration file of an earlier release keeps today's behaviour. `nightagent.example.yaml` and `docker/nightagent.yaml`, which fresh installs copy, set `schedule_by_name: false` with a comment. The Settings page shows the effective value. Environment: `NIGHTAGENT_FOLDERS_SCHEDULE_BY_NAME`, `NIGHTAGENT_HARNESS_JOIN_NOTE`. `folders.snapshot` now applies only to sources that schedule by name.

### Events

| Event | Level | Package | Fields |
|---|---|---|---|
| `queue.added` | info | p1 | `entry`, `file` (name), `chain`, `after?` (labels), `from`, `source?`, `join` |
| `queue.changed` | info | p1 | `entry`, `file`, `bytes`, `was?` (old name) |
| `queue.removed` | info | p1 | `entry`, `file`, `spliced` |
| `queue.imported` | info | p1 | `why` (`upgrade`, `api`), `entries`, `chains`, `left?` (at most 20 names) |
| `queue.save_failed` | error | p1 | `file`, `action` (`add`, `change`, `remove`, `take`, `import`), `err`; hint "Check the permissions and free space of the results folder." |
| `queue.state_failed` | error | p1 | `file`, `err`; hint "Fix or remove the file and restart NightAgent; until then nothing starts." |
| `run.started` (changed) | info | p1 | new optional `joins` (count) |
| `run.nothing_to_start` (changed) | info | p1 | new optional `waiting`; message "Nothing was started, because nothing is scheduled" |

p1 adds the `queue` area to `eventAreas` and `{"Queue", "queue"}` to `eventSections`, defines every event in `queue.go`, emits them from the store and import functions it writes (so `TestEventsUsed` and `TestEveryEvent` pass without the API), registers their lines with `registerEventLines` and their cases with `addEventCases` from `queue_events_test.go`, and regenerates `docs/EVENTS.md`. Phase 2 adds no events.

### `GET /api/status`

`pages.go:statusView` gains `queue: {"entries":N,"chains":M,"joins":K}`, for Tonight's "Next" panel.

## File map

| Path | Change | Phase | Owner |
|---|---|---|---|
| `prompts.go` | `After`, `Entry`, `Preamble` on `prompt` | 1 | p1-queue-core |
| `engine.go` | step `After`, `Entry`; engine `queue`, `queueFault`; `newEngine` calls `loadQueue`, `queueImportOnce`; loop calls `queueSweep` hourly | 1 | p1-queue-core |
| `engine_start.go` | `snapshotInbox` body (steps 1–8); `clearInbox` by `p.File`; `writeRun` copies `After`, `Entry`; `noteStarted` `joins`; `noteStartError` "nothing is scheduled" and `waiting` | 1 | p1-queue-core |
| `engine_dispatch.go` | `advance` from `runParents` | 1 | p1-queue-core |
| `engine_control.go` | retry and rerun by ancestors and descendants | 1 | p1-queue-core |
| `runner_attempt.go` | `attemptInput.parents`, `lanes`; `attempt` sets `input.Preamble` from `joinNote` | 1 | p1-queue-core |
| `harness.go` | `commandArgs` puts `p.Preamble` before the body of a new session | 1 | p1-queue-core |
| `config.go` | `folders.schedule_by_name`, `harness.join_note` in `defaults()` | 1 | p1-queue-core |
| `server_settings.go` | `folders.schedule_by_name` applies without a restart (read at each start), like `snapshot` and `run_id_format` (line 67) | 1 | p1-queue-core |
| `nightagent_test.go` | `testSettings` writes `results/.queue/imported` | 1 | p1-queue-core |
| `nightagent.example.yaml`, `docker/nightagent.yaml` | `schedule_by_name: false`, `join_note` | 1 | p1-queue-core |
| `server.go` | `queue` dispatch before `e.mu`, after `history`; `polled` for `GET /api/queue` and `/api/queue/waiting` | 1 | p1-queue-core |
| `pages.go` | `statusView` `queue` | 1 | p1-queue-core |
| `prompt_enqueue.go`, `prompt_enqueue_test.go` | `inboxPosition` and `inboxFree` apply `chains.pattern` and the step check only when the inbox schedules by name; otherwise any `safeName` ending in `.md`; tests for both | 1 | p1-queue-core |
| `history_enqueue.go`, `history_enqueue_test.go` | `on_conflict: "rename"` without by-name: `<stem>-2.md`, `-3`… (see Amendments); `TestHistoryEnqueue` amended | 1 | p1-queue-core |
| `history_rerun.go`, `history_rerun_test.go`, `history_api.go` | only if H1's stub of H3 reached `main`: remove the stub, its `run` route and `TestHistoryRunStub` (H3 is replaced, see Decisions) | 1 | p1-queue-core |
| `events.go` | `queue` area; `run.started`, `run.nothing_to_start` docs and fields | 1 | p1-queue-core |
| `events_test.go` | the `run.started` and `run.nothing_to_start` lines | 1 | p1-queue-core |
| `eventscomplete_test.go` | `eventSections` + `{"Queue", "queue"}` | 1 | p1-queue-core |
| `queue.go`, `queue_store.go`, `queue_start.go`, `run_graph.go` | new: see Contracts | 1 | p1-queue-core |
| `templates/join.txt` | new | 1 | p1-queue-core |
| `queue_fixtures_test.go` | new: `withQueue(t, e, entries…)`, `scheduleFile`, `queueCall`, a fake-harness night helper | 1 | p1-queue-core |
| `queue_test.go`, `queue_store_test.go`, `queue_start_test.go`, `run_graph_test.go`, `queue_events_test.go` | new | 1 | p1-queue-core |
| `queue_import.go`, `queue_import_test.go` | new: `queueImportOnce`, `queueImport`, `queueFromNames` (`queueHolds` is in `queue.go`) | 1 | p1-queue-core |
| `docs/API.md` | section "Queue": every route, the error table | 1 | p1-queue-core |
| `docs/CONFIG.md` | the two keys; "Writing prompts" rewritten: waiting files, scheduling, joins, by name | 1 | p1-queue-core |
| `docs/DECISIONS.md`, `docs/OPERATIONS.md`, `README.md`, `CHANGELOG.md` | see Decisions (new lines, and lines 8 and 22 rewritten); downgrade note; "Writing prompts"; `## Unreleased` with the upgrade note in bold | 1 | p1-queue-core |
| `join_note.go`, `join_note_test.go` | stub (returns `"", nil`) and `TestJoinNoteStub` by p1; then the join note | 1, 2 | p2-join-note |
| `queue_api.go`, `queue_api_test.go`, `queue_api_history_test.go` | router stub (501 `not_implemented`) and `TestQueueAPIStub` by p1; then every route of the queue API, calling p1's store and `queueImport` | 1, 2 | p2-queue-api |
| `queue_e2e_test.go` | `TestQueueJoinEndToEnd`, `TestQueueImportUpgrade` end to end | 3 | p3-finish |
| `docs/EVENTS.md` | generated; regenerated by whoever adds or changes events and after each merge | 1, 2 | p1-queue-core, then the coordinator |

`join_note*.go` and `queue_api*.go` pass from p1 (stub and stub test) to their phase-2 owner, who replaces the stub test with real ones. The stubs never reach `main`: the pull request stays a draft until phase 2 is in. No path has two phase-2 owners, and no phase-2 package edits a shared file.

**Files the other plans also touch.** Every shared edit is in phase 1. With the [build order](#build-order) no other plan edits these files while this one is built, except the Svelte plan's `server.go` static routes and `pages.go`, which are different hunks.

## Shared surface (phase 1 owns all of it)

The types and fields above; `queueState` and every function in Contracts; the commit protocol; `runParents`, `orderPrompts`; the new `advance`; the settings; the events, the area and their registry lines; the `queue` route and `polled`; the stubs; `queue_fixtures_test.go`; every doc of the feature, written as its contract. Phase 2 consumes these and never edits them; a needed change stops the worker, and the coordinator amends this plan and commits the fix on `feat/scheduling`.

## Build order

1. `feat/history` (H1 now; then H2 and H4; H3 is replaced by this plan) merges to `main`.
2. `feat/scheduling` (this plan) branches from `main` after that, and merges next.
3. `feat/prompt-files` (`../prompt-files/plan.md`) branches from `main` after this plan merges.
4. `feat/sources`, amended as below, branches from `main` after prompt-files merges (or right after this plan, taking prompt-files by merge, if the owner wants S3 sooner).

Each branch takes later changes of `main` by merge and regenerates `docs/EVENTS.md`.

## Phases

All work runs in a GitHub Codespace on the repository, never on the Mac. After phase 1, the coordinator pushes `feat/scheduling` and opens its pull request to `main` as a draft, so "Unit tests" runs on every push. Phase-2 workers branch from it in their own worktrees (`feat/scheduling-join-note`, `feat/scheduling-api`). The coordinator merges each into `feat/scheduling` once its tests pass, one at a time, then runs `make test` and `make event-docs` there and pushes.

### Phase 1: p1-queue-core (one agent, on `feat/scheduling`)

- [ ] Tests first, then the code: `TestQueueStore`, `TestQueueCheck`, `TestQueueSplice`, `TestQueueLabels`, `TestRunGraph` (`TestRunGraphOldRuns`, `TestRunGraphJoinWaits`, `TestRunGraphJoinSkips`, `TestRunGraphSlots`, `TestRunGraphControl`), `TestQueueStart` (by name on and off, merge, names, lanes, take, crash after commit), `TestQueueLoad` (fault, drop taken), `TestQueueImport` (once, holds, left, fresh install). Proof: `make test-only TESTS="TestQueue TestRunGraph"`.
- [ ] `run_graph.go` and the new `advance`; `engine_control.go`. Proof: `make test-only TESTS="TestRunGraph TestFullNight TestCrashRecovery TestStopAfterAndRetry TestHistoryRetryInPlace TestSavedBeforeControl"`.
- [ ] `queue.go`, `queue_store.go`, `loadQueue`, `queueSweep`. Proof: `make test-only TESTS="TestQueueStore TestQueueCheck TestQueueSplice TestQueueLabels TestQueueLoad"`.
- [ ] `queue_import.go` and `testSettings`. Proof: `make test-only TESTS="TestQueueImport TestNight TestFixtureNight"` and `make test-race TESTS="TestQueueImport"`.
- [ ] `queue_start.go`, `snapshotInbox`, `clearInbox`, `writeRun`, settings, `server_settings.go`, the example files. Proof: `make test-only TESTS="TestQueueStart TestFullNight TestHTTPWorkflow TestPromptValidation TestRunNowFinishes TestRecurringDispatchInboxFirst TestHistoryNightWaitsBehindRerun"`.
- [ ] `prompt_enqueue.go`, `history_enqueue.go`, and the removal of H3's stub if it is on `main`. Proof: `make test-only TESTS="TestEnqueuePrompt TestHistory"`.
- [ ] `runner_attempt.go`, `harness.go` (`Preamble`), `templates/join.txt`, the stubs. Proof: `make test-only TESTS="TestHarnessCommand TestHarnessStepEnvironment TestBranchInPromptAndNightNote TestQueueJoinHook"`.
- [ ] Events, registry lines, `make event-docs`. Proof: `make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"`.
- [ ] Docs. Proof: every route, origin and error code of the tables above appears in `docs/API.md`'s Queue section (`grep -c` per code in the report), and `docs/DECISIONS.md` lines 8 and 22 no longer say that a chain is only the order of its steps or that running a prompt again always makes a new run.
- [ ] `make test` green. Push and open the draft pull request.

Acceptance: every existing test passes unchanged (H3's stub test excepted, if it was removed); a run made from the queue with a join runs the join after both parents and skips it after a failed one (`TestRunGraphJoin*`); `GET /api/queue` answers 501 (stub); `queue.json` survives a restart.

### Phase 2: two agents, started together once p1 is on `feat/scheduling`

- **p2-join-note** (`feat/scheduling-join-note`): owns `join_note.go`, `join_note_test.go`.
  - [ ] `joinNote` with its limits. Proof: `make test-only TESTS="TestJoinNote TestQueueJoinHook"`.
- **p2-queue-api** (`feat/scheduling-api`): owns `queue_api.go`, `queue_api_test.go`, `queue_api_history_test.go`.
  - [ ] Every route and error code of the tables, `dry_run`, `If-Match`, the history origins. Proof: `make test-only TESTS="TestQueueAPI"` and `make test-race TESTS="TestQueueAPI"`.

Each: `make test` green in its worktree; report for the merge.

### Phase 3: p3-finish (coordinator or one agent), then review

- [ ] `queue_e2e_test.go`: `TestQueueJoinEndToEnd` and `TestQueueImportUpgrade` with the fake harness (`make fixtures`). Proof: `make test-only TESTS="TestQueueJoinEndToEnd TestQueueImportUpgrade"`.
- [ ] Two review rounds, as the owner asked: each round a Codex reviewer at `xhigh` reasoning reads the whole pull request and writes each problem as a comment on it; every CRITICAL and HIGH finding is fixed (test first) or answered with a reason before the next round. Plus one security pass over the queue routes (names, staged folders, `If-Match`, the waiting-file read).
- [ ] Rebase is not used: take `main` by merge, regenerate `docs/EVENTS.md`, push, mark ready. It merges only when "Unit tests" is green on its exact head (`gh pr merge --match-head-commit <sha>`).

### Brief for every worker (copy into each prompt)

- Work in a GitHub Codespace on the repository. Do not build or test on the Mac.
- Touch only the files your row of the file map names. When you need a change elsewhere, stop and report.
- Test first: write the failing test, run it, see it fail for the right reason, then make it pass.
- Commit with the neutral author, set per command: `GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "feat: …"`. Do not change git config.
- Conventional commit messages. **No AI attribution in any commit, PR text or comment: no `Co-Authored-By` trailer, no "Generated with" line.** Check `git log --format=%B origin/main..` before pushing.
- No personal names, home paths, emails or account names in code, docs, fixtures or screenshots.
- Never push to `main`. Do not touch `release/` or `web/`.

## Test strategy

### Critical-path tests

```bash
make test                                                          # every merge, in the Codespace; about 2 minutes
make test-only TESTS="TestQueue TestRunGraph TestJoinNote"         # the feature's tests (p1 adds all three prefixes)
make test-only TESTS="TestFullNight TestHTTPWorkflow TestCrashRecovery TestStopAfterAndRetry TestRunNowFinishes TestHistoryRetryInPlace"
make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"
make event-docs && git status --short docs/EVENTS.md               # after event changes; commit what changes
make test-race TESTS="TestQueue TestRunGraph"
make test TESTARGS="-coverprofile=build/cover.out"
awk -F'[: ]' 'NR>1 && $1 ~ /(queue|run_graph|join_note)[a-z_]*\.go$/ {n[$1]+=$3; if ($4>0) c[$1]+=$3} END {for (f in n) printf "%5.1f%% %s\n", 100*c[f]/n[f], f}' build/cover.out | sort -k2
```

`make test-only` fails when a word matches no test (`scripts/run-tests.sh`), so p1 creates a test for each prefix.

### Edge cases

| Case | Axis | Status |
|---|---|---|
| Empty queue, by name off → `run.nothing_to_start` with `waiting` | cardinality | covered — `TestQueueStart/empty` |
| One entry; 1000 entries; the 1001st → 409 `queue_full` | cardinality / boundaries | covered — `TestQueueAPI/limits` |
| A join of 2 chains; of 26 chains; 27 `after` → 400 | boundaries | covered — `TestRunGraphJoinWaits`, `TestQueueAPI/limits` |
| `after` names an entry with a successor → 409 `not_last_step`; unknown → 409 `unknown_step`; itself or twice → 400 | malformed | covered — `TestQueueAPI/after` |
| `after` and `new_chain` both or neither → 400 | malformed | covered — `TestQueueAPI/after` |
| Labels change after a removal; `If-Match` stale → 412; labels without `If-Match` read against now | concurrency | covered — `TestQueueAPI/labels` |
| Two `POST /api/queue` at once naming the same last step: one 201, one 409 `not_last_step` | concurrency | covered — `TestQueueAPI/race` under `-race` |
| Remove a middle entry, a join, a chain's first entry, a join's parent: splice keeps invariants (property: 200 random graphs, every removal keeps `queueCheck` green and the order of the rest) | correctness | covered — `TestQueueSplice` (property) |
| A hand-edited `queue.json` with a cycle, two successors, an unknown id, bad JSON → `queue.state_failed`, API 503, start refused, service runs | malformed | covered — `TestQueueLoad/fault` |
| Crash after staging, after the rename, after `queue.json`; after a run's commit before the queue write | failure | covered — `TestQueueStore/crash`, `TestQueueLoad/taken` (hooks `renameQueue`, `writeQueue`) |
| `queue.json` cannot be written when adding → 500, nothing changed; after a run → `queueFault`, nothing runs twice | failure | covered — `TestQueueStore/save fails`, `TestQueueStart/take fails` |
| Bytes with CRLF, BOM, NUL, invalid UTF-8, front matter survive staging → queue → run → archive (property, 200 seeded cases) | malformed | covered — `TestQueueBytesExact` (`queue_store_test.go`) |
| Waiting file edited or deleted after scheduling: the run takes the scheduled bytes | concurrency | covered — `TestQueueAPI/source changed` |
| Waiting file is a link, a folder, a FIFO, over 8 MiB → 400/413, never followed | security / boundaries | covered — `TestQueueAPI/waiting file` |
| Name with `/`, `..`, a leading dot, no `.md`, over 200 bytes → 400; a name taken → 409 `name_taken` | malformed | covered — `TestQueueAPI/names` |
| Front matter invalid → 422 `invalid_prompt`; `repo:` (removed by D11) → accepted with its warning | malformed | covered — `TestQueueAPI/invalid` |
| By name on: the inbox and the queue in one run; a by-name chain letter taken → next letter; a name taken → `-2` | concurrency | covered — `TestQueueStart/merge` |
| By name on, file already in the queue (same digest) → runs once; same name, other bytes → runs both | correctness | covered — `TestQueueImport/holds` |
| First start on a fresh install (no earlier run) with files in the inbox → no import, `imported` written | compatibility | covered — `TestQueueImport/fresh install` |
| Import of a chain whose letter the queue uses, and of the `default` chain → lowest free ids | correctness | covered — `TestQueueImport/chains` |
| Replace an entry's text; the write fails → old text and folder back | failure | covered — `TestQueueStore/replace` |
| `history_steps` of three linked steps, one invalid → nothing added | failure | covered — `TestQueueStore/all or nothing` (multi-entry commit), `TestQueueAPI/history` |
| By name on, `keep` mode → the file runs every night, as today | compatibility | covered — `TestQueueStart/keep` |
| By name off: a file dropped in the inbox does not run; `run.nothing_to_start` counts it in `waiting` | compatibility | covered — `TestQueueStart/off` |
| Configuration without `schedule_by_name` → true; example file → false; env override | compatibility | covered — `TestQueueSettings` |
| One-time import: chains with an issue left waiting and named; crash between `queue.json` and `imported` → no duplicate; second start → nothing | failure | covered — `TestQueueImport/once` |
| Upgrade with by name on: imported files run once and `move` removes them | compatibility | covered — `TestQueueImportUpgrade` (p3) |
| A run from before this release (no `after`) in progress across the upgrade: same states and skips as before | compatibility | covered — `TestRunGraphOldRuns` (every chain fixture) |
| Join: a parent fails → join and its successors `skipped`, `because` = the root failure; a parent `not_started` at the stop time → join `not_started` | failure / time | covered — `TestRunGraphJoinSkips` |
| Join holds one slot; with `max_parallel_chains: 1` two chains still both run before it | concurrency | covered — `TestRunGraphSlots` |
| In-place Retry of a join's failed parent requeues the join and its successors; Retry while a descendant runs → 409 | concurrency | covered — `TestRunGraphControl` |
| Join note: two answers, one missing, one 1 MiB (cut, path named), 26 parents (sum cap), answer with `{branch}` (unchanged), invalid UTF-8 (cut at a rune) | boundaries / malformed | covered — `TestJoinNote` |
| Join resumes its own session on a retry with the continue prompt, without the note | correctness | covered — `TestQueueJoinHook/retry` |
| Template missing → the attempt fails with the path; setting empty → no note | failure | covered — `TestJoinNote/template` |
| Recurring run during a queued night: unchanged (one step, no `after`) | compatibility | covered — `TestRecurringDispatchInboxFirst` unchanged |
| Run now with an empty queue → 409 with "no runnable prompts: nothing is scheduled" | absence | covered — `TestQueueStart/run now`, `TestRunNowFinishes` unchanged |
| Schedule again from history: kept copy, edited copy, removed copy → 410, several steps keep their links | correctness | covered — `TestQueueAPI/history` (`queue_api_history_test.go`) |
| Put back (H4) with by name off: any `.md` name; `rename` gives `-2` | compatibility | covered — `TestHistoryEnqueue` (amended) |
| `GET /api/queue` with 1000 entries reads no entry file (`title` is in `queue.json`) | scale | covered — `TestQueueAPI/many` (file-read counter hook) |
| `folders.schedule_by_name` changed on the Settings page → applies at the next start without a restart | time | covered — `TestQueueSettings/live` |
| POST without JSON content type → 415; cross-site → 403; wrong password → 401 | security | covered — `TestQueueAPI/routes` |
| Downgrade: an older release ignores `results/.queue` and `after`; queued entries do not run there | compatibility | out of scope to test — documented in `docs/OPERATIONS.md` |
| Two NightAgents on one results folder | concurrency | out of scope — the results lock refuses the second, as today |

### Coverage

- **Target: 80% of statements** in `queue*.go`, `run_graph.go` and `join_note.go`, measured with the `awk` line. Every error code in the tables has a test that triggers it.
- **Shape:** unit tests for the invariants, labels, splice and `orderPrompts` (property tests for splice and order); engine tests with `testSettings` for the start, the graph and the controls; HTTP tests through `e.handler()` with `httptest`; fault injection for the store; two end-to-end tests with the fake harness.
- **Exempt:** the stubs (gone in phase 2) and `server.go`'s dispatch line (covered through the routes). Browser tests belong to the Svelte plan.

## UI requirements (for the Svelte plan to absorb)

Owner in the Svelte plan: **p2-schedule-ui**, phase 2c, owning `web/src/pages/prompts/queue/**`, `web/src/pages/prompts/add/**`, `web/src/lib/queue/**` (the API client) and `scripts/e2e-schedule.cjs`. The approved sketch is the reference.

- **S1. Tabs.** Prompts gets **Queue** (default, `#prompts`), **Waiting** (`#prompts/waiting`, `#prompts/waiting/<source>`) and **History** (`#prompts/history…`, history U1). Counts on Queue and Waiting. p2-prepare provides the tab slots.
- **S2. Queue tab.** The queue's chains as a read-only left-to-right Svelte Flow (D9 components from `web/src/lib/flow/**`, consumed, not edited): one row per chain, nodes with label, name, first line, source chip; join edges drawn from each parent into the join. An **Add a prompt** button and a drop zone. Empty: "Nothing is scheduled. Add a prompt, or schedule a waiting file."
- **S3. Add a prompt, step 1, the file.** Drop a `.md` file, or pick a waiting file from a source (switcher: inbox first, then the sources plan's sources by priority; filter; each row with name, size, time, first line). A dropped file is saved into the selected source as a waiting file first (`PUT /api/prompts/{name}`), then scheduled from it; a name taken there asks to rename.
- **S4. Step 2, when it runs.** **Schedule for the next run** (with the next start's date and time from `/api/status`, and "NightAgent copies the file now, byte for byte, so later edits to it change nothing") or **Keep it waiting** ("It stays in its source as a waiting file. Nothing runs it until you schedule it."). Keep it waiting shows **no canvas**.
- **S5. Step 3, what it waits for.** The canvas: scheduled chains on the left, the new prompt as a lone node on the right. Only each chain's last step is a button (`aria-pressed`); the other steps are dimmed, `aria-disabled`. One pick continues that chain; several make a join; a **New chain** switch (`role=switch`) disables picking. A sentence under the canvas says what will happen, from a `dry_run` call; the main button says it too: "Schedule after 2a", "Schedule the join", "Schedule as a new chain"; disabled with "Pick at least one last step, or turn on New chain."
- **S6. Join wording.** "A join. It waits for 2a and 2b, then starts a new session given every one of their answers. If one of them fails, the join is skipped, as any step after a failed one is."
- **S7. Phone (below 620 px).** The canvas becomes a list: one row per chain with its step count and last step, ticked to pick; New chain on top.
- **S8. Entry details** (drawer, sheet on a phone): the text (read-only, mono), Edit (`PUT /api/queue/{id}`), Remove from the queue with an in-page confirmation ("Its next step will wait for what this one waited for"), Download (`/raw`), and where it came from.
- **S9. Conflicts in place, no `confirm()`.** 412: "The queue changed while you were choosing", keep the choice, redraw, recheck with `dry_run`. 409 `not_last_step`: the same. `name_taken`: a rename field. 503: the reason and "restart NightAgent".
- **S10. Waiting tab.** The list per source with Schedule… (opens Add at step 2, the file picked) and the editor of today's Prompts page (p2-prepare). With by name on: "Files here run by their names at each start (Settings › Folders)", the by-name chain and step shown per file, and a **Schedule all by name** action (`POST /api/queue/import`).
- **S11. Settings › Folders.** "Schedule new inbox files by their names" switch, help: "On: every start runs the inbox's files, ordered by their names, as before. Off: files only wait until you schedule them on the Prompts page or through the API."
- **S12. Run and Tonight flows (p2-run-flow).** Nodes placed by `chain` (row) and graph depth (column), edges from `step.after`; a join is one node with an edge from each parent; "Next" on Tonight reads `status.queue`.
- **S13. History (p2-history-ui).** Run again opens Add at step 2 with the kept copy as the file (`history` origin; several selected steps use `history_steps` and New chain). Put back makes a waiting file again (history U8, H4).
- **S14. Accessibility.** The List view of D9 for the canvas; every pickable node has a full `aria-label` ("Run after 2b retry-docs.md"); the sentence under the canvas is `role=status`.

## Amendments needed in other plans

The coordinator applies these; each line names what changes.

**`.plan/history/plan.md`** (H1 keeps going unchanged)
- H3 "Run again" is replaced (decided with the design): `POST /api/history/run` is not built; H1's stub (`history_rerun.go`), its route and `TestHistoryRunStub` go before `feat/history` merges (if they reach `main`, scheduling's p1 removes them). Run again becomes the Add dialog with the kept copy (`POST /api/queue` with `history` or `history_steps`, this plan). Its edge cases (byte fidelity, edited text, recurring step, removed key) move to `TestQueueAPI/history`. The success-signal line about `POST /api/history/run` is replaced by: "Run again schedules the kept copy; the next start runs it". `Trigger: "rerun"` stays defined and unused; `RerunOf` is still set on each step from a kept copy.
- H4 "Put back": unchanged contract. Its meaning is now "make a waiting file again". The success signal "the next nightly start runs it" holds only when the inbox schedules by name; otherwise it waits. `on_conflict: "rename"` without by name gives `<stem>-2.md`. UI U3, U4, U6, U8: the action reads "Put back as a waiting file"; "Run again" opens the Add dialog.
- U5 (Run page menu) and U11: Run again opens the Add dialog with the chosen steps (`history_steps`, New chain).
- Binding decision X1: `inboxPosition` checks `chains.pattern` only when the inbox schedules by name.

**`.plan/sources/plan.md`** (not started; rebuild on this plan)
- No automatic collection by priority. A source is a library of waiting files. Drop `collectStart`'s pick and merge by priority, `max_prompts`, `source.collected`'s `left`, and the alternation of equal priorities. Source `priority` orders the Waiting tab's source list and nothing else.
- Each source gets `schedule_by_name` (default `false`; the `default` source maps `folders.schedule_by_name`). Only such sources are read at a start, by name, as `snapshotInbox` step 2 does for the inbox; the claims, the folder lock and ledger, and `trigger`'s release of `e.mu` around remote sources remain, for those sources only.
- `POST /api/queue` and `GET /api/queue/waiting` take `source: "<id>"`; reading a waiting file of a remote source happens outside `e.mu`, within the source's timeout, through `source.Read`.
- Step names come from entry names, which the queue keeps unique, so the `<id>.<file>` prefix (its "Names" rule) is needed only for by-name steps of non-default sources. `step.Source` and `step.File` still say where a prompt came from, and publishing outputs back is unchanged.
- The sources UI's per-source parts of Prompts become the Waiting tab's source switcher (S3, S10).

**`../prompt-files/plan.md`**: files ride with each entry in `results/.queue/<id>/files/`, the slot this plan reserves.

**Svelte plan** (`../svelte-ui/plan.md (on `feat/svelte-ui`)`): add `p2-schedule-ui` (phase 2c) with the paths in UI requirements; p2-prepare's Prompts tabs become Queue · Waiting · History; p2-run-flow reads `step.after` (S12); add the sketch as `.plan/svelte-ui/sketch/prompts-schedule.html`.

## Definition of done

- p1, p2-join-note, p2-queue-api and p3 merged into `feat/scheduling`, and `feat/scheduling` merged to `main` through its one pull request, green on its exact head, after two Codex review rounds.
- The success signal shown end to end: `make test-only TESTS="TestQueueJoinEndToEnd TestQueueImportUpgrade"` passes in the Codespace.
- `docs/API.md` (Queue), `docs/CONFIG.md` (keys, "Writing prompts"), `docs/EVENTS.md`, `docs/DECISIONS.md`, `docs/OPERATIONS.md` (downgrade), `README.md` (writing prompts, the feature line) and `CHANGELOG.md` (upgrade note in bold) describe what was built.
- The amendments above are in the history, sources and Svelte plans (the coordinator's lines).
- No commit on the branches has an attribution trailer.
- This plan's status is `complete`, with amendments for what changed.

## Risks and unknowns

- **`advance` is the oldest, most used code path.** → It keeps its single pass and its switch; only where `previous` comes from changes. `TestRunGraphOldRuns` runs every chain fixture of the suite through both, and the existing night tests stay unchanged.
- **A queue write that fails after a run committed** could run entries twice. → `queueFault` stops further starts; the next load drops entries named by a run's `entry`.
- **By name on and a hand-scheduled copy of the same file** would run twice. → `queueHolds` skips a file the queue holds with the same source, name and digest; a different digest is a different prompt and runs, which is documented.
- **The old UI cannot schedule.** Turning by name off before the Svelte Prompts page ships leaves only the API. → Upgraded installs keep it on; `docs/CONFIG.md` says to keep it on until the new Prompts page is there.
- **Answers in the join note can be large.** → 16 KiB each, 64 KiB in all, with the path to the whole answer.
- **Labels move when an entry is removed.** → Ids are stable; `If-Match` makes labels safe; the UI always sends `If-Match`.
- **Prompt-files and sources will edit the same core files.** → They are built after this plan (Build order), each with its shared edits in its phase 1.
- **H3's stub may already be on `main`** when this plan starts. → p1 removes the stub, its route and its test; the history amendment asks for it to go before `feat/history` merges.
- Q1 (decided 2026-12-23, answers-2.md): chains start in the order they were scheduled; no reordering in this pull request. Later, if needed: one route that reorders `chains`; `queue.json` does not change.
- Q2 (decided 2026-12-23): a prompt scheduled while a run works waits for the next start. A run's steps are fixed once `run.json` exists.
- Q3 (decided 2026-12-23): an ordinary step is not given its parent's answer. Only a join is.

## Decisions

The repository keeps no `.adr/`; p1 adds these lines to `docs/DECISIONS.md`, and rewrites line 8 ("A chain is only the order of its steps" becomes "A step waits only for the steps named in its `after`") and line 22 (Running a prompt again schedules a kept copy through the queue; the in-place Rerun is unchanged):
- A prompt is scheduled only through the Prompts page or the API. Scheduling copies its bytes into `results/.queue/`, whose `queue.json` is the queue's commit point; a run takes the whole queue and its entries leave it once `run.json` exists. Files in a folder or bucket only wait, unless their source schedules by name, which keeps the behaviour of earlier releases.
- Steps wait for the steps named in `after`; runs without `after` keep waiting for the previous step of their chain. An entry can follow only last steps, so no step has two successors and no cycle can form. A join runs once, in a new session, given every parent's answer, holds one slot, and continues as one chain.
- `folders.schedule_by_name` defaults to true for configuration files that lack it and is false in the example file that fresh installs copy, so an upgrade never stops running prompts silently.
- History's Run again schedules a kept copy through the same Add dialog (`POST /api/queue` with `history`); history's immediate `POST /api/history/run` (H3) is not built. Put back (H4) makes a waiting file again.

## Amendments

- 2026-12-23: the owner replaced the file-name design (`3a2b-merge.md`) with scheduling through the Prompts page and the API, approved the sketch and the design, and chose a new session with every parent's answer for joins. This plan was written from that approval; no `chain-joins/` plan was kept.
- 2026-12-23: plan-reviewer findings applied. The import package was folded into p1 (`queueHolds`, `queueFromNames`, `queueImport`, `queue.imported`), so phase 2 is two packages with no dependency between them; p1 emits every queue event from its store functions; the store gained a multi-entry `queueCommit`, `queueReplace`, `queueDrop` and `queueEntry.Title`; the one-time import runs only when an earlier release's run exists, and `testSettings` turns it off for existing tests; "no runnable prompts" stays in the start error; p1 owns `prompt_enqueue_test.go`, `history_enqueue_test.go`, `nightagent_test.go` and `server_settings.go` (by name applies without a restart) and rewrites DECISIONS lines 8 and 22; chain ids for imports and the removal of taken folders under `trigger` are spelled out.
