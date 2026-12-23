# Plan: history

**Status:** approved 2026-12-23 (owner asleep; questions answered by the delegate in `answers.md`, binding decisions below)

## Binding decisions of 2026-12-23 (they override any older text in this plan and in the sibling plan)

Both plans share these. The reasons are in `answers.md` (X1–X4).

- **X1. No network I/O under `e.mu` when putting a prompt back.**
  ```go
  // prompt_enqueue.go: the same contract in H1's inbox-only body and in p1-core's source-aware body
  var errSourceUnavailable = errors.New("this source cannot be reached now")
  func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte) error
  ```
  - The caller must not hold `e.mu`. `enqueuePrompt` takes `e.mu` only to copy `e.s`.
  - Its check and its write run under a new `e.enqueueMu` (H1 adds it), within `ctx` and the source's timeout.
  - The store makes the write never replace a file: `os.Link` for a folder, `If-None-Match: *` for S3.
  - Results:
    - `nil` once the write is durable;
    - `fs.ErrExist`, `errPositionTaken`, `errSourceGone` (gone, disabled or read-only), `wrongInput`;
    - `errSourceUnavailable`, which the API answers with 503 `source_unavailable`, retryable;
    - anything else, which the API answers with 500.

    Every failure records `prompt.enqueue_failed`.
  - H4 holds `e.mu` only to read the history item and copy the step's fields.
  - No method of a remote source runs under `e.mu`, so the exception in `source.go` goes.
  - `trigger` re-checks the slot rule before `createRun` once it holds `e.mu` again. If the check fails, it gives its claims back and returns `run_active`.
- **X2. Events.**
  - H1 owns `registerEventLines`, and it counts both the total and the folding events from the registered lines (`events_test.go` fixes 7 folding events today). p1-core adds no copy of it.
  - The base-table guard is the base table's line count at H1's base: 71 today, possibly changed by D11.
  - `prompt.enqueued` and `prompt.enqueue_failed` belong to history.
  - `source.redirected` is dropped (X4.1).
- **X3. Build order.**
  1. D11 (`feat/machine-wide`).
  2. **H1** on `feat/history`, branched from `feat/machine-wide`. H1 also takes these: `File` on `prompt` and `step`; `step.sourceFile()`; `e.enqueueMu`; and H2's refusal in `engine_control.go`.
  3. At the same time: **p1-core** on `feat/sources`, branched from H1's head, and **H2**, **H3** and **H4**. Their files are disjoint.
  4. After p1-core: **p2-engine**, **p2-s3** and **p2-api** at the same time, then **p3-finish**.
  5. `feat/history` is never rebased after step 3. Both branches take later changes by merge and regenerate `docs/EVENTS.md`, never merging it by hand.
- **X4. Contradictions resolved.**
  1. A gone, disabled or read-only source is not redirected silently. `enqueuePrompt` returns `errSourceGone` (409 `source_gone`), and the UI offers "Put back in the inbox" of the default source instead.
  2. History takes the base name and order from `step.sourceFile()`, never from `Name`. Run again copies `File`.
  3. A claim or ledger entry names one object: for a folder its name, size, mtime and digest; for S3 its name, ETag and Last-Modified. A removal retry deletes only that object, otherwise only the claim. So a re-enqueued identical prompt is never deleted unrun.
  4. `run.Token` is in the first `run.json`. p1-core adds `e.startToken` and one line in `writeRun`; p2-engine sets it around `createRun`. No signatures change.
  5. `queuePublish` is called outside `queueReport`'s `SkipReport` test.
  6. Downgrade notes go in `docs/OPERATIONS.md`, not `docs/MIGRATION.md`.
**Created:** 2026-12-22   **Base branch:** `main` (at `1513fe5`, with #5–#9 merged), after D11 `feat/machine-wide` of the Svelte plan has merged
**Delivery:** one pull request, `feat/history`, holding the whole feature (the owner prefers fewer PRs, each a whole feature). Four work packages, H1 to H4, build it on that branch. H2, H3 and H4 run at the same time in their own worktrees. If smaller PRs are wanted later, each package can go to `main` as its own PR in the same order, and nothing else changes.
**Review for the owner:** [review.md](review.md)
**Parallel plan with a fixed seam:** the "sources" plan (shared folders and S3 stores). This plan owns everything after a run has taken a prompt.

## Goal

Today a run copies every prompt it takes into `archive/<run>/` and, in the default `folders.snapshot: move`, removes the original from the inbox. Nothing lists those copies, nothing can start them again as a new run or put them back in the inbox, and nothing ever removes them. After this plan:

- NightAgent keeps the original Markdown of every prompt a run took, byte for byte, with its source, its run, step, outcome and links, for `history.keep_days` (default 7) after the run ends.
- An operator lists that history, runs any of it again now as a new run (same or edited text), or puts it back into its source for the next night, through the HTTP API. The Svelte UI builds the screens from the requirements in "UI requirements".

**Success signal**
- A night with three prompts in move mode finishes. `GET /api/history` lists the three with `prompt: "kept"`. `GET /api/history/{run}/{step}/raw` returns bytes equal to the original files (`cmp`).
- Run again schedules the kept copy; the next start runs it (scheduling's plan).
- `POST /api/history/enqueue` with one of them makes a waiting file again, with the same bytes, in its source (or the inbox). The next nightly start runs it only when the inbox schedules by name; otherwise it waits. The UI wording is "Put back as a waiting file".
- With `history.keep_days: 1`, the copies of a run that ended two days ago are gone after the next sweep, `history.removed` is in the log, its run page still has answers and reports, and an in-place Retry of it answers 409 with a clear reason.
- `make test` passes in a Codespace after each work package merges into `feat/history`, and the "Unit tests" check is green on the PR's exact head before it merges to `main`.

## Out of scope

- Where prompts come from and where outputs are published: the sources plan (multiple folders, S3, priorities, connector cards).
- Any UI code. The old `web/*.js` gets nothing; the Svelte rewrite absorbs "UI requirements".
- Removing whole old runs (answers, reports, run pages); see Q3.
- A CLI for history; see Q5.
- A size cap on the archive (prompts are small; the archive keeps what the inbox had, as today).
- Keeping where an enqueued prompt came from after it is in the inbox: the file carries no metadata, only the `prompt.enqueued` record says so.
- Release zips: this plan never touches `release/`; the zip is rebuilt only after `feat/history` has merged.
- The next release's migration guide (`docs/MIGRATION.md` is the 0.1.1 → 0.2.0 guide and stays as it is).

## Background

H1 is committed (`a4b024c`). Read at `a6d8764` (PR #6 head) and checked against `main` at `1513fe5`. Since then `server.go` gained `serveFavicon`, and `runner_attempt.go` passes `stepEnv` to the harness (Docker PR #9). No seam used here changed.

**The lifecycle today**
- `engine_start.go`: `dispatchInbox` → `trigger("schedule")` → `snapshotInbox` → `scanPrompts(inbox)` → `createRun(now, items, nil, nil, by)` → `writeRun`.
- `writeRun`:
  - writes each `prompt.Raw` with `atomic(…, 0600)` into a `.snapshot-*` temp folder under `folders.archive`, then renames it to `archive/<run>/`;
  - `p.Raw` is `os.ReadFile` of the inbox file (`prompts.go:scanPrompts`), so the copy is byte for byte: front matter, CRLF, BOM, any encoding;
  - sets `step.Digest` only for recurring runs (`source != nil`); `archivedPrompt` refuses a copy whose digest changed;
  - then writes `results/<run>/.state/run.json` (the commit point, `docs/DECISIONS.md`).
- In `move` mode, `clearInbox` removes each original only if its bytes still equal `p.Raw`; a changed one stays (`prompt.kept`). `keep` and `copy` leave the originals.
- Recurring runs (`recurring_dispatch.go:startRun`): one step named `prompt.md`, chain `a`, slug = schedule ID, bytes = the schedule's `prompt.md`, `run.Origin` set. Its `settings.json` (and `next.js`) go to `results/<run>/.state/`.

**Who reads `archive/<run>/`**
- Only `runner_attempt.go:archivedPrompt`, at every attempt. That covers the first try, retries, budget waits and steps requeued by `recover()` after a restart. A missing copy makes the attempt fail.
- The in-place controls `POST /api/runs/{run}/{step}/retry|rerun` (`engine_control.go:control`) reopen a finished run: they clear `r.Finished` and queue steps that read the archive again, with no age limit.
- Reports read the answer and the step log, never the archive (`report_make.go`).
- **Nothing deletes `archive/<run>/`.** `docs/OPERATIONS.md:84` says so: "NightAgent never deletes archives, results or reports".

**Runs**
- Every `run.json` is loaded into `e.runs` at start (`engine.go:recover`), newest first, and stays in memory.
- `run.Origin == nil` means "inbox run" to `unfinishedInbox()`, which is the only check the nightly start makes. A manual Run now is refused while any run is unfinished (`slotOwner()`).
- Recurring code treats `Origin != nil` as recurring (`recurring_dispatch.go:reconcileRuns`, `recurring_view.go:latestRuns`, `handleHistory`). So reruns must not use `Origin`.

**Retention to mirror:** `logs.step_keep_days` (`steplog.go:removeStepLogs`).
- Default 7; 0 keeps forever; 0–3650.
- Due when `r.Finished` is before `now.AddDate(0, 0, -days)`; unfinished runs and steps whose report waits are skipped.
- Files are removed outside `e.mu`; `run.json` gets `step.output = {"state":"removed","at":…,"keep_days":N}`.
- One `log.removed` and one `log.remove_failed` per round.
- It runs from `engine.go:loop` at start, hourly, and after each settings save (`e.s != e.removedFor`).
- Precedent from 0.2.0: that removal applied at once to old runs after the update, announced in bold in `CHANGELOG.md` and asked about in `docs/MIGRATION.md`.

**API idiom**
- `server.go:route` refuses non-GET requests without `Content-Type: application/json` (415) and with `Sec-Fetch-Site: cross-site` (403), behind Basic Auth.
- `/api/schedules` is dispatched before `e.mu` is taken and uses method maps, `scheduleError{error, code, fields, retryable}`, `respondError`, `readScheduleBody` (8 MiB, UTF-8, strict JSON) and `page()` cursors (`recurring_api.go`).
- An in-place step action called `rerun` already exists ("requeues a chain suffix"). The new feature must be worded apart from it: "run again" makes a new run.

**Events:**
- `events.go` is the registry. `define()` may sit in any program file (`eventscomplete_test.go:definedEvents` parses them all).
- Every event needs a use in program code (`TestEventsUsed`) and a case (`addEventCases`, `TestEventsCovered`).
- `TestEventRegistry` (`events_test.go`) compares every event with one line of the constant `registeredEvents` (name, level, fields, `?` for optional) and requires exactly 71 events. So any new or changed event also changes that file.
- `docs/EVENTS.md` is generated (`make event-docs`) and checked by `TestEventDocs`.
- The area word must be in `eventAreas`.
- `recurring_view.go` already declares `type historyEntry` and `handleHistory`.

**Settings:** a section in `config.go:defaults()` is valid everywhere. The old Settings page shows only the keys in `web/settings-help.js`, so a new section is invisible there and does no harm. Older releases refuse unknown keys (`merge`: "unknown setting"), and a save from Settings writes every key.

**Decided elsewhere and honoured:**
- D11 of the Svelte plan (`../svelte-plan/plan.md`): no Git coupling, worktree cleanup gone, `{branch}` only in the prompt. A prompt with a removed key such as `repo:` still loads, with a warning; history reruns rely on that.
- The Svelte UI rewrite (same plan) builds every screen.
- `CHANGELOG.md` on `main` has a `## Unreleased` section.

**Test baseline:** `make test` passes on `main`; the Go tests take about 100 s (known; not re-run on this Mac). CI job "Unit tests" (`.github/workflows/tests.yml`) runs `make test` and `make test-race TESTS="TestEventLog TestStepLog"` on Go 1.26.11.

## Approach

**History is not a new store.** It is the archive that already exists plus `run.json`, both already written at the commit point and already loaded at start. A history entry is a `(run, step)` pair whose run still has its copies. This keeps one source of truth, needs no index to repair after a crash, and covers every archive of earlier releases at once.

**What this plan adds:**
1. **Records.**
   - `prompt.Source` → `step.Source`: the source ID, `""` for `folders.inbox`.
   - `step.RerunOf {run, step, edited}`.
   - `run.Trigger`: `schedule`, `manual`, `recurring` or `rerun`.
   - `run.Archive`: when retention removed the copies.
   - `step.Digest` also for reruns.
2. **Retention.** `history.keep_days`, default 7, 0 = forever. A sweep beside `removeStepLogs` removes `archive/<run>/` of runs that ended more than N days ago. It never touches an unfinished run, and it makes in-place Retry refuse such runs.
3. **Read API.** `GET /api/history`, `GET /api/history/{run}/{step}`, `GET /api/history/{run}/{step}/raw`.
4. **Run again.** `POST /api/history/run` makes a new run, `trigger: "rerun"`, from the archived bytes or from edited text. It never reopens or overwrites the old run.
5. **Re-enqueue.** `POST /api/history/enqueue` writes the bytes back through `enqueuePrompt(sourceID, name, raw)`. It never overwrites; it either refuses a taken name or picks a free one when asked.

**Rejected:**
- A separate history index (JSON lines or SQLite): a second commit point that can disagree with `run.json` after a crash.
- `Origin{Kind:"rerun"}` for reruns: the recurring code reads every non-nil `Origin` as a schedule.
- Reusing the in-place `rerun` action: it deletes the old answer and report (`removeResults`).
- Deleting under `e.mu`: the share can be slow. The sweep marks the run, renames the folder under the lock (one syscall), and deletes outside it, like `removeStepLogs` and the staged folders of `recurring_files.go`.
- `log.removed` with `kind: prompts`: prompt copies are not logs. A `history` area is easier to find on the Logs page.

**Seams.** Phase 1 (H1) owns every shared file and leaves stubs in the three files that phase 2 fills: `history_sweep.go`, `history_rerun.go`, `history_enqueue.go`. Phase 2 (H2, H3, H4) then works in disjoint files, at the same time as the sources plan. The stubs never reach `main`: only the finished `feat/history` does.

**Names in package `main`.** All work packages write into one package. To keep names apart:
- H1's types are `pastPrompt` (a list entry) and `pastPromptDetail`, never `historyEntry`, which `recurring_view.go` has.
- H1's functions begin with `history` or `archive`.
- H2's private names begin with `sweep`, H3's with `rerun`, H4's with `enqueue`. Their tests begin with `TestHistorySweep`, `TestHistoryRerun` and `TestHistoryEnqueue`.

## Architecture

### Data on disk and in `run.json`

| Where | What | Written by | Removed by |
|---|---|---|---|
| `archive/<run>/<step>` | the original bytes; mode 0600 in a 0700 folder; no size limit | `writeRun` (today) | H2 sweep, after `history.keep_days` |
| `archive/.removing-<run>/` | a run's copies on their way out | H2 sweep, under `e.mu` | H2 sweep, outside `e.mu` |
| `archive/.snapshot-*` | temp folder of a start that crashed | `writeRun` (today) | H2 sweep, when older than 24 h |
| `results/.history-since` | RFC 3339 time: when this release first looked at history (grace start, Q2) | `historySince` (H1), under `e.mu` | never |
| `run.json` `trigger` | `schedule`, `manual`, `recurring`, `rerun`; absent on older runs | `writeRun` (H1) | — |
| `run.json` `archive` | `{"state":"removed","at":…,"keep_days":7}` (type `outputState`, as `step.output`) | H2 sweep | — |
| `run.json` step `source` | source ID; omitted for `""` (inbox) | `writeRun` from `prompt.Source` (H1) | — |
| `run.json` step `rerun_of` | `{"run":…,"step":…,"edited":true}` | `writeRun` from `prompt.RerunOf` (H1) | — |
| `run.json` step `digest` | SHA-256 of the archived bytes; now also for reruns | `writeRun` (H1) | — |

Still kept after the copies go: `run.json` with every step, answers `results/<run>/<step>.md`, diffs, reports `responses/<run>/*.html`, pages, and step logs until `logs.step_keep_days`.

### Retention rule (one formula for the sweep and the API)

```
since      = historySince(s, now)            // results/.history-since; written as now when absent
removesAt  = max(r.Finished, since).In(s.zone).AddDate(0, 0, keep_days)   // zero time when keep_days == 0 or r.Finished is zero
due        = !removesAt.IsZero() && !removesAt.After(now) && r.Archive == nil && no e.workers entry for r
```

- Counted in calendar days in `schedule.timezone`: a run that ended at 17:30 goes at 17:30 local time N days later. Across a DST change that is 167 or 169 elapsed hours.
- Removal happens at the first sweep after `removesAt`, so within the hour, or at once at start or after a settings save.
- `since` gives the grace of Q2. For runs that end after the first start of this release it has no effect.
- An unfinished run (running, waiting, paused, recovered after a restart) is never due. An in-place retry reopens a run (`Finished` cleared), so it is safe until it ends again.
- `0` keeps forever. Lowering the value takes effect at the next sweep, which a settings save triggers.

### The sweep (H2), step by step

`func (e *engine) removeOldPrompts(now time.Time)` is called from `engine.go:loop` right after `removeStepLogs(now)`, with the same cadence.

1. Take `e.mu`. If `keep_days` is 0, release it and go to step 5. Read `since` with `historySince`; on error release, emit `history.remove_failed` (paths: the marker) and return.
2. Pick up to 50 due runs, oldest first. For each:
   - set `r.Archive = &outputState{State:"removed", At: now.UTC(), KeepDays: days}` and `persist(r)`; on error stop the round (`e.fault` is set);
   - then `os.Rename(archive/<id>, archive/.removing-<id>)`, removing an old `.removing-<id>` first;
   - a missing folder is fine; another error goes to the failed paths.
3. Release `e.mu`. Walk and `os.RemoveAll` each `.removing-<id>`, counting files and bytes.
4. Repeat from 1 while a batch was full, at most 10 batches (500 runs) per round. The rest goes in the next round.
5. **Stragglers.** Read `archive/` once with `os.ReadDir`, outside the lock. It holds only kept runs and leftovers, so it stays small; this step also runs when `keep_days` is 0.
   - `.removing-*`, left by a crash: remove.
   - `.snapshot-*` older than 24 h: remove.
   - A folder named after a run whose `Archive` is already set: a crash or a failed rename came between the mark and the rename. Rename it under `e.mu` (at most 50 per lock hold), then remove it outside.
   - Any other name stays: unfinished and kept runs, and folders of no known run.
6. Emit one `history.removed` if any run's copies went (step 3 and step 5 together), and one `history.remove_failed` if anything failed.

Persist before rename: a failed save removes nothing. A crash after the save leaves a `.removing-<id>` or the marked run's folder, and step 5 of the next round finishes either one. A run marked without a folder needs nothing. Test hooks: `var renameArchive = os.Rename`, `var removeArchive = os.RemoveAll`.

In-place controls (H2, `engine_control.go`, `case "retry", "rerun"`): before reopening, refuse when `r.Archive != nil`. Message: `the prompts of run <id> were removed <N> days after it ended (history.keep_days), so it cannot run again`. Also refuse when any affected step's copy is missing (`os.Lstat`), with `the copy of <step> is missing from the archive, so it cannot run again`. Both are 409 through the existing handler.

### Run again (H3)

`POST /api/history/run`:

1. Read the body with `readScheduleBody`: 1 to 200 items, distinct `(run, step)` and distinct step names.
2. Take `e.mu` for the rest.
   - With `e.fault` set: 503 `state_unavailable`.
   - With `slotOwner() != nil`: emit `run.not_started` through `noteStartError("rerun", &startError{Reason:"run_active", …})`, then 409 `run_active` (Q4).
3. For each item:
   - get the bytes with `historyItem` (404 / 410);
   - take `content` when given, else the archived bytes exactly;
   - parse with `historyPrompt(s, step.Name, st, bytes)`; an `Issue` gives 422 `invalid_prompt` with `fields["items[i].content"]` (or `items[i]`);
   - build `prompt{Name, Chain: st.Chain, Order, Slug, Raw, Options, Source: st.Source, RerunOf: &rerunOf{run, step, edited}}`.
4. Sort stably by chain, then order, and call `createRun(time.Now(), prompts, nil, nil, "rerun")`. On error call `noteStartError("rerun", err)` and answer 500, or 503 when it is `e.fault`.
5. Answer 201 with the run, as `POST /api/runs` does.

The new run is an ordinary manual run with its own ID, archive, results and reports, and `Stop` and `Cutoff` as Run now gets them. It is history itself: a rerun of a rerun points at its direct parent.

A recurring step runs again as a manual run with one step `prompt.md`. It has no `Origin`, so schedules, cursors and `/api/schedules/{id}/runs` do not see it.

**The night does not wait on reruns** (H1, `unfinishedInbox`): an unfinished run with `Trigger == "rerun"` no longer refuses the nightly snapshot. The snapshot is taken on time and waits for the slot behind it, as it waits behind a recurring run today (`docs/DECISIONS.md` line 20 on `main`). Run now and Run again still refuse while any run is unfinished.

### Re-enqueue (H4)

`POST /api/history/enqueue`, all under `e.mu`, items in order:

1. Look up the item (`historyItem`). Take `content` or the archived bytes.
2. Choose the target: `item.source` (`*string`; absent means the step's own `Source`).
3. Choose the base name:
   - `item.name` when given;
   - else the step name when it matches `chains.pattern`;
   - else `"1" + st.Chain + "-" + st.Slug + ".md"`, for a recurring `prompt.md` such as `1a-monday-review.md`;
   - a base that does not match the pattern: 422 `name_required`, or `invalid_name` for a given name.
4. Candidates: the base alone with `on_conflict: "fail"` (default). With `"rename"`:
   - the base;
   - then the base with its chain letter (capture group 2) replaced by `a`…`z` (skipping its own), first the letter already chosen for that original chain in this batch;
   - then its order (group 1) + 1 … + 20 in its own chain;
   - each candidate must re-parse with `chains.pattern` to the intended chain and order, else it is skipped, so a custom pattern is safe.
5. Try each candidate: `historyPrompt(s, cand, st, bytes)` (an `Issue` gives 422 `invalid_prompt`), then `e.enqueuePrompt(target, cand, bytes)`:
   - `nil`: record the result, emit `prompt.enqueued`, go to the next item;
   - `fs.ErrExist` or `errPositionTaken`: with `fail` → 409 `name_taken` or `position_taken`; with `rename` → the next candidate;
   - `errSourceGone` → 409 `source_gone`;
   - `wrongInput` → 422 `invalid_name`;
   - anything else: emit `prompt.enqueue_failed` → 500 `internal_error`.
   - Candidates used up → 409 `no_free_name`.
6. When an item fails:
   - if nothing was enqueued yet, the answer is that error status;
   - otherwise 200 with `items` (those enqueued) and `failed` (index, run, step, code, error, fields);
   - later items are not tried.

The enqueued file is an ordinary inbox prompt. In `move` mode the next snapshot takes it; in `keep` or `copy` it stays, as any prompt does.

### Contracts (exact; the sources plan and phase 2 code against these)

```go
// prompts.go: prompt gains (H1 adds both, unless the sources plan has added Source first)
Source  string   `json:"source,omitempty"` // source ID the prompt was read from; "" = folders.inbox
RerunOf *rerunOf `json:"-"`                // set only on prompts that History runs again

// engine.go (H1)
type rerunOf struct {
	Run    string `json:"run"`
	Step   string `json:"step"`
	Edited bool   `json:"edited,omitempty"`
}
// step gains:
Source  string   `json:"source,omitempty"`
RerunOf *rerunOf `json:"rerun_of,omitempty"`
// run gains:
Trigger string       `json:"trigger,omitempty"` // schedule, manual, recurring or rerun; empty before this release
Archive *outputState `json:"archive,omitempty"` // set when retention removed the run's prompt copies

// engine_start.go (H1): writeRun gains `by` and records Trigger, Source, RerunOf; Digest when source != nil || p.RerunOf != nil
func (e *engine) writeRun(id string, now time.Time, items []prompt, source *origin, audit map[string][]byte, by string) (*run, error)

// prompt_enqueue.go (H1 creates with the inbox-only body; the sources plan then owns the file and replaces the body)
var errPositionTaken = errors.New("another prompt has this step number in its chain")
var errSourceGone = errors.New("this source is no longer configured")

// enqueuePrompt puts raw, unchanged, into a source under name, for its next start. The caller must NOT hold e.mu (binding decision X1).
// It never replaces a prompt. Errors: errors.Is(err, fs.ErrExist) when the name is taken;
// errors.Is(err, errPositionTaken) when another prompt has the same chain and number;
// errors.Is(err, errSourceGone) for an unknown source; errors.As(err, &wrongInput{}) for a name that is
// unsafe or does not match chains.pattern; anything else is a storage failure. It returns once the file is durable.
// The content is not validated here; the caller validates it first.
func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte) error

// history.go (H1): helpers that phase 2 calls and never edits. The caller holds e.mu unless noted.
func historySince(s *settings, now time.Time) (time.Time, error)       // reads results/.history-since, writes now when absent
func historyRemovesAt(r *run, since time.Time, s *settings) time.Time  // zero = never
func archivedPath(s *settings, runID, step string) string
// historyItem finds a step and reads its copy. Errors are *scheduleError: 404 not_found, 410 prompt_removed, 410 prompt_missing.
func (e *engine) historyItem(runID, stepName string) (*run, *step, []byte, error)
// historyPrompt parses raw as a prompt called name: by chains.pattern when name matches it,
// otherwise its front matter and body only, with st.Chain, order 1 and st.Slug. Issue says why it cannot run.
func historyPrompt(s *settings, name string, st *step, raw []byte) prompt

// history_api.go (H1): routes
type historyRef struct{ Run, Step string }
type historyHandler func(w http.ResponseWriter, req *http.Request, ref historyRef) (any, error) // (nil, nil) = response already written

// Stubs that H1 leaves, each answering 501 not_implemented (or doing nothing), replaced by their owners:
func (e *engine) historyRun(w http.ResponseWriter, req *http.Request, _ historyRef) (any, error)     // history_rerun.go, H3
func (e *engine) historyEnqueue(w http.ResponseWriter, req *http.Request, _ historyRef) (any, error) // history_enqueue.go, H4
func (e *engine) removeOldPrompts(now time.Time)                                                    // history_sweep.go, H2
```

`server.go:api`: H1 adds `if parts[0] == "history" { e.historyAPI(w, r, parts[1:]); return }` right after the `schedules` dispatch, before `e.mu` is taken.

`engine.go:loop`: H1 adds `e.removeOldPrompts(now)` after `e.removeStepLogs(now)`.

**The seam with the sources plan, named exactly:**
1. `prompt.Source string` (source ID; `""` = today's inbox). `writeRun` copies it into `step.Source` and keeps archiving the original bytes. History records and API entries carry it as `source`.
2. `func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte) error`, with the semantics of binding decision X1 (the caller does not hold `e.mu`; `errSourceUnavailable` added). Re-enqueue writes through it and nothing else. H1 adds it with the inbox-only body (`sourceID != ""` → `errSourceGone`).
3. The sources plan keeps step names unique within a run. History keys on `(run, step)`, and `archive/<run>/<step>` cannot hold two files of one name.

### HTTP API (goes into `docs/API.md` as section "History", H1)

Errors use the schedule shape `{"error","code","retryable","fields"}`. Requests refused before these routes (credentials, another site, a non-JSON content type) only have `error`, as today.

| Method and path | Request and response |
| --- | --- |
| GET /api/history | Prompts whose copies are kept, newest run first, steps in run order. Accepts `limit` (1–200, default 50), `cursor`, `q` (run ID, step name, slug, schedule ID or source, any case), `status`, `run`, `recurring` (`true` or `false`). Returns `items`, `next_cursor`, `keep_days`, `kept_since` and, when the marker cannot be read or written, `retention_issue`. |
| GET /api/history/{run}/{step} | One entry plus `content` (the text, or null when not UTF-8 or over 8 MiB), `utf8`, `too_large`, `digest` (SHA-256 hex), `options` (its front matter) and `issue` (why it would not run with today's settings, or empty). |
| GET /api/history/{run}/{step}/raw | The original bytes, `Content-Type: text/markdown; charset=utf-8`, `Content-Disposition: attachment`. |
| POST /api/history/run | `{"items":[{"run":"…","step":"…","content":"…"}]}`; `content` is optional edited text. Starts one new run now; HTTP 201 with the run, as `POST /api/runs`. |
| POST /api/history/enqueue | `{"items":[{"run":"…","step":"…","content":"…","name":"…","source":"…"}],"on_conflict":"fail"}`; all but `run` and `step` optional; `on_conflict` is `fail` or `rename`. Returns `{"items":[{"run","step","name","source","renamed","edited"}],"failed":null}`. |

An entry:

```json
{"run":"2026-12-18_1700","step":"02a-refactor.md","chain":"a","slug":"refactor","trigger":"schedule","schedule":"",
 "source":"","rerun_of":null,"status":"done","attempts":1,"started":"…","finished":"…","run_finished":"…",
 "prompt":"kept","removes_at":"2026-12-26T05:12:00Z","title":"Refactor the parser","bytes":812,
 "report":"ready","page":false,"output":null,
 "links":{"answer":"/results/2026-12-18_1700/02a-refactor.md","report":"/responses/2026-12-18_1700/02a-refactor.html"}}
```

- `prompt` is `kept` or `missing` (the run has no `archive` mark but the file is not there). Removed copies are not listed.
- `title` is the first non-empty body line after front matter, `#` stripped, control characters replaced, invalid UTF-8 replaced with U+FFFD, at most 120 characters, read from at most the first 4 KiB, outside `e.mu`.
- `links` follow API.md's rule: prepend `server.base_path`. `answer` appears when the step ended after at least one attempt, `report` when `report` is `ready`, `page` when `page` is true.

| HTTP | `code` | When |
| --- | --- | --- |
| 400 | `invalid_request` | Bad JSON, an unknown field, no items or more than 200, a duplicate item, a bad run or step name, a bad query or cursor. |
| 404 | `not_found` | No such run or step. |
| 405 | `method_not_allowed` | See `Allow`. |
| 409 | `run_active` | Run again while a run is unfinished. |
| 409 | `duplicate_step` | Run again with two prompts of the same name. |
| 409 | `name_taken`, `position_taken`, `no_free_name`, `source_gone` | Enqueue could not place the prompt. `fields` names the item. |
| 409 | `list_changed` | The cursor's item went; load from the start. |
| 410 | `prompt_removed`, `prompt_missing` | The copy went after `history.keep_days`, or is not on disk. |
| 413 | `too_large` | The request is over 8 MiB. |
| 422 | `invalid_prompt`, `invalid_name`, `name_required` | The text would not run, or the name does not fit `chains.pattern`. |
| 500 | `internal_error` | See the log. |
| 503 | `state_unavailable` | The run state cannot be saved (`e.fault`). |

The difference from `POST /api/runs/{run}/{prompt}/rerun` gets one sentence in API.md: that action runs a chain again inside the same run and replaces its answers; History runs prompts again as a new run and keeps the old one.

### Settings (H1)

| Key | Default | Allowed | Effect |
| --- | --- | --- | --- |
| `history.keep_days` | `7` | 0 to 3650 | Days after a run ends that NightAgent keeps the copies of its prompts, so they can run again. `0` keeps them forever. Answers, reports and run pages stay. Applies without a restart. |

Validation message: `history.keep_days must be from 0 to 3650`. Environment: `NIGHTAGENT_HISTORY_KEEP_DAYS`. `nightagent.example.yaml` gains a commented `history:` block after `logs:`.

### Events

| Event | Level | Package | Fields |
| --- | --- | --- | --- |
| `run.started` (changed) | info | H1 | `trigger` adds `rerun`; new optional `rerun_of`: up to 20 `run/step` strings |
| `run.not_started` (changed doc) | warn | H1 | `trigger` adds `rerun` |
| `history.removed` | info | H2 | `runs`, `files`, `bytes`, `keep_days` |
| `history.remove_failed` | warn | H2 | `runs`, `paths` (at most 5), `err`; hint: "Check the permissions and free space of the archive folder." |
| `prompt.enqueued` | info | H4 | `where{Run, Step}` of the original; `file` (the new name), `source?`, `renamed`, `edited` |
| `prompt.enqueue_failed` | error | H4 | `where{Run, Step}`; `file`, `source?`, `err`; hint: "Check the permissions and free space of the inbox folder." |

H1 adds `"history"` to `eventAreas` and `{"History", "history"}` to `eventSections`. H2 and H4 define their events with `define()` in their own files.

**`TestEventRegistry` becomes extendable (H1, `events_test.go`).** Today it holds every event in one constant and requires exactly 71, so each new event would edit the same line.
- H1 changes the `run.started` line to `run.started info trigger steps chains stop_at? cutoff_at? rerun_of?`.
- H1 adds `var moreRegisteredEvents []string` and `func registerEventLines(lines ...string) bool` (appends; returns true). It builds `want` from `registeredEvents` plus `moreRegisteredEvents`, refuses a name listed twice, and replaces the fixed count with `len(want) == len(eventList)`. A guard keeps the base constant at 71 lines, so a lost line still fails.
- H2 and H4 register their lines from their own `*_events_test.go`, as `var _ = registerEventLines("history.removed info runs files bytes keep_days", …)`, the same way `addEventCases` works.

### UI requirements (for the Svelte plan to absorb)

- **U1. Where** (Q1): the Prompts page gets two tabs, **Inbox** (today's page) and **History**. Addresses `#prompts/history` and `#prompts/history/<run>/<step>`. The alternative is a rail item `#history`.
- **U2. History list:** a `tbl` with these columns:
  - a checkbox;
  - the prompt name in mono and the first line, muted;
  - the run (link `#run/<id>`), and when it ended, relative;
  - the state, as `st` dot and word;
  - where it came from: Nightly, Run now, the schedule's name, or "Rerun of …", plus the source when sources exist;
  - "goes in 3 d", faint, when `removes_at` is set.
  - Above it, search (`q`) and chips All · Failed · Done. Load more by `next_cursor`.
  - Empty: "Prompts appear here after a run takes them, for N days (Settings › History)." With 0: "for as long as you keep them".
- **U3. Selection bar** for one or more rows: **Run again** and **Put back in the inbox**.
- **U4. Details** (drawer on desktop, sheet on phone):
  - the original text, read-only, mono, front matter included;
  - size, the first 12 characters of the digest, and Answer, Report and Page links;
  - `issue` in `text-bad` when it would not run now;
  - actions: Run again, Put back in the inbox, **Edit, then run** (editor prefilled; then Run now or Put in the inbox), and Download original (`/raw`);
  - editing is off, with its reason, when `utf8` is false or `too_large` is true.
- **U5. Run page:** a "Run again" menu: All prompts · Failed and skipped · Choose… (opens History filtered `run=<id>`). It is worded apart from "Retry failed", which works in place. With `run.archive` set, both are disabled with "Prompts removed after N days".
- **U6. Step page:** Retry (in place, as today), **Run again**, **Put back in the inbox**. The header links "Rerun of <run>/<step>" when `rerun_of` is set, marked "edited" when it was. Removed or missing copy: disabled, with the reason.
- **U7. Runs table:** the trigger column reads `trigger`: Nightly, Run now, Rerun, or the schedule name when `origin` is set. Older runs without `trigger` show "Nightly or Run now".
- **U8. Errors in place, no `confirm()`:**
  - `name_taken` or `position_taken`: "1a-review.md is already in the inbox", with **Add as a new chain** (resend with `on_conflict: "rename"`) and **Rename…**;
  - `no_free_name`: ask for a name;
  - `source_gone`: "Its source is no longer set up", with **Put it in the inbox** (`source: ""`);
  - `run_active`: "Another run is working", with **Put back in the inbox instead**;
  - 410: "The copy was removed after N days."
  - A partial enqueue says "2 of 3 put back" and names the failure.
- **U9. Byte fidelity:** send `content` only when the operator changed the text. A textarea turns CRLF into LF.
- **U10. Settings, section History:**
  - "Keep prompts for [7] days (0 keeps them forever)";
  - help: "NightAgent keeps an exact copy of every prompt a run takes, so you can run it again. Copies go this many days after their run ends. Answers and reports stay.";
  - when the value goes down, an inline note: "Copies older than N days go right after you save."
- **U11. After the action:** Run again opens `#run/<new id>`. Put back shows a toast naming the file, with a link to `#prompts`.

## File map

Phase 1 is one worker (H1) committing on `feat/history`. Phase 2 is three workers (H2, H3, H4). Each works in its own worktree, branched from `feat/history` once H1 is on it, and touches disjoint files.

| Path | Change | Phase | Owner |
|---|---|---|---|
| `config.go` | `history` section in `defaults()` (line after `logs`), limit row after `logs.step_keep_days` | 1 | p1-h1-record |
| `nightagent.example.yaml` | `history:` block after `logs:` | 1 | p1-h1-record |
| `prompts.go` | `prompt.Source`, `prompt.RerunOf` (struct only) | 1 | p1-h1-record |
| `engine.go` | `rerunOf` type; step `Source`, `RerunOf`; run `Trigger`, `Archive`; loop calls `removeOldPrompts` | 1 | p1-h1-record |
| `engine_start.go` | `writeRun` (+`by`, Trigger, Source, RerunOf, Digest), `createRun` passes `by`, `noteStarted` (`rerun_of`), `unfinishedInbox` skips `rerun` | 1 | p1-h1-record |
| `server.go` | `history` dispatch in `api()` after `schedules` | 1 | p1-h1-record |
| `events.go` | `eventAreas` + `history`; `run.started`, `run.not_started` field docs; `rerun_of?` field | 1 | p1-h1-record |
| `eventscomplete_test.go` | `eventSections` + `{"History", "history"}` | 1 | p1-h1-record |
| `events_test.go` | `run.started` line + `rerun_of?`; `moreRegisteredEvents`, `registerEventLines`, count = table length (see Events) | 1 | p1-h1-record |
| `history.go` | new: helpers of "Contracts", `pastPrompt` projection, title | 1 | p1-h1-record |
| `history_api.go` | new: `historyAPI` router, list, read, raw | 1 | p1-h1-record |
| `prompt_enqueue.go` | new: `enqueuePrompt` inbox body, `errPositionTaken`, `errSourceGone`; then the sources plan's | 1 | p1-h1-record |
| `history_fixtures_test.go` | new: shared test helpers (`finishedHistoryRun`, `historyCall`, `archiveBytes`, a file-read counter hook) | 1 | p1-h1-record |
| `history_test.go` | new: records, byte fidelity, `unfinishedInbox`, settings | 1 | p1-h1-record |
| `history_api_test.go` | new: list, read, raw, routes, CSRF | 1 | p1-h1-record |
| `history_events_test.go` | new: `run.started/rerun` case | 1 | p1-h1-record |
| `prompt_enqueue_test.go` | new | 1 | p1-h1-record |
| `docs/CONFIG.md` | section "History" after "Logs"; downgrade note | 1 | p1-h1-record |
| `docs/API.md` | section "History" between the main table and "Logs", all five endpoints; the rerun sentence | 1 | p1-h1-record |
| `docs/DECISIONS.md` | three lines (see Decisions) | 1 | p1-h1-record |
| `docs/OPERATIONS.md` | lines 84 and 129: what is removed now | 1 | p1-h1-record |
| `README.md` | line 131 (archive kept N days), one feature line | 1 | p1-h1-record |
| `CHANGELOG.md` | bullets under `## Unreleased` for the whole feature, the upgrade warning in bold | 1 | p1-h1-record |
| `history_sweep.go` | stub by p1 (empty body); then the sweep and its events | 2 | p2-h2-retention |
| `history_sweep_test.go`, `history_sweep_events_test.go` | new | 2 | p2-h2-retention |
| `engine_control.go` | refuse retry and rerun of removed or missing copies | 2 | p2-h2-retention |
| `history_rerun.go`, `history_rerun_test.go` | stub and its 501 test by p1; then Run again | 2 | p2-h3-run-again |
| `history_enqueue.go`, `history_enqueue_test.go` | stub and its 501 test by p1; then re-enqueue and its events | 2 | p2-h4-enqueue |
| `history_enqueue_events_test.go` | new | 2 | p2-h4-enqueue |
| `docs/EVENTS.md` | generated; see the rule below | 1, 2 | whoever adds events: H1, H2, H4 |

**Rule for `docs/EVENTS.md`** (a deliberate exception): it is generated from the registry, and `TestEventDocs` fails when it is stale.
- Each work package that adds or changes events runs `make event-docs` and commits the result.
- After each merge into `feat/history`, and after each rebase of `feat/history` on `main`, the coordinator runs `make event-docs` again and commits what changes.
- A conflict in it is resolved only by regenerating, never by hand. The sources plan follows the same rule.

### Files the sources plan also wants (proposal)

| File | This plan touches | Proposal |
|---|---|---|
| `prompts.go` | `prompt` struct: `Source`, `RerunOf` | Whichever plan merges first adds `Source`; the other rebases. The sources plan owns `scanPrompts` and everything else in the file. |
| `engine_start.go` | `writeRun`, `createRun`, `noteStarted`, `unfinishedInbox` (H1 only) | The sources plan owns `snapshotInbox`, `clearInbox`, `trigger` and `noteStartError`, and does not edit H1's four. Phase 2 of this plan does not touch the file. |
| `prompt_enqueue.go` | created by H1 | The sources plan owns it after H1. If the sources plan merges first with `enqueuePrompt`, `feat/history` rebases onto it, uses theirs and drops its own copy. |
| `config.go` | `history` defaults line, one limit row | The sources plan adds its section elsewhere (not next to `logs`), and its validation in its own file. |
| `engine.go` | struct fields, one loop line | Different hunks; rebase. |
| `server.go` | one dispatch line after `schedules` | The sources plan puts `sources` somewhere else in `api()`. |
| `events.go` | `eventAreas`, `run.started` docs | Same line for both areas: the second plan to merge rebases. |
| `events_test.go` | H1 makes `registeredEvents` extendable (`registerEventLines`) | The sources plan registers its lines from its own test files; if it merges first and edits the base table instead, H1 rebases onto it. |
| `docs/CONFIG.md`, `docs/API.md`, `docs/DECISIONS.md`, `CHANGELOG.md`, `README.md`, `nightagent.example.yaml` | own sections (see map) | Separate sections; the second to merge rebases. |
| `docs/EVENTS.md` | generated | The rule above. |

Order: the two feature PRs (`feat/history` and the sources PR) merge one after the other, whichever is green first. The second rebases, regenerates `docs/EVENTS.md` and waits for green on its new head. All of this plan's shared edits are in H1, so a rebase meets them in one place. Phase 2 touches only `history_sweep*.go`, `history_rerun*.go`, `history_enqueue*.go`, `engine_control.go` and `docs/EVENTS.md`.

## Shared surface (phase 1 owns all of it)

- **Types:** `rerunOf`; the new fields of `prompt`, `step` and `run`; `historyRef`, `historyHandler`.
- **Config:** `history.keep_days`, its validation, the example YAML.
- **Seam:** `enqueuePrompt` with its errors.
- **Helpers:** `historySince`, `historyRemovesAt`, `archivedPath`, `historyItem`, `historyPrompt`.
- **Route registration:** `server.go` and the router in `history_api.go`, with the three stubs.
- **Registry:** the `history` area, the changed `run.started` and `run.not_started` docs, and the extendable `TestEventRegistry` table.
- **Test fixtures:** `history_fixtures_test.go`.
- **Docs:** every doc of the feature, written as its contract.

Phase 2 consumes these and never edits them. If a phase-2 worker finds one wrong, it stops and reports. The coordinator amends the plan and commits the fix on `feat/history`, and the other workers merge it in.

## Phases

All work runs in a GitHub Codespace on the repository, never on this Mac. `feat/history` is branched from `main` once D11 has merged.

**Branch and PR flow:**
- After H1, the coordinator pushes `feat/history` and opens its PR to `main` as a draft, so "Unit tests" runs on every push.
- Phase-2 workers branch from `feat/history` in their own worktrees (`feat/history-retention`, `feat/history-run-again`, `feat/history-enqueue`), one Codespace or one worktree each.
- The coordinator merges each into `feat/history` once its tests pass in its worktree, one at a time, then runs `make test` and `make event-docs` on `feat/history` and pushes.
- Before the final merge: rebase `feat/history` on `main`, regenerate `docs/EVENTS.md`, push, and mark the PR ready.
- It merges to `main` only when "Unit tests" is green on its exact head (`gh pr merge --match-head-commit <sha>`). How to merge (merge commit, squash, fast-forward) is the owner's or coordinator's call.

### Phase 1: H1, "keep and list the prompts each run took" (1 agent: p1-h1-record, on `feat/history`)

- [ ] Write the tests first, then make them pass:
  - `history_test.go`: `TestHistorySettings`, `TestHistoryRecord`, `TestHistoryArchiveExact`, `TestHistoryNightWaitsBehindRerun`;
  - `history_api_test.go`: `TestHistoryList`, `TestHistoryRead`, `TestHistoryRaw`, `TestHistoryRoutes`;
  - `prompt_enqueue_test.go`: `TestEnqueuePromptInbox`;
  - stub tests `TestHistoryRunStub` (`history_rerun_test.go`) and `TestHistoryEnqueueStub` (`history_enqueue_test.go`).
  - Proof: `make test-only TESTS="TestHistory TestEnqueuePrompt"`.
- [ ] `config.go`, `nightagent.example.yaml`. Proof: `make test-only TESTS="TestHistorySettings TestLogSettings"`.
- [ ] Records: `prompts.go`, `engine.go` fields, `engine_start.go`. Proof: `make test-only TESTS="TestHistoryRecord TestHistoryArchiveExact TestHistoryNightWaitsBehindRerun TestRunNow"`.
- [ ] `prompt_enqueue.go`. Proof: `make test-only TESTS="TestEnqueuePromptInbox"`.
- [ ] `history.go`, `history_api.go`, the stubs, the `server.go` line, the `engine.go` loop line. Proof: `make test-only TESTS="TestHistoryList TestHistoryRead TestHistoryRaw TestHistoryRoutes"`.
- [ ] `events.go`, `events_test.go` (extendable table, `run.started` line), `eventscomplete_test.go`, `history_events_test.go`; then `make event-docs`. Proof: `make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"`.
- [ ] Docs from the map. Proof: the requests and responses in the History section of `docs/API.md` are the ones `TestHistoryList`, `TestHistoryRead` and the phase-2 tests send and check. The reviewer compares them.
- [ ] `make test` green in the Codespace. Commit and push `feat/history`, and open the draft PR.

Acceptance:
- Every success-signal item about records and the read API holds in `TestHistoryList` and `TestHistoryRaw`.
- POST `run` and `enqueue` answer 501 `not_implemented`.
- A new run's `run.json` has `trigger`.
- An unfinished rerun no longer refuses the nightly snapshot; an unfinished manual run still does.
- "Unit tests" is green on the draft PR's head.

### Phase 2: three agents, started together once H1 is on `feat/history`

- **p2-h2-retention** (`feat/history-retention`), "remove prompt copies after history.keep_days". Owns `history_sweep.go`, `history_sweep_test.go`, `history_sweep_events_test.go` and `engine_control.go`, and regenerates `docs/EVENTS.md`.
  - [ ] Tests first (`TestHistorySweep*`, the edge-case rows marked H2, and `TestHistorySweepEndToEnd`), then the sweep and the control refusal. Proof: `make test-only TESTS="TestHistorySweep TestStepLogRemoval"` and `make test-race TESTS="TestHistorySweep"`.
  - [ ] Events: `define()` in `history_sweep.go`, lines through `registerEventLines` and cases through `addEventCases` in `history_sweep_events_test.go`, then `make event-docs`. Proof: `make test-only TESTS="TestEventRegistry TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered"`.
  - [ ] `make test` green in its worktree; report for the merge into `feat/history`.
- **p2-h3-run-again** (`feat/history-run-again`), "run past prompts again as a new run". Owns `history_rerun.go` and `history_rerun_test.go`.
  - [ ] Tests first (`TestHistoryRerun*`, including `TestHistoryRerunEndToEnd`), then the handler. Proof: `make test-only TESTS="TestHistoryRerun"` and `make test-race TESTS="TestHistoryRerun"`.
  - [ ] A `run.not_started/rerun` variant in `history_rerun_test.go`. Proof: `make test-only TESTS="TestEveryEvent TestEventsCovered"`.
  - [ ] `make test` green in its worktree; report for the merge into `feat/history`.
- **p2-h4-enqueue** (`feat/history-enqueue`), "put past prompts back into the inbox". Owns `history_enqueue.go`, `history_enqueue_test.go` and `history_enqueue_events_test.go`, and regenerates `docs/EVENTS.md`.
  - [ ] Confirm the `enqueuePrompt` contract against the sources plan's state on `main` and in its open PR; if it changed, stop and report.
  - [ ] Tests first (`TestHistoryEnqueue*`, including `TestHistoryEnqueueEndToEnd`), then the handler. Proof: `make test-only TESTS="TestHistoryEnqueue TestEnqueuePrompt"` and `make test-race TESTS="TestHistoryEnqueue"`.
  - [ ] Events: `define()` in `history_enqueue.go`, lines and cases in `history_enqueue_events_test.go`, then `make event-docs`. Proof: `make test-only TESTS="TestEventRegistry TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered"`.
  - [ ] `make test` green in its worktree; report for the merge into `feat/history`.

Merge into `feat/history`: in the order the three finish. Their files are disjoint, so the only conflict possible is `docs/EVENTS.md`, which the coordinator regenerates.

### Phase 3: review (once, on the whole PR, before it is marked ready)

- `p3-cr`: a fresh code reviewer (the `development-workflow` review stage), plus one reviewer from another company (Codex) when its allowance has room. CRITICAL and HIGH are fixed before the merge.
- `p3-sec`: a security review of the new routes (archive bytes served, names from the URL) and of the writes into the inbox.

### Brief for every worker (copy into each prompt)

- Work in a GitHub Codespace on the repository. Do not build or test on the Mac.
- Touch only the files your row of the file map names. When you need a change elsewhere, stop and report.
- Test first: write the failing test, run it, see it fail for the right reason, then make it pass.
- Commit with the neutral author, set per command:
  `GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "feat: …"`.
  Do not change git config.
- Conventional commit messages. **No AI attribution in any commit, PR text or comment: no `Co-Authored-By` trailer, no "Generated with" line.** Check `git log --format=%B origin/main..` for trailers before pushing.
- No personal names, home paths, emails or account names in code, docs, fixtures or screenshots. Use `example.invalid` and placeholder paths.
- Commit after each green step on your own branch (named in your row). The coordinator merges it into `feat/history`. Never push to `main`. Only `feat/history` gets a PR to `main`, with a summary and a test plan, and it merges only after "Unit tests" passes on its exact head SHA.
- Do not touch `release/` or `web/`.

## Test strategy

### Critical-path tests

```bash
make test                                                     # each work package and the PR, in the Codespace; Go tests about 100 s plus node --check
make test-only TESTS="TestHistory TestEnqueuePrompt"          # the feature's tests (H1 adds both prefixes)
make test-only TESTS="TestEveryEvent TestEventDocs TestEventsUsed TestEventsCovered TestEventRegistry"
make event-docs && git status --short docs/EVENTS.md          # after adding or changing events; commit what it changes
make test-race TESTS="TestHistory"                            # H2, H3, H4
make test TESTARGS="-coverprofile=build/cover.out"           # then statement coverage per file:
awk -F'[: ]' 'NR>1 && $1 ~ /(history|prompt_enqueue)[a-z_]*\.go$/ {n[$1]+=$3; if ($4>0) c[$1]+=$3} END {for (f in n) printf "%5.1f%% %s\n", 100*c[f]/n[f], f}' build/cover.out | sort -k2
```

The profile lists blocks as `file:start,end statements count`. The `awk` line adds up the statements per file, and the covered ones. `go tool cover -func` would give per-function numbers only.

`make test-only` fails when a word matches no test (`scripts/run-tests.sh`), so these words exist from H1 on.

### Edge cases

| Case | Axis | Status |
|---|---|---|
| Inbox empty; history empty → `items: []`, `next_cursor: null` | cardinality | covered — `TestHistoryList/empty` (H1) |
| One run, one prompt; 250 entries over 3 pages; cursor whose item went → 409 `list_changed` | cardinality | covered — `TestHistoryList/pages` (H1) |
| Original bytes with CRLF, BOM, trailing spaces, front matter, NUL, invalid UTF-8 survive snapshot, raw, run again and enqueue unchanged | malformed | covered — `TestHistoryArchiveExact` (property, 200 seeded cases, H1); `TestHistoryRerunExact` (H3); `TestHistoryEnqueueExact` (H4) |
| Invalid UTF-8 copy: `content` null, `utf8` false; run again unedited works; edited content must be UTF-8 (`readScheduleBody`) | malformed | covered — `TestHistoryRead/not utf8` (H1), `TestHistoryRerun/not utf8` (H3) |
| Copy over 8 MiB: `content` null, `too_large`; raw serves all of it | boundaries | covered — `TestHistoryRead/large` (H1) |
| Request body over 8 MiB → 413; 0 items or 201 items → 400; unknown JSON field → 400 | boundaries | covered — `TestHistoryRerun/limits` (H3), `TestHistoryEnqueue/limits` (H4) |
| `keep_days` 0 keeps forever; 3650 and 0 accepted; −1 and 3651 refused with `history.keep_days must be from 0 to 3650`; env override | boundaries | covered — `TestHistorySettings` (H1), `TestHistorySweep/zero` (H2) |
| Run ended N days ago exactly, a minute less, a minute more | boundaries | covered — `TestHistorySweep/edges` (H2) |
| DST: run ended the day before 2026-10-25 (Asia/Jerusalem falls back) and before 2027-03-26 (springs forward); `removes_at` equals the sweep's moment | time | covered — `TestHistorySweep/dst` (H2), `TestHistoryList/removes_at` (H1) |
| Clock jumps forward (an idle VM catches up): due copies go at the next sweep; only finished runs | time | covered — `TestHistorySweep/jump` (H2); accepted behaviour |
| Clock goes back: nothing becomes due early (`removes_at` is absolute) | time | covered — `TestHistorySweep/back` (H2) |
| Upgrade: runs older than `keep_days` before the first start are kept until `since + keep_days` (Q2 default) | time | covered — `TestHistorySweep/grace` (H2) |
| Marker unreadable or unwritable: no sweep, `history.remove_failed`; list has `retention_issue` | failure | covered — `TestHistorySweep/marker` (H2), `TestHistoryList/marker` (H1) |
| Unfinished, paused, waiting or recovered run of any age is never swept | concurrency | covered — `TestHistorySweep/unfinished` (H2) |
| In-place Retry or Rerun of a swept run → 409 with the reason; of a run whose copy is missing → 409; before removal still works | concurrency | covered — `TestHistorySweep/retry refused` (H2) |
| Sweep and Retry, Run again or enqueue at once (two writers): serialised by `e.mu`; no attempt reads a renamed folder | concurrency | covered — `TestHistorySweep/race` under `-race` (H2) |
| Two enqueues of the same name at once: the second gets `name_taken` or a new name, never an overwrite | concurrency | covered — `TestHistoryEnqueue/same name` (H4) |
| Operator writes the same name over the share between the check and the rename | concurrency | out of scope — the same window as `putPrompt` today; the operator's file is replaced. Documented. |
| Enqueue while the nightly snapshot runs: serialised by `e.mu`; the file is in the next snapshot, not the current one | concurrency | covered — `TestHistoryEnqueue/during snapshot` (H4) |
| Crash after mark, before rename; after rename, before delete; during delete; folder gone without a mark | failure | covered — `TestHistorySweep/crash` with `renameArchive` and `removeArchive` hooks (H2) |
| `persist` fails during the sweep: nothing renamed, round stops, `e.fault` set | failure | covered — `TestHistorySweep/save fails` (H2) |
| Folder cannot be removed (read-only parent) → `history.remove_failed` with at most 5 paths | failure | covered — `TestHistorySweep/remove fails`, skipped as root (H2) |
| `.snapshot-*` older than 24 h removed, younger kept | failure | covered — `TestHistorySweep/leftovers` (H2) |
| 5,000 due runs: at most 50 per lock hold, at most 500 per round, the rest next round | scale | covered — `TestHistorySweep/batches` (H2) |
| 100,000 runs in memory: a page reads only its own items' files (at most `limit`), counted by a hook, and the projection reads no file | scale | covered — `TestHistoryList/many` (H1; no timing assertion, so no flake on CI) |
| Unknown run or step → 404; names with `..`, `/`, a leading dot → 400 | absence / malformed | covered — `TestHistoryRoutes` (H1) |
| Copy missing on disk → listed as `missing`; read, raw, run again, enqueue → 410 `prompt_missing` | absence | covered — `TestHistoryRead/missing` (H1), H3 and H4 tests |
| Copy removed → not listed; 410 `prompt_removed` | absence | covered — `TestHistoryRead/removed` (H1) |
| Archive folder moved by a restart with a new `folders.archive` | absence | covered as `missing` — `TestHistoryRead/missing` (H1) |
| Run again while a run is unfinished → 409 `run_active` and `run.not_started` trigger `rerun` | concurrency | covered — `TestHistoryRerun/active` (H3) |
| Nightly minute while a rerun works: the snapshot is taken and waits; while a manual run works: refused as today | concurrency | covered — `TestHistoryNightWaitsBehindRerun` (H1) |
| Run again: one step; a whole run (chain order kept); steps from two runs; two with the same name → 409 `duplicate_step` | cardinality | covered — `TestHistoryRerun/sets` (H3) |
| Edited text with bad front matter → 422 `invalid_prompt` with `fields`; unedited copy that today's settings refuse → 422 | malformed | covered — `TestHistoryRerun/invalid` (H3) |
| Old copy with `repo:` front matter (D11 removed key) runs again with a warning | malformed | covered — `TestHistoryRerun/removed key` (H3) |
| Recurring step runs again: manual run, no `Origin`, schedule cursor and `/api/schedules/{id}/runs` unchanged | correctness | covered — `TestHistoryRerun/recurring` (H3) |
| Enqueue a recurring `prompt.md` → `1a-<schedule>.md`; custom `chains.pattern` it does not fit → 422 `name_required` | malformed | covered — `TestHistoryEnqueue/recurring name` (H4) |
| `name_taken`, `position_taken`, `rename` picks the next letter, batch keeps one letter per original chain, all candidates taken → `no_free_name` | concurrency / boundaries | covered — `TestHistoryEnqueue/conflicts` (H4) |
| Source gone (`source: "x"` before sources exist) → 409 `source_gone`; `source: ""` puts it in the inbox | absence | covered — `TestEnqueuePromptInbox` (H1), `TestHistoryEnqueue/source` (H4) |
| Batch of three, the second fails → 200 with one in `items` and `failed`; the first fails → its error status | failure | covered — `TestHistoryEnqueue/partial` (H4) |
| Inbox unwritable → 500 and `prompt.enqueue_failed` | failure | covered — `TestHistoryEnqueue/storage` (H4) |
| POST without `application/json` → 415; `Sec-Fetch-Site: cross-site` → 403; wrong password → 401 | security | covered — `TestHistoryRoutes` (H1) |
| Run state not savable (`e.fault`) → 503 `state_unavailable` for run again | failure | covered — `TestHistoryRerun/fault` (H3) |
| Downgrade: 0.2.0 reads `run.json` with the new fields (ignored), refuses `history` in YAML | compatibility | covered for `run.json` — `TestHistoryRecord/old reader` (H1, unmarshals into a copy of the 0.2.0 struct); YAML refusal documented, not tested |
| `run.json` of 0.2.0 without `trigger`, `source`, `archive` | compatibility | covered — `TestHistoryRecord/old runs` (H1) |

### Coverage

- **Target: 80% of statements** in `history.go`, `history_api.go`, `prompt_enqueue.go`, `history_sweep.go`, `history_rerun.go` and `history_enqueue.go`, measured by the `awk` line above. Every error code in the API table has a test that triggers it.
- **Shape:**
  - unit tests for `historyRemovesAt`, `historyPrompt`, candidate names and the title;
  - HTTP tests through `e.handler()` with `httptest` for every route and code;
  - one property test for byte fidelity;
  - fault-injection tests for the sweep;
  - one end-to-end Go test per phase-2 work package with the fake harness (`build/fake-claude`, made by `make fixtures`): a night, then History, then the action, then the result on disk.
- **Exempt:** the stubs (gone after phase 2) and `server.go`'s one dispatch line (covered through the routes).
- The browser tests belong to the Svelte plan.

## Definition of done

- H1 to H4 merged into `feat/history`, and `feat/history` merged to `main` through its one PR, green on its exact head.
- The success signal shown end to end on `feat/history` in a Codespace, with the fake harness, before the PR is marked ready: `make test-only TESTS="TestHistorySweepEndToEnd TestHistoryRerunEndToEnd TestHistoryEnqueueEndToEnd"` passes. Each work package adds its own test, in its own test file.
- `docs/CONFIG.md`, `docs/API.md`, `docs/EVENTS.md`, `docs/DECISIONS.md`, `docs/OPERATIONS.md`, `README.md` and `CHANGELOG.md` describe what was built. "NightAgent never deletes archives" is gone.
- The Svelte plan has absorbed "UI requirements" (an amendment line in `../svelte-plan/plan.md`, written by the coordinator).
- No commit on `feat/history` or the three work branches has an attribution trailer (`git log --format=%B origin/main..feat/history` check before every push).
- This plan's status is `complete`, with amendments for anything that changed.

## Risks and unknowns

- **Retention deletes the only copy of a moved prompt** (in move mode the original is gone from the inbox). → It removes only finished runs. `0` keeps forever. The grace of Q2 applies, and the CHANGELOG warns in bold. Answers and run pages stay.
- **Both plans edit the same files at once.** → The hunks are assigned per plan ("Files the sources plan also wants"). All of this plan's shared edits sit in H1. The two feature PRs merge one at a time, with a rebase. The generated-docs rule covers `docs/EVENTS.md`.
- **The `enqueuePrompt` contract may not suit an S3 source** (receiver, `e.mu` held during network I/O). → The sources planner confirms it before H4 starts. A body with network I/O bounds it with a timeout. If the contract changes, amend this plan before H4.
- **The event table in `events_test.go`** fixes the count at 71, so every new event would edit one line. → H1 makes it extendable (`registerEventLines`), and the sources plan registers its lines the same way.
- **In-place Retry of an old run after its copies are gone** would fail mid-attempt. → H2 refuses it with a reason, and U5 and U6 disable the buttons.
- **Byte drift through the browser** (textarea CRLF→LF). → Without `content` the server always uses the archived bytes (U9).
- **One big PR is slower to review and to rebase.** → The work packages stay as separate merge commits on `feat/history`, so the review can go package by package. If the sources plan merges first, only H1's hunks conflict. If the PR grows too large, H1 can go to `main` alone first, and the rest follows as a second PR.
- **The stubs (501) must not ship.** → They exist only on `feat/history`. Its PR stays a draft until H3 and H4 are merged in, and `TestHistoryRunStub` and `TestHistoryEnqueueStub` are replaced by the real tests.
- **Lock hold with a huge history.** → At most 50 runs per lock hold. Files are read and removed outside the lock. At most 500 runs per round.
- **Downgrade:** releases before this one refuse a YAML file with `history`, and a save from Settings writes it. → `docs/CONFIG.md` and `docs/OPERATIONS.md` say to remove the section before going back. `run.json` fields are ignored by older readers. A re-upgrade marks swept runs again, because H2 also refuses a missing copy.
- **Reruns before the nightly start.** Before H1 a manual run blocked the night; reruns no longer do. Run now still does, as today. → Recorded in `docs/DECISIONS.md`.
- **The Svelte plan does not absorb U1–U11 in time.** → Until it does, the feature works through the API only; the coordinator adds the amendment.
- **D11 not merged when H1 starts.** → H1 bases on `main` after `feat/machine-wide`. If it is late, H1 starts on `main` and rebases. The only overlaps are `engine_start.go` hunks and `prompts.go`.
- Q1: Where does History live in the UI: a History tab in Prompts or its own item in the rail -> your call; recommend a History tab in Prompts (the rail stays as the owner set it); default a History tab in Prompts. -> answered 2026-12-23: a History tab inside Prompts (the rail stays one list, DESIGN.md)
- Q2: On the first start after the update, copies of runs that ended more than 7 days ago: remove them at once (as the 0.2.0 step-log update did) or keep them 7 more days -> your call; recommend keeping them 7 more days; default 7 more days. -> answered 2026-12-23: keep those copies `keep_days` more days after the first start, then sweep as usual (in `move` mode a copy is the only original) [REVISIT]
- Q3: Does `history.keep_days` remove only the prompt copies, or whole old runs with answers, reports and run pages -> your call; recommend only the prompt copies; default only the prompt copies. -> answered 2026-12-23: prompt copies only; answers, reports and run pages stay
- Q4: "Run again" while another run is working: refuse and offer "Put back in the inbox", or wait in line behind it -> your call; recommend refuse, as Run now does; default refuse. -> answered 2026-12-23: refuse with 409 `run_active` and offer Put back in the inbox (same rule as Run now)
- Q5: A terminal command `nightagent history list|enqueue`, or the API and UI only -> your call; recommend API and UI only (by hand: copy `archive/<run>/<step>` into the inbox); default API and UI only. -> answered 2026-12-23: no CLI; API and UI only

## Decisions

The repository has no `.adr/`; its decision log is `docs/DECISIONS.md`. H1 adds these lines there:
- History is the run's archive plus `run.json`, not a separate store. Copies of prompts go `history.keep_days` after their run ends, counted in calendar days of `schedule.timezone`, never while the run is unfinished. Answers and reports stay.
- Running a prompt again always makes a new run (`trigger: rerun`, `rerun_of` per step) and never changes the old one. Putting a prompt back writes through `enqueuePrompt`, which never replaces a prompt. An unfinished rerun does not stop the nightly snapshot, which waits behind it.
- Retention marks the run, renames its folder under the lock and deletes it outside the lock, so a crash at any moment is finished by the next round.

## Amendments

- 2026-12-23: the owner's delegate answered every question, and the two plans were reconciled (binding decisions X1–X4 at the top).

- 2026-12-23, after the plan-reviewer (needs-changes):
  - `events_test.go` added to H1 with an extendable `TestEventRegistry` table; `TestEventRegistry` added to the H2 and H4 proofs.
  - The sweep's step 5 now finishes runs that were marked but whose folder is still there.
  - Name prefixes per work package.
  - Base `1513fe5`, and the DECISIONS line is now 20.
  - Coverage measured per file with `awk`.
  - The EndToEnd tests are named in the phase steps.
- 2026-12-23: delivery is one PR, `feat/history`, built by four work packages, because the owner prefers fewer PRs, each a whole feature. The four-PR split stays possible.
- 2026-12-23: H3 "Run again" is replaced by scheduling's Add dialog (`POST /api/queue` with `history` or `history_steps`, `.plan/scheduling/plan.md`); `POST /api/history/run`, `history_rerun.go` and `TestHistoryRunStub` were removed before merge. H4 Put back keeps its contract and now means "make a waiting file again"; the UI says "Put back as a waiting file". `Trigger: "rerun"` stays defined and unused; `RerunOf` stays.
