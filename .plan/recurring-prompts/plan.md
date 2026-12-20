# Recurring prompts for NightAgent

**Status** — Implemented, with the changes listed in [Amendments](#amendments) · 18 December 2026 · planned on main at `00e151f`

## Goal

Keep a prompt in its own folder, tell NightAgent when to run it, and see exactly when it will run again. A user can create, inspect and edit the same definition on disk, in the browser or through HTTP. The existing inbox still accepts ordered, one-time work.

**Success looks like this.** Save a Monday review on Friday. On Monday it runs once from an archived copy, leaves both source files in place and links to the result. Edit the text in the browser on Tuesday. The API and shared folder show the edit immediately. The next Monday uses the new text, while the first report and archive still match the original.

```text
  Browser ── HTTP API ──┐
                       ▼
  scheduled/<id>/ ── validate ── calculate next time ── due ──┐
    prompt.md                                               │
    settings.json                                           ▼
    next.js (optional)                                select one run ── archive
                                                            ▲                │
  inbox/*.md ── nightly start or Run now ────────────────────┘                ▼
                                                                     Claude + retries
                                                                            │
                                                                            ▼
                                                                    results + reports
```

### Decisions to review

| Question | Proposed behavior | Consequence |
| --- | --- | --- |
| Where do I edit a job? | One direct child of `share/scheduled/` per prompt. | Copying the folder transfers its definition. Runtime history stays on the original host. |
| What controls its time? | Daily, weekly, five-field cron, fixed elapsed interval or JavaScript. | Each rule works independently of the nightly inbox start. |
| What if the service is busy or down? | Keep the oldest outstanding occurrence per prompt. Combine later missed times into that one run. | A restart never launches a backlog of identical runs. A delayed prompt can run immediately. |
| What runs first? | Keep one active run. Give a due automatic inbox snapshot priority, then serve recurring work in due-time order. | A running prompt can delay the inbox. Its scheduled snapshot is preserved. |
| What state does this require? | Use local, durable state under the existing writer lock. | The offline installation needs no database. PostgreSQL and etcd are options for other deployments. |
| Can a script run commands? | The proposed script runtime only computes a date. It is opt-in and has no shell or host API. | No Node installation is required. Preview and dispatch use identical restrictions. |

**Jump to** [files](#folder-and-settings-contract) · [time rules](#scheduling-rules) · [JavaScript](#javascript-contract) · [dispatch](#dispatch-and-recovery) · [storage](#storage-and-operations) · [API](#http-api) · [UI](#browser-design) · [tests](#test-strategy) · [implementation order](#implementation-plan)

## Scope

This document proposes behavior and future work. It changes no executable, configuration, data, API or screen. Examples use illustrative data. Proposed defaults are called out so they can be changed before implementation.

The first release covers one independent prompt per schedule, all five rule types, preview, enable and disable, automatic discovery, safe editing, run history and recovery. Existing step controls cover manual retry, cancellation and reruns of archived work.

**Out of scope** for this release are multi-prompt chains inside a schedule, a new per-user permissions system, simultaneous NightAgent writers, arbitrary system commands as timers, and a destructive delete button. Operators can retire a definition by disabling it and moving its folder outside the watched root.

## Background and integration

The starting point is NightAgent 0.1.1 (commit `bf20f94`). Keep the offline distribution, local single writer and run recovery described in [Decisions](../../docs/DECISIONS.md).

| Existing behavior | Design implication |
| --- | --- |
| [engine.go](../../engine.go) checks the inbox start minute, writes `.last-schedule`, and calls `start`. An unfinished run causes `start` to refuse the request. | Separate the decision that work is due from admitting it. A recurring run must never consume the inbox start minute. |
| [main.go](../../main.go) opens the engine for both `serve` and standalone `run-now`. | Only `serve` discovers and schedules new recurring work. Opening the engine for a CLI command must not start extra prompts. |
| [prompts.go](../../prompts.go) couples filename matching to front matter. [runner.go](../../runner.go) reads the archived step on each attempt. | Share body and front matter validation. Assign the recurring step its identity explicitly. Preserve the archived input through every retry. |
| [Configuration](../../docs/CONFIG.md) defines local wall times, stop and budget cutoffs, and snapshot modes. | Separate recurrence from the inbox clock. Keep the existing execution limits and the user's inbox removal policy. |
| [server.go](../../server.go) serves the UI and [API](../../docs/API.md), with most handlers under the engine mutex. | Route schedule operations before the broad lock. Never wait for script evaluation, a scan or a slow client while holding it. |
| [web/app.js](../../web/app.js) polls status every 1.5 seconds and uses hash routes. | Keep schedule definitions out of status polling. Live updates must preserve drafts, focus and scroll position. |

## Folder and settings contract

### On disk

```text
share/
├── inbox/
│   └── 1a-release.md                 existing one-time prompt
├── scheduled/
│   ├── monday-review/
│   │   ├── prompt.md
│   │   └── settings.json
│   ├── build-check/
│   │   ├── prompt.md
│   │   └── settings.json
│   └── adaptive-review/
│       ├── prompt.md
│       ├── settings.json
│       └── next.js                   required only for a script rule
├── archive/<run-id>/prompt.md        frozen input for a recurring run
├── results/
│   ├── .schedules/                   private service state
│   └── <run-id>/
│       ├── .state/run.json
│       ├── .state/prompt.md.log
│       └── prompt.md                 final answer
└── responses/<run-id>/prompt.html    when a report is available
```

The existing `folders.share` and absolute-path rules apply. Add the following keys to the global YAML configuration. These are the proposed defaults.

```yaml
folders:
  scheduled: scheduled
recurring:
  enabled: false
  scripts_enabled: false
  scan_interval: 5s
```

* The first switch lets an operator opt into automatic recurring execution on an existing installation. With it off, users can author, inspect and preview definitions. Display **Automatic scheduling off** everywhere a saved job would otherwise look armed. The second switch independently allows evaluation of JavaScript, including preview.
* Start a new installation with an empty directory. Never install enabled example jobs. Resolve the root relative to the share unless absolute. It must be distinct from, and neither inside nor containing, any inbox, archive, results, responses or worktree root. Check resolved paths and directory identities. A path change requires restart.
* Accept the usual environment overrides, for example `NIGHTAGENT_FOLDERS_SCHEDULED` and `NIGHTAGENT_RECURRING_ENABLED`. Expose the global switch and scan period in Settings. Limit `scan_interval` to 1 second through 5 minutes. Allow script permission changes only through the host configuration or environment and restart. Show the effective permission read-only in Settings and reject attempts to change it via the general settings API.
* Only direct, non-hidden child directories are candidates. Use their names as immutable IDs. Allow `^[a-z0-9][a-z0-9-]{0,62}$`, reserving `new` and `preview` for routes. Reject Windows device names such as `con`, `nul`, `com1` and `lpt1`. Invalid names appear in scan diagnostics. Never interpolate one into a route or path.
* Read only the known, case-sensitive filenames as regular files under the selected directory. Reject links, special files and ambiguous case variants. Pin the opened directory and check child identity on open and publication. Ignore hidden staging entries. Report unexpected visible entries and block managed writes so extra user files cannot disappear. Never recurse or execute an extra file.

### A complete example

Save the following as `scheduled/monday-review/prompt.md`.

```markdown
---
repo: /srv/git/payments
timeout: 25m
max_retries: 1
---
Review the last seven days of changes to payment retries.
List regressions with file references and a suggested test for each.
```

Save this beside it as `settings.json`.

```json
{
  "version": 1,
  "name": "Monday review",
  "enabled": true,
  "timezone": "Asia/Jerusalem",
  "schedule": {
    "type": "weekly",
    "days": ["Monday"],
    "at": "09:00"
  }
}
```

| Field | Contract |
| --- | --- |
| `version` | Required integer `1`. Preserve future versions untouched and show a version error. |
| `name` | Required display name of 1–120 Unicode characters after trimming. Reject control characters. Duplicate labels are allowed. Show the ID alongside ambiguous names. |
| `enabled` | Required Boolean. New UI drafts start disabled. Changing it never edits a running snapshot. |
| `timezone` | Required IANA location or `UTC`. Reject empty, `Local`, numeric offsets and abbreviations such as `PST`. The editor copies the service zone into new definitions. Later service-zone edits leave these values intact. |
| `schedule` | Required object matching exactly one variant below. No free-form executable path, runtime cursor, run history or credentials belong here. |

**Input limits.** Treat all three files as UTF-8 text. Allow CRLF in Markdown and source. Preserve their exact bytes on unchanged saves. Accept at most 64 KiB per file. The current runner substitutes the prompt into command arguments, so also check expanded argument sizes against the deployment limits before launch. Report an oversized argument without logging its contents. Reject NULs, invalid UTF-8, whitespace-only bodies, duplicate JSON keys at any depth, null required fields, trailing input, wrong types, unknown keys and fields from another variant. Use bounded reads and check the body after removing front matter. Report errors by filename, field and line where available.

Honor the same `repo`, `workdir`, `model`, `timeout`, `max_retries`, `extra_args` and `skip_report` semantics as inbox prompts. Share the strict YAML decoder. A recurring `prompt.md` needs no numeric prefix, even when `chains.pattern` is customized. Leave inbox parsing and duplicate-step checks untouched.

## Scheduling rules

### One calculator for preview and execution

Given a validated definition and an exclusive reference instant `after`, return the earliest permitted UTC instant **strictly later** than `after`, or a typed error. A script supplies its own next instant. All callers use this contract. Work already registered for an instant becomes due when `now >= next_at`. Saving a new job at exactly 09:00:00 does not retroactively register a 09:00:00 occurrence.

Compare instants in UTC. Use RFC 3339 with an explicit offset on input and `Z` for stored and API instants. Local display fields include their numeric offset. Accept at most millisecond precision for user-supplied instants. Truncate the reference clock to milliseconds, never rounding into a later occurrence. A service clock reading, the nominal due time, the actual start and the completion are distinct values.

Each example below replaces the entire `schedule` object in the preceding settings file. Other top-level fields stay in place.

### Daily

```json
{"type":"daily","at":"09:00"}
```

Run every local calendar day, including weekends. Require two-digit 24-hour `HH:MM` from `00:00` through `23:59`. Seconds are zero. Reject `9:00`, `24:00`, seconds, and strings with timezone suffixes.

### Weekly

```json
{"type":"weekly","days":["Sunday","Tuesday","Thursday"],"at":"17:30"}
```

Use the same clock grammar. Accept one through seven unique English weekday names, Sunday through Saturday, matching the global configuration spelling. The order of selection has no effect. Serialize them in Sunday-first order. Reject an empty list, duplicates and invalid day names. Evaluate the weekday in the schedule's zone even if the UTC date differs.

### Cron

```json
{"type":"cron","expression":"*/15 9-17 * * MON-FRI"}
```

Support the full five-field form `* * * * *`. It means every local minute. The example runs every 15 minutes from 09:00 through 17:45 on weekdays. Split on runs of horizontal whitespace and reject additional lines or a trailing command.

| Position | Field | Accepted values |
| --- | --- | --- |
| 1 | Minute | 0–59 |
| 2 | Hour | 0–23 |
| 3 | Day of month | 1–31 |
| 4 | Month | 1–12 or JAN–DEC |
| 5 | Day of week | 0–7, Sunday as 0 or 7, or SUN–SAT |

* Allow wildcards, comma lists, inclusive ascending ranges, and positive integer steps on a wildcard or range. Names are case-insensitive. Expand a step from the start of its range. Normalize Sunday after expansion and deduplicate matches. Reject an empty list member, descending ranges, zero steps, out-of-range fields and non-integers.
* Minute, hour and month must all match. If both day fields restrict their domains, accept a match in **either**. If one covers its entire domain, use the other. If both are unrestricted, every valid date matches. Thus `0 9 1 * MON` means first of the month or Monday, once when both match.
* Support expressions up to 256 ASCII bytes. The dialect has five fields. Reject six/seven-field variants, `?`, `L`, `W`, `#`, embedded zone directives and macros with actionable field errors. Suggest the daily or interval form for `@daily` or `@every`. Never hand a string to a system crontab or shell.
* Skip invalid dates such as April 31. Search calendar candidates for up to eight years inclusive per result, jumping excluded months and dates. Return `no_occurrence` for an impossible rule like `0 9 31 2 *`. A leap-day rule must find February 29, including across a non-leap century. Enforce the same bound for validation and preview.

### Elapsed interval

```json
{"type":"interval","every":"90m","anchor":"2026-12-18T08:00:00Z"}
```

Require a positive whole number and one unit, `s`, `m`, `h`, `d` or `w`. One day equals 24 elapsed hours and one week equals 168. Accept 1 second through 3,650 days inclusive. Reject zero, signs, fractions, months, mixed units, overflow and missing anchors. Warn on intervals shorter than one minute and show the maximum theoretical starts per day.

The anchor is the first possible occurrence. The UI prefills it with the draft creation instant and allows a future start. If the reference precedes the anchor, return the anchor. Otherwise use `anchor + (floor((after - anchor) / every) + 1) × every` with checked arithmetic. Compute from the fixed anchor on every call. A delayed completion, retry or restart never shifts the grid. A zone change affects display only for intervals.

For the example, an 08:10 UTC activation gives 09:30, 11:00 and 12:30 UTC. A 09:30 run finishing at 10:04 still leaves 11:00 next. If the first run finishes at 11:08, the 11:00 occurrence is waiting. Use Daily for a constant local hour across a clock change.

### Civil time, clock jumps and previews

| Situation | Required behavior |
| --- | --- |
| Spring gap | Follow the existing [wall-clock policy](../../config.go). Shift a nonexistent matching minute to the first valid minute after the gap. New York on 8 March 2026 maps 02:30 to 03:00 EDT, or 07:00 UTC. |
| Fall repetition | Pick only the earlier instant. New York on 1 November 2026 maps 01:30 to 05:30 UTC. A lookup after that instant must skip the second 01:30. |
| Several cron matches collapse | Combine all intended local matches mapping to the same UTC instant. A gap ending at 03:00 yields at most one 03:00 occurrence, even if 03:00 itself matches. |
| Non-hour offset change or missing local date | Resolve actual zone transitions without assuming a 60-minute jump. Skip a date with no valid local minute. |
| Interval or script across DST | Work in absolute instants. Two distinct UTC interval ticks may display the same local time. Include offsets in the preview. |
| Clock moves forward or host sleeps | Reconcile against the saved due instant using the missed-run rule. Never iterate through every elapsed second. |
| Clock moves backward | Retain the persisted cursor. Recheck the wall clock before a claim. Never reissue a committed occurrence just because its local minute returns. |
| Updated timezone data | Preserve the saved next instant for an unchanged definition, then calculate subsequent dates with the installed data. Show the stored next time separately from a fresh hypothetical preview. |

### JavaScript contract

```json
{"type":"script"}
```

Only this variant admits a sibling `next.js`. Require nonempty source. The editor and API manage the source as text in the same save as the definition. Changing away from Script must explicitly warn that the managed script will be removed. Preserve it in the unsaved editor until save succeeds.

**Input.** Provide a fresh JavaScript global named `input` with immutable JSON values. For example, a script scheduled after the service accepts a definition could see the following object.

```json
{
  "after": "2026-12-18T08:00:00.000Z",
  "timezone": "Asia/Jerusalem"
}
```

The runtime exposes `print(string)` and standard deterministic date arithmetic. Use UTC for JavaScript local date operations. A script may use the zone label for its own rules. Supply no prompt text, configuration, results, credentials or ambient environment. Make the runtime clock read `input.after`, disable randomness, and reset globals for every call. For example, a rule that waits 90 minutes normally and 3 hours on Friday can use the following source.

```js
const after = Date.parse(input.after)
const hours = new Date(after).getUTCDay() === 5 ? 3 : 1.5
print(new Date(after + hours * 3600000).toISOString())
```

**Output.** Capture the printed line as the script's stdout. For the input above the entire result is `2026-12-18T11:00:00.000Z`. Accept exactly one RFC 3339 timestamp with `Z` or an explicit offset and an optional final newline. Normalize to UTC. Require a result at least one second after the reference and no more than 3,650 days ahead. Reject missing, extra or oversized output, a non-string, a date without an offset, a non-finite value, a thrown error even after printing, or an out-of-bounds time.

**Execution boundary.** Use a vendored, pure-Go JavaScript interpreter in a disposable child mode of the NightAgent binary. Supply source and input over bounded pipes. Keep runtime output separate from the child protocol. Do not run user code in the browser, in the scheduler process, via a shell or via a configurable binary. Expose no filesystem, process, networking, imports or native bindings beyond the specified input and output. Use a clean environment, no inherited service descriptors and an empty working directory.

| Limit or failure | Proposed behavior |
| --- | --- |
| Resources | Start with a 2-second wall timeout including startup, a 64 MiB enforced memory budget per child, 1 KiB of output and two concurrent evaluations. Bound pending evaluations to 32. Prioritize live calculations over previews. Kill and reap on timeout, cancellation or limit breach. |
| Host cannot enforce limits | Fail closed for scripts and explain the failed capability in `doctor`. Validate the memory enforcement mechanism on the actual Linux service target. Keep all other rules available. |
| Permission off | Never evaluate source. Permit viewing and saving disabled drafts after structural and syntax validation. Reject enabling or previewing with `scripts_disabled`. Existing enabled script jobs become blocked. |
| Preview or save | Preview explicitly runs the draft under the same limits. Enable only after a valid first result. A disabled draft need only pass syntax and structural checks. Cap a preview at five evaluations and stop on the first failure with its occurrence index. |
| Runtime failure | Persist `blocked`, a sanitized error code, location if known and the reference used. Do not guess a date or retry on every tick. Offer **Recalculate** after repair, using a fresh reference. A successful timing edit or explicit recalculation clears this error. A name-only edit leaves it visible. |

Evaluate once at activation and once after each admitted occurrence, using the admission time as `after`. Persist the result before treating it as eligible. When late, a script receives the actual admission time, so it need not enumerate missed dates. A preview feeds each result into the next call and assumes punctual admission. A late run can therefore change future preview dates. A GET, status poll, startup with an intact cursor or repeated scan of unchanged files must never execute a script.

## Dispatch and recovery

### What counts as one run

A **definition** is the editable folder. An **occurrence** is one nominal due instant for that identity. A **run** is the immutable input snapshot and the existing NightAgent execution record. An **attempt** is a Claude invocation within a run. A budget wait, retry, session resume, report regeneration or operator rerun of an existing step never advances a schedule.

Every admitted occurrence creates a fresh run with one step named `prompt.md`, chain `a`, order 1 and the schedule ID as its slug. Use the normal run ID allocator, including collision suffixes for multiple starts within a minute. Reserve IDs against archives, results, responses, pending snapshots and unfinished claims. Reuse the existing worktree, branch protection, attempt, session, log, result, diff and report paths. Never share a Claude session across occurrences.

Add an optional `origin` object to the persisted run and status representation. Existing records without it remain readable and display as inbox work. For a scheduled prompt, freeze the identity, display name, revision and timing evidence at admission. For example, an occurrence that waited for another run could have this origin.

```json
{
  "kind": "recurring",
  "schedule_id": "monday-review",
  "name": "Monday review",
  "revision": "r17",
  "scheduled_for": "2026-12-21T07:00:00Z",
  "admitted_at": "2026-12-21T07:12:00Z",
  "timezone": "Asia/Jerusalem",
  "scheduled_local": "2026-12-21T09:00:00+02:00",
  "summary": "Monday at 09:00",
  "occurrence_id": "monday-review@2026-12-21T07:00:00Z"
}
```

Canonicalize the unique key as `id@scheduled_for` with a UTC timestamp in one consistent format, stripping trailing fractional zeros. A revision change never makes a second run eligible for the same key. Keep a per-ID high-water mark of the nominal instants already consumed. Reuse it across disable, retirement and re-creation. Use a new ID when history should be separate.

Archive the exact Markdown that will run. Save the settings and optional script bytes privately alongside the run state for audit. Never serve these through result or report routes. The frozen front matter travels with the step. Service-wide settings keep their existing per-attempt semantics. An archived prompt that disappears or fails its recorded digest must fail visibly and must never fall back to the live folder.

### Lifecycle and edits

The scheduler records `next_at` as the **oldest unconsumed due instant**, which may be in the past. Use that cursor as the queue. There is no row per missed tick. A running occurrence is represented separately by its run ID and step status.

```text
enabled and valid ── calculate ── scheduled ── clock reaches next_at ── waiting
                            ▲                                             │
                            └── commit one run and advance once ◄── slot available

disabled or removed ── no future dispatch       invalid or failed calculation ── blocked
```

| Event | Cursor and execution contract |
| --- | --- |
| First valid discovery, creation or explicit enable | Calculate strictly after the activation time, floored at the last consumed boundary. Never replay dates before activation. |
| Unchanged scan or process restart | Reuse the durable cursor and any pending work. Process downtime counts as lateness. |
| Name or prompt-only edit | Retain the cursor, including an overdue occurrence. The next unclaimed run sees the new bytes. Warn when overdue. An admitted run keeps the old revision. |
| Rule, script or effective calendar zone changes | Discard unclaimed dates and recalculate from the successful edit time. Changing an interval's display zone alone preserves its anchor and cursor. |
| Disable a definition | Withdraw its pending date and clear its cursor. Leave active and historical runs intact. Re-enable computes a fresh date. |
| Turn off automatic scheduling globally | Stop new claims, withdraw outstanding dates, and persist that the suspension was intentional. Re-enable starts from the new activation time. Ordinary service restart preserves due work. |
| Invalid, incomplete or unreadable definition | Immediately hold admissions for that ID. Never use a stale cached copy. After the scan settles, report the problem and withdraw the cursor. Repair reactivates from the repair time. |
| Entire root temporarily inaccessible | Suspend discovery and admissions, retain cursors, display a service-level warning and retry on the next scan. Never infer mass deletion from a failed listing. |
| Folder disappears from a successful, stable scan | Retire it, withdraw pending work and retain historical links. An external rename is removal plus a new identity. |
| Run failed, canceled, skipped or timed out | Preserve the execution outcome and keep the independently computed next date. A queued report never occupies the execution slot. |
| An edit races with a claim | The per-ID lock determines order. An accepted claim fixes the old input. An earlier completed edit forces a fresh validation before admission. Show the winning revision on the run. |

An intentional global suspension must be observed and persisted by the service. Stopping the process alone is downtime. On startup with the switch off, invalidate any preexisting pending work before exposing the service. A disabled script permission withdraws only script cursors. When permission is restored, calculate from reactivation.

### Arbitration with the inbox

1. Keep the current single-active-run invariant. A paused run, a pending retry or a wait for budget still occupies it. Do not run another prompt concurrently just because `chains.max_parallel_chains` exceeds one. That value governs chains inside a run.
2. Process the automatic inbox start before selecting any recurring work in the same dispatch cycle. If a recurring run occupies the slot, take the usual snapshot at the scheduled minute and durably queue that snapshot. Bind the `.last-schedule` key to its committed snapshot so a restart can find it. Apply `folders.snapshot` only to the inbox, only after durable capture, and retain changed originals. Avoid re-reading tomorrow's inbox when the slot frees.
3. Keep at most one pending automatic inbox snapshot. If another nightly window arrives while it waits, record that the new window was skipped and leave the newer inbox files untouched. If the inbox is empty or invalid, record the outcome and proceed to eligible recurring work. Retain the existing behavior when a prior **inbox** run blocks another inbox window. Do not introduce retrospective inbox starts after downtime.
4. Admit the waiting inbox snapshot first. Preserve its original stop and budget deadlines. If already past stop, persist a finished run with `not_started` steps and a clear reason. Never silently move that snapshot into the following night's window.
5. Otherwise choose the smallest due `(next_at, id)` in ascending UTC and then ASCII order. Check for a scheduled inbox start again immediately before committing. Each successful admission advances that schedule past the admission instant. Repeated fast jobs therefore move behind older waiting jobs.
6. Preserve `POST /api/runs` and `run-now` as immediate inbox requests. Return the existing busy conflict if a run or reserved automatic inbox snapshot owns the slot. Serialize operator retries and reruns under the same admission check. Do not change another job's cursor. Standalone CLI execution must honor durable reservations even when `serve` is down.

**Deadlines.** The global `schedule.days` and `schedule.start` trigger inbox work only. Even `days: []` permits recurring work when its own switch is on. For a recurring run, derive `Stop` and `Cutoff` at actual admission using the service timezone and existing `deadline` function, as for Run now. A time earlier than the current local minute rolls to tomorrow. The same minute closes immediately. Empty values remove that deadline. Surface imminent closure in preview. Already running attempts may finish. No later attempt starts after stop. The budget cutoff applies to budget retries.

**Worked example.** A 15-minute rule has a persisted 09:00 UTC cursor. The service restarts at 09:42 while a recovered run is still active. The list shows **Waiting since 09:00**. At 09:47 the slot frees. Start one occurrence with `scheduled_for=09:00`, record coverage through 09:47 and set `next_at=10:00`. There are no separate 09:15, 09:30 or 09:45 runs. If 10:00 passes while the new run is still working, it becomes the sole waiting occurrence. Display both **Running** and **Waiting**. This is the default overlap and missed-run policy for every rule.

### Claim and crash protocol

Run discovery, hashing, script evaluations and expensive storage work outside the broad engine mutex. Serialize mutations per ID. Use a short engine reservation to arbitrate across inbox, recurring and manual actions. Never acquire a definition lock while holding the engine mutex. Recheck the activation generation, revision, current time, cursor, suspension and reservation before committing. Discard stale calculation results. Always signal the dispatcher after committing or releasing a reservation.

| Order | Durable operation | Recovery if interrupted |
| --- | --- | --- |
| 1 | Revalidate the current definition and read its exact input bytes. Reserve a unique run ID. Stage and sync a private, checksummed input bundle. | With no intent and no committed run, remove only recognized abandoned staging data. Leave the cursor due. |
| 2 | Persist a claim containing occurrence key, run ID, revision, staging reference and admission instant. It owns the slot until resolved. | Resume the same claim and bundle. Block on missing or inconsistent evidence. Never allocate a replacement ID for that occurrence. |
| 3 | Publish the archive and private metadata. Commit the initial queued `run.json` with the same origin before launching any worker. | If the matching run exists, adopt it. If only the archive exists, verify it and finish the same run. An unexpected collision stops that claim and raises an alert. |
| 4 | In the schedule record, set the consumed-through boundary to admission time, commit the run link and `needs_next` with that reference, clear the old cursor and clear the claim. | A matching committed run with a stale cursor repairs the cursor exactly once. A `needs_next` record resumes calculation with the stored reference. |
| 5 | Make the run available to the normal worker dispatcher. Calculate and persist its successor. The admitted run may execute while this happens. | A failed calculation blocks future claims only. A completed calculation survives restart. Execution recovery uses the same archived step and session. |

Resolve pending claims, interrupted folder saves and queued inbox snapshots before ordinary dispatch or CLI admission. Recovery must be idempotent if interrupted again. An uncertain write is grounds to stop affected admissions until reconciled. Never silently reset a corrupt ledger. Persist state using synced temporary files, rename and parent-directory sync. A committed run record remains the authority for whether the occurrence was admitted.

**Guarantee.** A durable occurrence key identifies at most one run record under the single writer. Claude can still repeat an attempt or an external side effect after an interruption, particularly before a session ID is saved. Recommend idempotent instructions for prompts that change external systems.

## Storage and operations

### File ownership and publication

The folder is authoritative for the definition. The service owns scheduling state. Do not write `next_at`, past results, a revision counter or error messages into the user's settings. These writes would look like user edits and could change the schedule on each scan.

| Location | Contents and responsibility |
| --- | --- |
| `scheduled/<id>/` | User-controlled text, also written by the API. Keep the same ID on edits. |
| `scheduled/.transactions/` | Private staging, backup and intent directories on the same filesystem as definitions. Never discover them as prompts. |
| `results/.schedules/<id>.json` | Versioned record with definition revision, timing fingerprint, activation, cursor, consumed-through boundary, outstanding claim or calculation, last run link, sanitized issue and state generation. Keep a tombstone on retirement. |
| `results/.schedules/service.json` | Format version, last observed global switches, suspension generation and durable reference to any queued automatic inbox snapshot. |
| `results/<run-id>/.state/` | Run, frozen schedule metadata, logs and private audit copy. Retain through normal archive and run retention. |

**Discovery.** Start with a full scan once claims and transactions are recovered. Rescan on the configured interval and wake immediately on managed saves. A watcher may expedite discovery but the scan remains authoritative for network shares. Stream directory entries, limit active reads, and keep metadata and the earliest due times in memory. Read full prompt bodies on demand and recheck revision bytes at admission. A stat cache must not hide same-size, same-timestamp edits indefinitely. Rehash every definition at least once per minute or once per scan if scans are further apart. Never overlap full scans.

**External edits.** At the first observed change, stop new claims for that ID. Accept a stable revision after two matching complete reads at least 500 ms apart. Retry changing files on a later scan. Report a stable validation error without blocking healthy siblings. A manual writer can leave two individually valid files from different edits. No scanner can infer the intended pair. Recommend staging a new folder under a hidden name and renaming it into place. For a multi-file replacement use the API, or disable the definition, wait for the disabled state, replace files and enable last.

**Revision.** Use an opaque, quoted strong ETag for the editable definition. Derive it from a version tag and a SHA-256 digest over the ID plus each managed filename, presence, byte length and exact contents in a fixed order. Distinguish missing from empty. Keep the computation independent of runtime state. For rules, separately fingerprint normalized scheduling fields, script bytes and the zone when it affects calculation. Formatting an unchanged JSON rule must not reset its due time.

**Managed save protocol**

1. Enforce request bounds, decode and validate the full candidate. Compute any required first date with a captured reference. Do expensive work outside the engine mutex. Reject a failed validation without disturbing the previous definition.
2. Under the per-ID lock, re-read the live bytes, verify the precondition and recheck permission, revision and activation generation. A late result for an earlier generation cannot overwrite a more recent edit. If evaluation was slow enough to make a new date due before publication, recompute against a fresh reference or return a retryable conflict.
3. Stage the complete replacement in a private sibling directory. Sync all files and the directory. Persist an intent with old and new revisions, the intended cursor transition and unique staging and backup names. Create with a no-replace publish operation. For edits, move the old directory to its reserved backup and rename the staged directory into place. Sync each affected parent. Readers and dispatchers honor the intent and lock through the entire exchange.
4. Verify the actual displaced and published revisions before committing. If an independent writer changed either, preserve both copies, block dispatch and report a repair conflict. Never silently overwrite or delete unfamiliar material. Commit the matching scheduler state, clear the intent, then remove only verified service-owned temporary data. Acknowledge success after both definition and cursor are durable.
5. On restart, verify the intent against the directories and state. Finish an already published new revision, restore the old directory if publication never happened, or quarantine ambiguous data for inspection. Repeating recovery must produce the same outcome. Separate filesystems require local staging on each side and reconciliation across them.

A managed reader sees a complete old or new definition. External readers can observe a brief missing path during directory replacement. They should retry. Require filesystem support for the existing advisory writer lock, synchronized writes and rename. Verify actual shared-mount behavior during installation. Prevent different results directories from managing the same scheduled root concurrently with a second exclusive root lock, acquired after the results lock.

### Choosing a state backend

Use the existing single-service deployment and local JSON files for the first implementation. Keep the state operations narrow enough to substitute one backend later. Operations are load, enumerate due records, compare generation and update, reserve occurrence, commit run link, record successor or failure, and recover outstanding reservations.

| Backend | How it would decide and claim due work | Operational boundary |
| --- | --- | --- |
| **Local files, recommended** | One writer, one atomic state record per ID, an in-memory ordered queue rebuilt at startup, and the claim protocol above. | No new service or network dependency. Appropriate for the shipped offline VM. |
| PostgreSQL | Index enabled records by `(next_at, id)`. In a transaction, lock the eligible record, compare revision and generation, and insert a unique `(schedule_id, scheduled_for)` reservation with its run ID. Commit before any external work. | Retain the file publication and recovery protocol. Reconcile incomplete reservations after reconnect. Store connection secrets outside definitions. |
| etcd | Keep a versioned record per ID, derive the ordered queue from a consistent listing and subsequent changes, and use a conditional transaction checking the record revision and absent occurrence key. | Keep the occurrence key durable beyond a lease. Rebuild after missed changes. Preserve the same one-writer rule for files, sessions and runs. |

Use exactly one authoritative timing store. Never switch to a second store during an outage. A shared database alone cannot coordinate local Claude sessions, filesystem snapshots and worktrees across machines. A migration would stop admissions, drain or recover claims, copy cursors and high-water marks, compare them by ID, switch once and verify the next occurrences before reopening. No database provisioning is part of this plan.

### Health, scale and release behavior

* **Inspection.** Extend `validate` to report all stable per-file errors by ID and return nonzero for invalid definitions. Syntax-check scripts without evaluating them. Extend `doctor` to check roots, writable staging, permissions, lock support without disturbing a live service, timezone availability and script capability. Use a built-in harmless capability check, never user source.
* **Diagnostics.** Expose counts by state, scheduler switches, last good scan, oldest waiting age, next due instant, last persistence error code and script capacity. Log decisions using ID, occurrence, revision, run ID, lateness and reason. Keep prompt bodies, script text, output, YAML arguments, environment values and tokens out of list responses, ordinary logs and diagnostics.
* **Failure isolation.** Invalid input blocks only that ID. A scheduler root outage suspends schedule mutations and claims, while ordinary inbox work can continue. Advertise the degraded subsystem in status. Preserve the existing `/healthz` failure for unsafe run persistence. A shared run-state fault stops all new launches. Late or canceled workers must not write through a newer generation.
* **Scale.** Keep at most one queue entry per ID, one global run reservation and bounded script work. Avoid scanning folders in the 250 ms engine loop. Wake at the next known deadline, on edits and on slot release. Target admission within two seconds of due time on an idle healthy VM for already indexed jobs. Treat discovery latency separately. Flag sustained lateness in the UI.
* **Run growth.** A one-minute rule can generate 1,440 runs per day. Keep list and history responses bounded. Add an optional recent-run limit to the browser's status request and paged access to older runs before using high frequencies. Preserve the existing unfiltered HTTP contract. Keep active runs directly reachable. Do not silently delete archived inputs, branches or reports. Show disk availability and document capacity planning and backup procedures.
* **Rollout.** Ship vendored dependencies and licenses, with no live downloads. Install with both switches off. Validate files, preview schedules, enable scheduling, and observe the first run. Enable JavaScript separately after verifying resource controls. Back up definitions, scheduler state, archives and results together while quiescent.
* **Rollback.** Disable future claims, let admitted work finish, resolve staged inbox snapshots and stop the service. Restore a compatible configuration before downgrading because unknown YAML keys can fail validation. Preserve the ledger and archives. Starting an older binary with unfinished recurring runs risks losing origin metadata. Re-enable on the new version only after reconciliation.

## HTTP API

### Resources and conventions

Prefix every route with `server.base_path`. The examples assume the default empty base path. Reuse existing HTTP Basic Auth when configured, same-origin protections, `Cache-Control: no-store`, and `Content-Type: application/json` for every mutation, including actions with an empty object. For browser requests reject a mismatched Origin and cross-site fetches. Do not enable cross-origin access. Keep the service on a trusted network and require operator access controls before exposing management routes. A schedule author can cause recurring Claude work with the service account's privileges.

Decode each ID once as one path segment, then validate it before file access. Enforce the existing 8 MiB HTTP envelope and the smaller per-file limits. Require one strict JSON object. Reject unknown and duplicate properties. Validate the decoded UTF-8 text and the size of the settings that will be stored. Never accept a path, alternate script name, host command or client-supplied execution state.

| Method and path | Input | Success |
| --- | --- | --- |
| `GET /api/schedules` | Optional `q`, `state`, `type`, `limit`, `cursor` | `200` summaries and capabilities. Include invalid definitions with valid IDs. |
| `POST /api/schedules` | Complete definition including an unused ID | `201` definition, `Location` with base path, and strong `ETag`. Never overwrite. |
| `GET /api/schedules/{id}` | None | `200` editable definition and `ETag`. Excludes live data so another run cannot invalidate a draft. |
| `PUT /api/schedules/{id}` | Complete definition with matching ID and `If-Match` | `200` saved definition and its `ETag`. Replace only an existing definition. An identical request with the current tag is a no-op. |
| `GET /api/schedules/{id}/status` | None | `200` one live summary, including the current revision, active work and last error. |
| `GET /api/schedules/{id}/runs` | Optional `limit`, `cursor` | `200` newest first, linked by immutable ID. Allow a retired ID with retained runs. |
| `POST /api/schedules/preview` | Timing fields, optional source, reference and count | `200` future instants, local representations and warnings. No persistent changes or Claude launch. |
| `POST /api/schedules/{id}/recalculate` | `{}` and current `If-Match` | `200` live summary. Only for an enabled schedule blocked by a calculation failure. Revalidate with server time and leave run history intact. |

For list and history, default to 50 items and accept 1–200. Return an opaque `next_cursor` or `null`. Sort the list by ascending `next_at` with nulls last, then ID. Sort history by descending `scheduled_for`, then descending run ID. Bind cursors to the query and ordering. Reject invalid cursors with `400`. On a stale list snapshot return `409 list_changed` and let the client restart the list. Use case-insensitive substring search over name and ID. Apply the state and rule filters together. Allow `state=problem` to combine invalid and blocked rows. Return an empty array for no matches.

### Create, read and edit

A caller sends this complete body to `POST /api/schedules`. `prompt` is the entire Markdown file, including optional front matter. The optional `script` string maps to `next.js` and is required exactly for Script.

```json
{
  "id": "monday-review",
  "prompt": "Review payment retries and list missing tests.\n",
  "settings": {
    "version": 1,
    "name": "Monday review",
    "enabled": true,
    "timezone": "Asia/Jerusalem",
    "schedule": {"type":"weekly","days":["Monday"],"at":"09:00"}
  }
}
```

The response body and subsequent `GET /api/schedules/monday-review` have that same shape. Illustrative headers are `Location: /api/schedules/monday-review` and `ETag: "r17"`. Tags in examples are abbreviated. Clients must echo the complete quoted header value verbatim.

To edit, read the latest definition and tag, then send `PUT /api/schedules/monday-review` with `If-Match: "r17"` and the complete replacement. This example moves the job to 09:30 and changes its instructions.

```json
{
  "id": "monday-review",
  "prompt": "Review payment retries. Include a proposed regression test for each risk.\n",
  "settings": {
    "version": 1,
    "name": "Monday review",
    "enabled": true,
    "timezone": "Asia/Jerusalem",
    "schedule": {"type":"weekly","days":["Monday"],"at":"09:30"}
  }
}
```

On success, replace the local copy and tag with the response, then fetch live status. To disable, follow the same GET and PUT sequence changing only `settings.enabled` to `false`. There is no implicit partial update. A stale tab cannot undo an edit by toggling a switch. On a lost response, GET by ID and compare the stored definition with the submitted one before retrying. Never create a second ID automatically.

**Repair.** For a safely readable but malformed folder, return a tagged `200` detail containing `id`, `prompt`, `script` when present, `settings` or null, `raw_settings` when parsing failed, and `issues`. Use null for a missing required file. A complete corrected PUT uses the tag over the broken revision and omits diagnostic fields. Refuse managed replacement of unsafe, oversized, unreadable or future-version data. Return a safe diagnostic and direct the operator to the folder. Never echo arbitrary binary content.

### Live status and history

The following is a list response before the example edit. The item alone is the response from the status route. `revision` holds the opaque tag value without HTTP quotes.

```json
{
  "server_time": "2026-12-18T08:00:00Z",
  "capabilities": {
    "enabled": true,
    "scripts_enabled": false,
    "service_timezone": "Asia/Jerusalem",
    "scan_interval": "5s",
    "last_scan_at": "2026-12-18T07:59:58Z",
    "scan_issues": [],
    "issue": null
  },
  "items": [
    {
      "id": "monday-review",
      "name": "Monday review",
      "revision": "r17",
      "enabled": true,
      "timezone": "Asia/Jerusalem",
      "type": "weekly",
      "summary": "Monday at 09:00",
      "state": "scheduled",
      "next_at": "2026-12-21T07:00:00Z",
      "active_run": null,
      "last_run": null,
      "issue": null
    }
  ],
  "next_cursor": null
}
```

| State | Meaning and action |
| --- | --- |
| `invalid` | Definition cannot be parsed or validated. Show the field issue. Unknown display fields may be null. Use the ID as fallback. |
| `disabled` | The saved definition is off. No due time. Offer Enable. |
| `suspended` | Global switch off or storage temporarily unavailable. Show the cause. Retain the date only for a temporary outage. |
| `blocked` | Calculation, permission or recoverable state fault. Explain repair. Only eligible calculation failures offer Recalculate. |
| `calculating` | A new valid date is being computed. Do not infer a date in the client. |
| `waiting` | The date is due and admission has not happened. Show `next_at` as waiting since and link to the occupying run when applicable. |
| `scheduled` | A future date is registered. Show the absolute date, zone and remaining time. |

Use the first applicable state in that table. Set `next_at` to null unless a cursor is retained. Additionally, `active_run` and `last_run` are independent nullable references with `id`, `step`, `revision`, `status`, `scheduled_for` and `started`. `last_run` means the most recently finished run. An active step may keep running after disable. For a waiting job include `blocking_run_id` when another run holds the slot. Use the same issue shape as the errors below. Include up to 50 scan diagnostics in `scan_issues`, each with a sanitized entry name and issue, for problems such as unsafe IDs. Never embed a prompt, source file or full run transcript in a summary.

A history entry provides the run links without loading the current definition.

```json
{
  "items": [
    {
      "id": "2026-12-21_0912",
      "step": "prompt.md",
      "revision": "r17",
      "scheduled_for": "2026-12-21T07:00:00Z",
      "timezone": "Asia/Jerusalem",
      "scheduled_local": "2026-12-21T09:00:00+02:00",
      "summary": "Monday at 09:00",
      "started": "2026-12-21T07:12:00Z",
      "finished": "2026-12-21T07:16:00Z",
      "status": "done",
      "attempts": 1,
      "report": "ready"
    }
  ],
  "next_cursor": null
}
```

Reuse the existing step, log stream, report and result routes. The `next` field of `GET /api/status` remains the inbox clock. Add a compact `recurring` object with `enabled`, `next_at`, `waiting_count`, `problem_count`, `pending_inbox_at` and `issue`. Preserve existing clients' fields and meanings. Use null for unavailable dates on new resources.

The UI requests `GET /api/status?limit=20` on its existing refresh cycle. Include any active run even when it started before the latest 20. For older results, support `GET /api/runs?limit=50&cursor=…` with `items` and `next_cursor`, sorted by descending start time then run ID. Support `GET /api/runs/{run}` to open any retained run directly. Reuse the existing run representation, base path and authentication. Absent IDs return 404. These reads leave the existing POST actions unchanged.

### Preview and validation

Send this body to `POST /api/schedules/preview`. Omit `after` to use server time. `count` defaults to five and must be between one and five inclusive. Include `script` exactly when the rule requires it. Accept no prompt or ID. This operation answers a timing question, so it can be used before the body is written.

```json
{
  "timezone": "Asia/Jerusalem",
  "schedule": {"type":"weekly","days":["Monday"],"at":"09:00"},
  "after": "2026-12-18T08:00:00Z",
  "count": 2
}
```

```json
{
  "after": "2026-12-18T08:00:00Z",
  "timezone": "Asia/Jerusalem",
  "occurrences": [
    {"at":"2026-12-21T07:00:00Z","local":"2026-12-21T09:00:00+02:00"},
    {"at":"2026-12-28T07:00:00Z","local":"2026-12-28T09:00:00+02:00"}
  ],
  "warnings": []
}
```

Return warnings as objects with `code`, `message` and optional one-based `index`. Warn about DST shifts or collapsed matches, stop or budget boundaries at a candidate minute, high frequency, disabled automatic scheduling and the assumption of punctual admission for scripts. Preview performs no file writes and never reserves a slot or advances a cursor. Saving independently validates the submitted revision at the current service time.

### Error contract

Retain the existing string `error` and add a stable `code`, optional `fields` and a retry hint on schedule endpoints. Field keys use the request's dotted property paths. Script diagnostics can include a line and column without exposing source. Example for HTTP 422 follows.

```json
{
  "error": "Choose at least one weekday.",
  "code": "invalid_schedule",
  "fields": {"settings.schedule.days":"Choose at least one weekday."},
  "retryable": false
}
```

| HTTP | Error or cause | Client response |
| --- | --- | --- |
| 400 | `invalid_request`, malformed JSON, duplicate key, unexpected field, invalid ID, invalid query or malformed tag | Point to the invalid input. Reject weak, wildcard or multiple edit tags. |
| 401 / 403 | Existing authentication challenge, cross-site request or `scripts_disabled` | Respect the existing Basic Auth challenge, which may be plain text. Explain restricted actions. |
| 404 / 405 | `not_found` or `method_not_allowed` | Keep unsaved work on removal. Return allowed methods where applicable. |
| 409 | `id_exists`, `id_mismatch`, `list_changed`, `unsafe_definition`, `unsupported_version`, `not_blocked` or `revision_in_transition` | Resolve the named conflict. Do not overwrite automatically. |
| 412 / 428 | `revision_changed` or missing `If-Match` | Fetch the current definition and compare with the draft. |
| 413 / 415 | `too_large` or wrong media type | Name the applicable size or format limit. |
| 422 | `invalid_prompt`, `invalid_schedule`, `no_occurrence`, `script_syntax`, `script_timeout`, `script_limit` or `script_output` | Display field errors and retain all inputs. Preview field paths omit the `settings.` prefix. |
| 429 | `preview_busy` | Respect `Retry-After`. Keep the last successful preview visibly marked as stale. |
| 500 / 503 | Internal error, `storage_unavailable`, `state_unavailable` or `runtime_unavailable` | Suppress sensitive details. Re-fetch after recovery to resolve uncertain writes. |

## Browser design

### Navigation and information hierarchy

Add **Schedules** between **Prompts** and **Responses** in the existing sidebar and mobile navigation. Keep **Prompts** dedicated to one-time chains. Give each page a link to the other with a short explanation of which folder it edits. All screens use the embedded fonts, existing dark panels, focus treatment and amber primary action. Use the existing clock icon for Schedules. Reserve monospace for IDs, file content, cron expressions and exact timestamps.

| Route | Main user task | Data |
| --- | --- | --- |
| `#schedules` | See what runs next, find a problem, start a new schedule | List and capabilities |
| `#schedules/new` | Write the prompt, select the rule and preview it | Capabilities, preview, POST |
| `#schedules/{id}` | Inspect the definition, next due time, active run and history | Definition, status, runs |
| `#schedules/{id}/edit` | Change content or timing without losing another editor's work | Definition and tag, status, preview, PUT |
| `#run/{run}` and `#step/{run}/{step}` | Follow output, cancel or retry the admitted work | Existing run, step, SSE and report routes |

### List

Illustrative desktop view with service time in Jerusalem on Friday 18 December 2026 at 10:00.

```text
Schedules                                                     [+ New schedule]
Recurring prompts in scheduled/                            All times in job zone

[Search by name or ID             ]   [All states ▾]   [All rule types ▾]

Prompt                 Rule                     Next due              Last run
────────────────────────────────────────────────────────────────────────────────
Build check            Every 15 minutes         Waiting since 09:45   Done 09:33
build-check            UTC+02:00                View blocking run        [Edit]

Monday review          Mon 09:00                21 Dec 09:00          No runs yet
monday-review          Asia/Jerusalem           In 2 days 23 hours      [Edit]

Adaptive review        JavaScript               Blocked               Done 17 Dec
adaptive-review        UTC                      Script timed out        [Fix]
────────────────────────────────────────────────────────────────────────────────
3 schedules
```

* Put waiting jobs at the top of the timed rows. Keep the name linked to details and the Edit action directly accessible. Group the state reason and recovery action with the relevant row. Show active work alongside the next date. Color supports the words **Waiting**, **Running**, **Disabled** and **Blocked**.
* Show **Automatic scheduling is off. Saved prompts will wait until you enable it in Settings.** with a link when appropriate. Replace it with a storage warning and last successful scan time when the list is stale. Include a link to filter problems. Invalid folder names and unsafe entries appear in a separate diagnostics section with safe, escaped names.
* Distinguish first use (**No scheduled prompts yet** with New schedule and the folder pattern), filtered empty (**No matches** with Clear filters), initial loading, disconnected with last known data, and a failed first request with Retry. Keep filters and position when returning from details. Load another page only on request.

### Create and edit

Use a dedicated full page. The editor takes the wider column and the timing panel takes the right column. Preview stays beside the rule it explains. A single action row covers all files.

```text
Schedules / New schedule
New schedule                                                [Cancel] [Create]

Name             [Monday review           ]     Repeat       [Weekly        ▾]
Folder ID        [monday-review           ]     Days         [Sun] [Mon✓] [Tue]
scheduled/monday-review/                                     [Wed] [Thu] [Fri] [Sat]
                                                Local time   [09:00]
prompt.md                     [Text] [Preview]   Timezone     [Asia/Jerusalem ▾]
┌─────────────────────────────────────────┐
│ Review payment retries and list         │     Next five occurrences
│ missing tests.                          │     Mon 21 Dec  09:00  UTC+02:00
│                                         │     Mon 28 Dec  09:00  UTC+02:00
│                                         │     Mon 04 Jan  09:00  UTC+02:00
│                                         │     Mon 11 Jan  09:00  UTC+02:00
└─────────────────────────────────────────┘     Mon 18 Jan  09:00  UTC+02:00
[ ] Enable automatic runs after saving          [View settings.json]
```

1. **Identify.** Suggest an ID from the name until the user changes it. Show the full relative path immediately. On edit make the ID read-only. Do not silently invent suffixes or silently strip unsupported characters from a manually entered ID.
2. **Write.** Offer the existing Markdown editor, an escaped preview, guidance for YAML overrides, a byte indicator and inline front matter errors. Keep the whole file editable. Show the derived repo, model and timeout when present. Never render raw HTML or fetch assets mentioned in a prompt.
3. **Choose a rule.** Default new drafts to Daily at the configured inbox start time in the service timezone, with the enable checkbox clear. Preserve unsaved values per rule while switching modes. Submit only the selected variant. Expose a read-only, formatted `settings.json` view generated from the current form.
4. **Check times.** For built-in rules, debounce valid changes by 300 ms, cancel obsolete requests and ignore any late response for an older draft. For script source require an explicit **Preview next five** click. Mark old results stale after a timing edit. Show each date, weekday, local time, UTC offset and precise UTC on demand. Show an explanation when the browser zone differs. An upcoming occurrence means a due time, never a guaranteed start time.
5. **Commit.** Show **Create schedule** or **Save changes** with a visible enabled state. For an overdue job, explain whether save changes the pending prompt or discards the old date. Warn before switching away from Script or discarding a dirty draft. Disable repeated submits while saving. Route to detail after success, announce the result and show the actual persisted due time. Never silently arm a new draft.

| Mode | Controls and feedback |
| --- | --- |
| Daily | Labeled local time and timezone selector. Explain that weekends are included. |
| Weekly | Multi-select weekday checkboxes and one local time. Require at least one day. Describe the selected weekdays in text. |
| Cron | Five-field monospace input with field headings, valid ranges, a selectable example and a per-field error. Explain the day-of-month and weekday OR rule when both restrict. |
| Interval | Whole-number value, unit picker and anchor with explicit offset or UTC. Show the first occurrence and a 24-hour-day hint. Reject ambiguous local anchors until an offset is selected. |
| JavaScript | `next.js` text area, input contract, insert-example action, explicit preview button, line errors and resource limits. No browser evaluation. Explain the host switch when disabled. Permit review and disabled draft storage. |

### Detail, run history and live feedback

```text
Schedules / Monday review                                   [Edit] [Disable]
monday-review · Weekly on Monday at 09:00 · Asia/Jerusalem

Next due      Mon 28 Dec 2026, 09:00 UTC+02:00              [Preview dates]
Last result   Done · 4 min · started 12 min late            [Open report]

[Prompt]  [Settings]  [History]
Due                         Started       Outcome       Links
21 Dec 09:00 UTC+02:00      09:12         Done          Run · Log · Report
14 Dec 09:00 UTC+02:00      09:00         Failed        Run · Log
```

* Put an active run link above history, with status, nominal time, actual start, delay and any budget wait. Show the revision used, with **Earlier version** when it differs. The Prompt and Settings views show the current definition. Include a read-only Script tab when applicable. History identifies the timetable and offset at the time of each run, even after timezone edits.
* **Disable** says "Future runs will stop. The active run will continue." If work is waiting, add "The waiting occurrence will be removed." Execute a conditional PUT after confirmation. Offer **Enable** with its next-date preview. Keep **Pause run**, **Resume run**, **Cancel step**, **Retry** and **Rerun** on their existing run and step pages. Those actions affect the archived work.
* **Fix** opens the editor at the first invalid field. For broken JSON, present escaped raw text, a parse message, and an explicit action to convert valid JSON back to form fields. When a host repair is needed, show the filename, safe reason and Refresh. Never offer a save that would discard an unknown version.
* **Tonight** distinguishes **Next inbox** from **Next scheduled prompt**. Indicate queued inbox work and its capture time. Keep the existing Run now action explicitly labeled for the inbox. Add an origin link on Tonight, Runs, step details and Responses. If a definition was retired, show its saved label and keep history and reports accessible.
* Refresh only visible list or status data at most once per five seconds, and after a successful edit. Pause polling while hidden. Reuse the existing connection indicator. Cancel obsolete route requests. Never replace form inputs or execute preview as a side effect of polling. If the definition tag changed, display a review banner. If status and detail disagree, fetch a consistent pair before enabling destructive choices.

### Conflicts, mobile and accessibility

| Condition | Expected behavior |
| --- | --- |
| Stale save, HTTP 412 | Say "This schedule changed while you were editing." Keep the draft. Compare baseline, current and draft by field, with line diffs for Markdown and JavaScript. **Reload saved version** asks before discarding. **Apply selected changes** rebases onto the current tag and requires an explicit new save. |
| Removed while editing | Retain the draft in memory and offer **Create as new** with an unused ID and the enable checkbox cleared. Never silently recreate the old folder. |
| Network failure | Keep the dirty form and original tag. Show the last confirmed save and a retry action. After an uncertain write, fetch the current definition before resubmitting. Never persist sensitive drafts in browser storage. |
| Validation error | Show a linked error summary, place text beside each field, focus the first failing control and announce the error. Keep the user's time, zone, body and script selections. |
| Keyboard and assistive technology | Use real links, buttons, fieldsets, labeled inputs, checkboxes, table headers and visible focus. Keep route focus and back-navigation predictable. Use polite status announcements for saves, never for a ticking countdown. |
| Narrow screens | At 850 px and below, stack editor and timing panel. At 620 px and below, use labeled list rows, wrap the weekday controls, keep actions reachable at 320 px and give touch targets at least 44 px. Let only code panes and the existing mobile navigation scroll horizontally. |

Example of one mobile list item, read top to bottom.

```text
Monday review                 [Edit]
monday-review
Monday at 09:00 · Asia/Jerusalem
Next   21 Dec 09:00 UTC+02:00
Last   No runs yet
                      [View details]
```

## Test strategy

### Baseline and commands

Use [the Makefile](../../Makefile), the existing fake Claude and vLLM binaries, and the embedded UI. The local 0.1.1 build logs record a passing Go suite in 10.587 seconds and a browser workflow with 16 desktop and phone screenshots and no external requests. Those are historical results for the existing product. All cases below are proposed tests for the implementer.

Run the first command at each integration point. The focused command isolates current regressions plus future tests named `TestRecurring…`. Check the verbose output for the new test names because an empty test selection can pass.

```sh
make test
make test TESTARGS="-run 'TestRecurring|TestPromptValidation|TestScheduleDSTAndMidnight|TestFullNight|TestCrashRecovery|TestStopAfter|TestWorktrees|TestHTTPWorkflow|TestLiveLogSSE'"
```

For a race-enabled development machine, run the following after building the fixtures. Run browser tests with local Playwright Core and Chromium. On Linux, run the offline release check with the verified toolchain archives already present.

```sh
make fixtures
GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go test -mod=vendor -race -count=1 ./...
make e2e
make offline-check
```

### Deterministic acceptance matrix

Use a controllable clock, explicit zones, temporary shares, injected storage and crash boundaries, and the existing test doubles. Advance time directly for scheduler tests. Exercise the real isolated script runtime separately from a stubbed calculator. **Planned** means the row defines a required future test, with its layer and observable assertion. No proposed feature tests have been run.

| ID | Case | Expected observation | Status |
| --- | --- | --- | --- |
| F1 | Empty root, disabled switch, one folder and many folders | Zero accidental starts. Enabling discovers each valid ID once. A missing child never blocks valid siblings. | Planned · integration |
| F2 | Nested folder, hidden staging, links, reserved names, mixed case, traversal, unrelated files | Only safe direct children run. No outside read or overwrite. Unsupported files survive a failed save. | Planned · filesystem |
| F3 | Empty prompt, whitespace after front matter, bad YAML, invalid UTF-8, nulls, unknown or duplicate keys and future version | Precise issues, no launch, future data remains intact. Corrected input activates once. | Planned · unit and API |
| F4 | Size limits at maximum and one byte over, emoji, CRLF, custom inbox regex | Exact byte bounds and unchanged archived text. Custom matching still applies to inbox only. | Planned · unit |
| F5 | Partial copy, same-size edit, save while scanning, root disappears and returns | Hold changed IDs. Keep known state during outage. Stable repairs reappear without restarting. | Planned · integration |
| T1 | 00:00, 23:59, exact activation minute, invalid 24:00, weekly singleton, all days, empty and repeated days | Strictly future valid result, correct local weekday across UTC midnight, field errors for invalid inputs. | Planned · unit |
| T2 | Five wildcards, lists, ranges, step, aliases for Sunday, names, OR day rule, Feb 29, impossible Feb 31 | Sorted distinct matches. Impossible dates return bounded failure. Six fields and zero steps are rejected. | Planned · unit |
| T3 | DST gap and fold examples above, half-hour transition, skipped local date, cron collision | Exact UTC vectors match the policy. No duplicate occurrence when two local labels resolve to one instant. | Planned · unit |
| T4 | Interval 1s and 3650d, zero, negative, fractional, overflow, future anchor, exact boundary, leap day, decades offline | Accept both inclusive bounds. No drift or linear catch-up. Next instant remains on the anchor grid. | Planned · unit and property |
| T5 | Random valid rules, successive previews, simulated on-time admission | Results strictly increase, match the rule and agree with dispatch. Compare bounded cron windows to an independent minute-by-minute oracle. | Planned · property |
| J1 | Friday example, explicit offset, missing newline, blank or extra lines, invalid timestamp, past and equal date | Example yields 11:00 UTC. Accept one correct line with or without final newline. Reject all ambiguous results. | Planned · runtime |
| J2 | Syntax error, thrown error, loop, memory pressure, excessive output, missing host isolation | Bound termination and cleanup. Only that script is blocked. Other schedules and HTTP remain responsive. | Planned · runtime |
| J3 | Permission off, status polling, same input twice, preview canceled, stale computation after edit | No unapproved execution, no leaked state, deterministic result, no cursor mutation from preview or stale work. | Planned · integration |
| D1 | Two IDs due together, active budget wait, paused run and 09:47 recovery example | Stable ordering, one active run, one waiting date per job and one coalesced launch. No starvation of older work. | Planned · engine |
| D2 | Inbox and recurrence at 17:00, busy recurring job, new files after capture, restart, expired deadline | Original inbox bytes run first or become visibly `not_started`. Later inbox files survive. Manual conflict stays explicit. | Planned · engine |
| D3 | All snapshot modes, non-default folder paths, same-minute run collisions, repo worktree and skipped report | Scheduled inputs remain. Independent run IDs, worktrees and outputs. Inbox removal follows its own mode. | Planned · integration |
| D4 | Disable, re-enable, change timing while waiting, prompt edit while active, folder retirement and recreation | Transition table holds. Old run and logs stay intact. Retained consumed boundary prevents duplicate keys. | Planned · engine |
| D5 | Failed attempt, lost session, resumed budget wait, report retry, manual rerun and cancel | Correct attempt or session history within one occurrence. Schedule advances only on the initial admission. | Planned · integration |
| D6 | Kill before and after each claim, directory swap, sync, state write and inbox marker. Restart twice | One consistent definition and at most one run per key. Staged claims recover deterministically. No successful response for an uncommitted save. | Planned · fault injection |
| D7 | Disk full, denied write, broken ledger, lock held, wrong archive digest, clock rollback, jump forward | Unsafe admissions stop visibly. No duplicate starts or silent cursor reset. Recovery preserves unaffected definitions. | Planned · fault injection |
| A1 | Create via API, read from disk, edit via UI, refresh via API and restart | All surfaces agree on bytes, identity and timing. Automatic advancement leaves the definition tag unchanged. | Planned · end to end |
| A2 | Two clients read the same tag, concurrent PUTs, duplicate POST, lost response and out-of-band edit | One winner, explicit 412 or 409 for the other, no torn pair, safe retry by comparison. Missing tag returns 428. | Planned · HTTP and race |
| A3 | Configured base path, valid and invalid auth, cross-site request, wrong content type, path escapes, unknown fields | Same access policy as the app. No source leakage in summaries, diagnostics, errors or result routes. | Planned · HTTP |
| A4 | Invalid folder repair, pagination while order changes, future version, retired history | Editable broken input is recoverable. Stale list resets. Unknown versions are protected. Old links work. | Planned · HTTP |
| U1 | Create, inspect, edit and toggle each type on desktop and phone | Files, previews and run history match the selected rule. Active work stays visible after disable. No external requests. | Planned · browser |
| U2 | Keyboard-only navigation, 320 px width, zoom, long names, invalid script, unsaved navigation, 412, disconnection and slow preview | Focus stays useful, text wraps, errors are announced, draft survives and outdated dates never replace newer results. | Planned · browser and manual |
| O1 | 1,000 small definitions, 10,000 retained runs, many simultaneous deadlines and preview saturation | Measure scan time, memory, admission delay and API latency separately. No per-tick full rescan, unbounded queue or unbounded browser payload. | Planned · load |
| O2 | Offline install and rebuild on both Linux targets, old YAML, no Node, no database and scripts off | Existing workflows pass with defaults. Enabling built-in rules works offline. Run a controlled JS preview where limits are supported. | Planned · release |

**Coverage target.** Exercise every schedule variant, transition-table row, caller of the shared calculator, publication boundary, recovery boundary and API error class. Include one passing and one rejected definition per mode. Assert disk contents, run counts and timing as well as HTTP codes. Use race checks for the shared engine and editor paths. Check mobile behavior and keyboard order directly. Third-party interpreter internals and alternate database adapters are outside the first release's coverage. Exercise the interpreter boundary through NightAgent.

## Implementation plan

### File map

These are proposed edits for the future implementer. Follow the current single Go package and embedded web assets. Each row assigns responsibility once. Keep the phases sequential where they depend on an earlier contract. The shared engine and server entry points belong to the foundation, which delegates new behavior to separate files.

| Paths | Phase | Responsibility and change |
| --- | --- | --- |
| `config.go`, `nightagent.example.yaml` | 1 | Configuration defaults, validation, path resolution, environment behavior and restart policy. |
| `prompts.go`, `runner.go` | 1 | Extract shared Markdown parsing, preserve inbox naming, verify and load archived recurring inputs. |
| `engine.go`, `main.go`, `server.go` | 1 | Separate service and CLI modes, factor snapshot and admission hooks, extend run metadata, wire routes, settings guards, status and testable clock. Keep hooks inert until their implementations are ready. |
| `recurring.go`, `recurring_test.go` | 1 | New definition, rule variants, origin, state and error types, storage and calculator contracts, test clock, fixture builders and compatibility tests. |
| `go.mod`, `go.sum`, `vendor/`, `LICENSES/` | 1 | Verify interpreter and cron dependency choices against Go support, vendoring, offline builds, both target architectures and licenses. |
| `recurring_time.go`, `recurring_time_test.go` | 2 | Validation, calendar and interval logic, cron adapter, preview and clock tests. |
| `recurring_script.go`, `recurring_script_test.go` | 2 | Restricted child, protocol, limits, diagnostics and script cases. |
| `recurring_files.go`, `recurring_files_test.go` | 3 | Discovery, safe paths, revision comparison, folder publishing, interrupted-save recovery. |
| `recurring_state.go`, `recurring_state_test.go` | 3 | Durable cursors, reservations, state generations, high-water marks, inbox reservation and fault injection. |
| `recurring_dispatch.go`, `recurring_dispatch_test.go`, `nightagent_test.go` | 4 | Wakeups, admission arbitration, inbox contention, recovery, snapshot isolation and old-run regression tests. |
| `recurring_api.go`, `recurring_api_test.go` | 5 | Definition, status, history and preview handlers, preconditions, recent-run reads and API tests. |
| `web/index.html`, `web/app.js`, `web/style.css` | 6 | Navigation, hash routes, editor, lists, detail, live status, conflict handling, conditional request headers and responsive styling. |
| `scripts/e2e.cjs`, `docs/screenshots/` | 6 | Browser scenarios with the existing fake services, screenshots and offline checks. |
| `diagnostics.go`, `recurring_checks.go`, `testdata/offline-check.sh` | 7 | Health reporting, validation and doctor extensions, release smoke cases. |
| `README.md`, `docs/README.md`, `docs/CONFIG.md`, `docs/API.md`, `docs/OPERATIONS.md`, `docs/DECISIONS.md`, `examples/scheduled/`, `CHANGELOG.md` | 7 | User guides, decisions, disabled sample folders, deployment and rollback notes, release entry. |

### Delivery sequence

| Phase | Build in this order | Exit evidence |
| --- | --- | --- |
| 1. Preserve the inbox | Freeze the file and timing contracts. Capture one existing inbox run and an old recovery fixture. Separate shared run construction from inbox scanning. Prove dependency and isolation feasibility early. | Existing `make test` passes. Old records load. With the switches off, a CLI inbox run does not discover a recurring prompt. |
| 2. Calculate dates | Make the pure built-in calculator and preview share the same input. Verify the script child under enforced limits. | T1–T5 and J1–J3 pass with exact epoch assertions. An invalid schedule cannot hang another request. |
| 3. Publish and persist | Implement the scanner and managed writer against temporary shares, then the cursor and claim store. Inject interruption before every durable boundary. | F1–F5 and the store portions of D6–D7 pass. Restart can reconcile without launching Claude. |
| 4. Dispatch one real occurrence | Use the normal fake-Claude runner with a one-minute schedule. Add contention, delayed inbox capture, retries and restart. | D1–D7 pass, including the exact 09:47 example. Archive, report and logs link to the same origin. |
| 5. Serve the contract | Expose the API behind existing middleware and reuse the same validation and file publisher. | A1–A4 pass at the HTTP and filesystem layers. Validate the documented requests and error statuses. |
| 6. Deliver the UI | Build list, detail and create/edit from these endpoints. Exercise the full editing loop with two tabs. | `make e2e` covers A1 and U1–U2 at both viewport sizes, with manual checks for focus and narrow widths. |
| 7. Verify release behavior | Complete operational checks, examples, guides and release packaging. Run the load scenario and a restore drill. | Full test, race, browser and offline checks pass. Record O1 measurements, O2 results and any host limitations. |

### Risks and decisions to verify

| Risk | How to resolve it before release |
| --- | --- |
| A shared mount behaves differently from a local disk | Run the two-writer and interrupted-save cases on the actual VM mount. Require a compatible location for managed writes. |
| The current offline targets cannot enforce the proposed script budget | Prototype the chosen interpreter and resource controller in phase 1. Measure startup and peak memory on both architectures. Keep JavaScript disabled where isolation fails and surface the exact missing capability. |
| A high-frequency prompt keeps the only run slot busy | Show waiting age and high-frequency warnings. Verify deterministic fairness and inbox precedence under sustained load. Use the results to decide whether to increase the minimum interval before release. |
| Long-lived installations accumulate large run histories | Benchmark startup recovery and bounded status reads against O1. Document disk usage and preserve history during upgrades. Make any automatic retention policy a separate explicit product decision. |
| Manual editors bypass the cooperative write protocol | Recheck content at admission, retain conflicting revisions and document the disable-edit-enable workflow. |

## Definition of done

The future feature is ready when an operator can carry out this walkthrough on a clean offline installation and on an upgrade with existing runs.

1. Leave recurring execution off and prove an existing inbox chain still runs and reports as before.
2. Create one valid folder directly on disk, one through the API and one through the UI. Inspect each from the other two surfaces. Preview the four built-in modes. Verify host isolation, enable script permission, restart and preview the Friday script example.
3. Enable scheduling, advance across two occurrences and verify distinct run IDs, immutable inputs and unchanged source files. Edit between runs and compare the archived revisions.
4. Force a collision with the inbox, a missed interval, a script failure and a service restart during a claim. See one run per admitted key, a recoverable issue for the script and no missing inbox snapshot.
5. Save a stale draft from a second browser, resolve the conflict, disable future execution while a run is active and verify that the active result remains accessible.
6. Complete the acceptance matrix, verify the offline package and confirm that health, backups and rollback preserve existing user work.

## Amendments

18 December 2026 — Initial proposal. All behavior above remains prospective.

19 December 2026 — Implemented. The text above is the plan as it was written. The feature differs from it in these ways, and [Decisions](../../docs/DECISIONS.md) has the reasons:

* A date that arrives while the same schedule is still running is skipped. The plan combined such dates into one late run.
* An inbox snapshot taken during a recurring run is an ordinary unfinished run that is next in line. There is no separate queue.
* The cron parser is our own, because common libraries treat skipped and repeated local times differently from the rule above.
* JavaScript schedules run as `node next.js` instead of in an embedded interpreter. The last line that a script prints is the date, `process.env.AFTER` replaces `input.after`, and local times use the schedule's zone. A script has limits on time, memory and output, but it can use files and the network as the service account. The release includes Node for Linux, and the installer copies it when the host has none.
* The schedule page shows its prompt, files and runs on one page, not in tabs.
* `nightagent schedule` lists, adds, enables and disables schedules from a terminal. The plan had no command.
