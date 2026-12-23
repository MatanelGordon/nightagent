# Plan: sources

**Status:** approved (2026-12-23), rebuilt on ../scheduling/plan.md; build after scheduling and prompt-files

## Binding decisions of 2026-12-23 (they override any older text in this plan and in the sibling plan)

Both plans share these. The reasons are in `../answers.md` (X1–X4).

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
  6. Amended 2026-12-23: `feat/sources` is built after `feat/scheduling` and `feat/prompt-files` have merged, on top of them (steps 2–3 above hold for history only). Where this plan says "from H1's head", read "from `main` once those two have merged".
- **X4. Contradictions resolved.**
  1. A gone, disabled or read-only source is not redirected silently. `enqueuePrompt` returns `errSourceGone` (409 `source_gone`), and the UI offers "Put back in the inbox" of the default source instead.
  2. History takes the base name and order from `step.sourceFile()`, never from `Name`. Run again copies `File`.
  3. A claim or ledger entry names one object: for a folder its name, size, mtime and digest; for S3 its name, ETag and Last-Modified. A removal retry deletes only that object, otherwise only the claim. So a re-enqueued identical prompt is never deleted unrun.
  4. `run.Token` is in the first `run.json`. p1-core adds `e.startToken` and one line in `writeRun`; p2-engine sets it around `createRun`. No signatures change.
  5. `queuePublish` is called outside `queueReport`'s `SkipReport` test.
  6. Downgrade notes go in `docs/OPERATIONS.md`, not `docs/MIGRATION.md`.
**Created:** 2026-12-22   **Base branch:** `main` after `feat/scheduling` and `feat/prompt-files` have merged (earlier: `1513fe5`, pull requests #5–#9, plus D11 `feat/machine-wide`).
**Delivery:** one pull request, `feat/sources`, holding the whole feature (the owner prefers fewer pull requests, each a whole feature; the history plan does the same). Five work packages build it on that branch; three of them run at the same time. See [Phases](#phases).
**Review for the owner:** [review.md](review.md)
**Sibling plan:** `../history/` (history, rerun and re-enqueue). The seam between the two is fixed in [Contracts](#contracts-fixed-names-and-signatures).

## Goal

Today NightAgent takes prompts from one folder, `folders.inbox` inside the share, and writes answers and reports into `results/` and `responses/` beside it. After this plan it reads waiting files from any number of **sources**: shared folders and S3-compatible buckets (MinIO, AWS S3, R2, …), each with an id, a priority, an enabled switch and a `schedule_by_name` switch. A source is a **library of waiting files**, as the scheduling plan defines them: a file in a source only waits until it is scheduled on the Waiting tab or with `POST /api/queue` (which takes `source`), and scheduling copies its bytes into the queue. Nothing is collected by priority and nothing is limited per night. A source with `schedule_by_name` on is also read at each start, by name, as the inbox is today; only those sources are claimed and cleared. Each step's answer, report and step files go back to the source the prompt came from. Today's configuration keeps working unchanged as the source `default`, which takes its `schedule_by_name` from `folders.schedule_by_name`.

**Success signal**
- A waiting file of a bucket source, scheduled with `POST /api/queue {source, file}`, is read outside `e.mu`, copied byte for byte into a queue entry, runs once, and its outputs appear under that source's `outputs` at the paths in [Outputs](#outputs-and-publishing); editing or deleting the file afterwards changes nothing. A night with three sources (the share, a second folder with `schedule_by_name`, a bucket in a real MinIO) runs each by-name prompt exactly once and every scheduled entry once, and goes on when one source is down. Shown by `TestSourcesNight` (fake S3) and `testdata/s3/e2e.sh` (MinIO, in the Codespace).
- Two NightAgents on one bucket with `schedule_by_name`, started in the same second, run each by-name prompt once: `TestS3TwoInstances` (p2-s3, two source values claiming the same entries), `TestSourcesNightTwoInstances` (p3, two engines on the fake) and `e2e.sh` against MinIO (p3).
- A configuration without `sources:` behaves as before, with one deliberate change (Q1: a taken prompt that could not be removed from the inbox is not run again). After p1-core the whole existing suite passes unchanged and a default-only `run.json` is unchanged (`source` is omitted for the default source). Later packages change existing tests only in the `registeredEvents` lines of `events_test.go` and in the `prompt.kept` cases that Q1 changes, and each package's report names them.
- `GET /api/sources` lists the sources with secrets masked; adding, changing, testing and removing a source works through the API without a restart.
- `go.mod`, `go.sum` and `vendor/` are unchanged: no new module, binary at most 1 MiB larger.

## Out of scope

- Any UI in today's `web/*.js`. The Svelte rewrite builds the Sources screens from [UI requirements](#ui-requirements-for-the-svelte-plan); the Svelte plan absorbs that section.
- What happens to a prompt after its run exists: the archive, its retention, the history list, rerun and re-enqueue (the history plan). This plan only provides `enqueuePrompt`.
- Recurring prompts in a source: `folders.scheduled` stays local (Q5).
- Serving outputs from S3: the local `results/` and `responses/` stay the original; the UI never proxies a bucket.
- Deleting published outputs in a source (Q7). Bucket lifecycle rules do that.
- S3 multipart upload (files over 5 GiB), SSE-C, presigned URLs, IMDS or instance roles, ambient `AWS_*` variables, HTTP proxies, and buckets that need redirects.
- Other kinds (SFTP, WebDAV, Git). The registry makes them possible later.
- A source that is down at the start being retried later the same night (Q2, default no).
- Automatic collection of prompts by priority, a per-start `max_prompts` and alternation between sources of equal priority: the scheduling design approved on 2026-12-23 makes a source a library of waiting files, so they are gone.

## Background

Code read at `main` `2a21543` (the Go files are identical to `a6d8764` except `server.go` and `webassets.go`, which gained the favicon) and checked again at `1513fe5`, which adds PR #9 (`harnessenv.go`, `runner_attempt.go`); no seam used here moved:

- **Scheduling comes first.** Lines below describe `main` before `../scheduling/plan.md`, which rewrites `snapshotInbox` (queue entries first, then the by-name files of every source that schedules by name; `schedule_by_name` is `folders.schedule_by_name` for the inbox) and keeps `trigger`, `createRun` and `writeRun`. This plan extends step 2 of that body to the sources that schedule by name.
- **The prompt lifecycle.** `dispatchInbox` (`engine_start.go:303`) fires once in the nightly minute, under `e.mu` (the loop holds it around `dispatch`, `engine.go:278`), and calls `trigger("schedule")`, which calls `snapshotInbox` (`engine_start.go:120`). That scans `folders.inbox` with `scanPrompts` (`prompts.go:95`), refuses the whole start if one prompt has an issue (`invalid_prompt`), calls `createRun` → `writeRun`, which copies each prompt's bytes into `archive/<run>/<name>` through a temporary folder and a rename, then writes `results/<run>/.state/run.json` (the commit point). In `move` mode `clearInbox` removes each original that is still byte-equal; a changed, unreadable or unremovable one stays and is logged as `prompt.kept` ("so it runs again next time"). `POST /api/runs` and `nightagent run-now` call the same `trigger` (`server.go:226`, `service.go:166`), also under `e.mu`.
- **Run order.** `advance` (`engine_dispatch.go:74`) walks `r.Steps` in order and launches the first open step of each chain while fewer than `chains.max_parallel_chains` chains are active. So the order of chains in `r.Steps` is the start order. `scanPrompts` sorts by chain, then step number.
- **Names become paths.** A step's `Name` is the archive file, `results/<run>/<stem>.md`, `.diff`, `responses/<run>/<stem>.html`, the step log `.state/<Name>.log`, the URL segment and `NIGHTAGENT_STEP`. It must be a `safeName` (`config.go:408`). `outputName` strips the last extension (`engine_control.go:180`).
- **Outputs.** The answer is written by `saveAnswer` (`runner_complete.go:111`), the report by `makeReport` (`report_make.go:120`, links `../../results/<run>/<stem>.md`), the overview by `updateIndex`. PR #9 gives the harness `NIGHTAGENT_RUN_ID`, `NIGHTAGENT_STEP` and `NIGHTAGENT_RESULTS_DIR=results/<run>/<stem>` (`harnessenv.go`); `remote/nightagent-ssh` copies the remote step folder back there and refuses a results folder that does not end in `<run>/${step%.*}`.
- **Config.** `config` is section → key → scalar (`config.go:22`); `merge` refuses unknown keys; `effective` applies `NIGHTAGENT_<SECTION>_<KEY>` (`envNames`, `config.go:148`); `validate` errors start with the setting's name. Only `saveSettings` writes the file (`server_settings.go:54`), as `yaml.Marshal(stored)`, mode 0600. Secrets: `secretSettings` masked as `••••••••` in the API, hidden in `settings.changed`, and fed to the log scrubber by `settingSecrets` (`scrub_sources.go:14`). The scrubber already hides AWS key ids and `aws_secret_access_key=` forms (`scrub.go:127`).
- **Events.** Every record is a registered event (`events.go`); tests require a case, a use in non-test code and a generated entry in `docs/EVENTS.md` for each (`eventscomplete_test.go`, `make event-docs`). Areas are a fixed list, `eventAreas`. `TestEventRegistry` (`events_test.go`) compares every event with one line of the constant `registeredEvents` and requires exactly 71 events, 7 of them folding.
- **Prior decisions honoured** (`docs/DECISIONS.md`): `move` removes originals only after the run commits and keeps a changed one; `run.json` is the commit point; the single-writer lock on `results/`; one run works at a time; a direct HTTP client with no ambient proxy and no redirects (the vLLM client); a second lock protects a shared folder (scheduled); our own small code over a large dependency (logger, cron parser, goja removed); a token must not reach a different gateway (installer). `.adr/` does not exist; the repo records decisions in `docs/DECISIONS.md`.
- **D11** (`../svelte-ui/plan.md` on `feat/svelte-ui`): no repository per prompt, no worktrees, `repo:` front matter gone, the prompts-at-once limit (still the key `chains.max_parallel_chains`, shown as "Prompts at once") and `{branch}` only in the prompt. This plan is written against post-D11 code; line numbers above are pre-D11 and the workers find the same functions by name.
- **Constraints:** `go 1.21` in `go.mod` and "You need Go 1.21 or later" in `README.md:285`; releases are built with Go 1.26.11 (`scripts/go-toolchains.sha256`); `CGO_ENABLED=0`, `-mod=vendor`, `GOPROXY=off` (`Makefile`); the only module is `go.yaml.in/yaml/v4` (`vendor/` is 404 KB).
- **Test baseline:** `make test` passes on `main`; the Go suite takes about 100 s. CI's required check "Unit tests" runs `make test` and `make test-race TESTS="TestEventLog TestStepLog"` (`.github/workflows/tests.yml`), 10-minute limit.

## Approach

Six seams, chosen so that phase 2 has three workers on disjoint files:

1. **A source is an interface with a registry of kinds** (`source.go`). The engine talks only to the interface; a kind registers itself from its own file. Folder and S3 are two kinds. A test-only `memory` kind with fault injection lets the engine and API work be built and tested before the S3 kind exists.
2. **Local folders stay the original.** Every run still archives into `archive/<run>/` and writes into `results/` and `responses/`, exactly as today; the UI, the SSH wrapper and the reports keep their paths. A source gets a **published copy** of its steps' outputs after each step ends and after each report. This keeps PR #9 working with no change and keeps the S3 code out of the runner.
3. **One run per start; its order is the queue's.** Scheduling decides the order of chains in `r.Steps` (queue chains first, then by-name chains), and by-name sources add their chains after the inbox's, in the file's source order. Source `priority` orders the Waiting tab's source list and nothing else. Rejected: one run per source, because only one run works at a time and the prompts-at-once slots would sit idle.
4. **Claims are per prompt, live in the source, and exist only for sources that schedule by name.** Scheduling a waiting file copies its bytes and leaves it where it is, so it needs no claim. Folder: an advisory lock on the inbox for the start plus a local ledger of taken prompts. S3: a claim object written with `If-None-Match: *`, which AWS (since 2024-08, AWS What's New and the S3 user guide), MinIO (since 2023-02, per MinIO's own blog; p2-s3 verifies it live) and R2 (its S3 API docs) document as atomic create-if-absent; the claim also marks a prompt as taken until its removal succeeds, so two nights never take it twice.
5. **`trigger` keeps its contract but lets go of `e.mu` while it waits for a remote source that schedules by name.** Listing a bucket can take seconds, and the engine lock guards every API call and every step completion. Every caller of `trigger`, and every test, holds `e.mu` and expects the run back synchronously (`startTest`, `triggered`, `recurring_dispatch_test.go`), so the call stays synchronous: it reserves the start under the lock, releases the lock while it collects from the by-name sources in parallel, each within its timeout, takes it back to create the run, and clears after. With only folder sources, or none that schedules by name, it keeps the lock throughout, as today. Rejected: an asynchronous nightly start in a goroutine, which breaks the tests that check the inbox right after `dispatchInbox`.
6. **Scheduling a waiting file reads it outside `e.mu`.** `POST /api/queue` with `source` calls `source.Read` within the source's timeout before it takes the lock for the queue's commit; `GET /api/queue/waiting?source=` lists through `source.List`. A remote source that is down answers 503 `source_unavailable` and the queue is untouched.

Library: **a small S3 client of our own on the standard library** (SigV4, six operations, conditional headers). Evidence in [S3 client](#s3-client-and-the-library-decision).

## Architecture

### Data flow

```
POST /api/queue {source, file}  (no e.mu while it reads; scheduling plan's commit after)
  └─ source.Read within the source's timeout → queue entry (bytes copied, source and file recorded)

trigger (caller holds e.mu: nightly dispatchInbox, POST /api/runs, run-now)
  └─ slot free? not collecting? → token, committed tokens, snapshot of the sources that schedule by name, e.collecting
  └─ e.mu released only if one of them is remote; one goroutine per such source, each with its timeout:
       Begin (lock / sweep old claims) → List → skip Held → Read each → checkPrompts
       → skip what the queue holds (queueHolds) → Claim → (lost chain: release it)
  └─ e.mu held again: queue entries, then by-name chains (default first, then the file's order)
       → scheduling's snapshotInbox steps 3–6 → createRun (archive + run.json, token recorded)
  └─ Finish(committed) per source (again without e.mu for a remote source) → remove taken prompts, drop claims
step ends / report ready → step.Publish = queued → dispatchPublish → source.Publish (copy)
```

### Contracts (fixed names and signatures)

These are phase 1's. Phase 2 and the history plan consume them and do not change them; a change is an amendment to this plan.

**The seam with the history plan** (both exact):

```go
// prompts.go: the prompt struct gains two fields.
type prompt struct {
	// … existing fields …
	Source string `json:"source,omitempty"` // the source id; "" for the default source (the share's inbox)
	File   string `json:"file,omitempty"`   // the file name inside that source; "" when it equals Name (always for the default source)
}

// prompt_enqueue.go. The history plan's H1 may create this file first with an
// inbox-only body and the same two errors; p1-core then replaces the body.
var errPositionTaken = errors.New("another prompt has this step number in its chain")
var errSourceGone = errors.New("this source is no longer configured")

// enqueuePrompt puts raw, unchanged, into the inbox of source sourceID, for
// its next start. "" and "default" both mean the default source. When the
// source no longer exists, is disabled or is read-only, the prompt goes to the
// default source instead and source.redirected is recorded; errSourceGone
// (wrapped) only when the default source is disabled too. It never replaces a
// prompt. Errors: errors.Is(err, fs.ErrExist) when the name is taken;
// errors.Is(err, errPositionTaken) when another waiting prompt has the same
// chain and number; errors.As(err, &wrongInput{}) for a name that is not a
// safeName or does not match chains.pattern; anything else is a storage
// failure. It does not validate the content and records no prompt.* event
// (the caller does). It returns once the file is durable (fsync, or S3's 200).
// It does not take e.mu, so the caller may hold it; with a remote target the
// engine then waits up to that source's timeout (30 s by default).
func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte) error
```

This keeps the history plan's proposed contract (receiver, errors, "the caller holds `e.mu`") and adds only the fallback to the default source that the brief asks for. The fallback is recorded as `source.redirected` (info, area `source`; fields `source`, the id asked for, `file`, and `why`: `gone`, `disabled` or `read_only`), defined in `events_sources.go`; `prompt.enqueued` and `prompt.enqueue_failed` stay the history plan's. The folder kind writes a temporary `.nightagent-enqueue-*.tmp` in the inbox (mode 0640, as `atomic` does), fsyncs it and links it to the name without replacing (`os.Link`, `EEXIST` → `fs.ErrExist`), so a start listing the inbox at the same moment sees the whole file or nothing; it needs no inbox lock. On a share without hard links (`os.Link` fails with another error), it checks the name with `Lstat` and renames, a small window that `docs/SOURCES.md` names. In the API and config the default source is `default`; in `prompt`, `step` and `run.json` it is `""`, as on every run from before sources.

`writeRun` keeps archiving each prompt's original bytes as today, as `archive/<run>/<step name>`, and copies `Source` and `File` into the step. That two-field copy in the step literal is p1-core's only edit in `writeRun`; it changes neither `writeRun`'s nor `createRun`'s signature (the history plan's H1 adds `by`). History calls `enqueuePrompt(step.Source, step.sourceFile(), raw)`, where:

```go
// engine.go: step and run gain fields.
type step struct {
	// … existing fields …
	Source  string        `json:"source,omitempty"`  // "" for the default source, recurring runs and runs from before sources
	File    string        `json:"file,omitempty"`    // name in the source; "" means the same as Name
	Publish *publishState `json:"publish,omitempty"` // nil when the source keeps no copy (the default source)
}
type run struct {
	// … existing fields …
	Token string `json:"token,omitempty"` // the start's token; S3 claims name it
}
type publishState struct {
	State string    `json:"state"`           // queued, publishing, done, skipped
	Next  time.Time `json:"next"`            // when a queued copy may start
	Tries int       `json:"tries"`
	Error string    `json:"error,omitempty"` // the last failure
	At    time.Time `json:"at"`              // when it was last done
}
func (p *step) sourceFile() string // File, or Name when File is ""
var errPromptGone = errors.New("the prompt is no longer in the inbox")

// source.go. queuePublish is called under e.mu by queueReport (engine_control.go)
// and by launchReport's success branch (report_make.go); p1-core adds both calls.
// It sets p.Publish to {State: "queued", Next: now} when p's source is not the
// default source and its outputs field is not empty, and does nothing otherwise,
// so it changes nothing until p2-engine's dispatchPublish starts the copies.
func (e *engine) queuePublish(p *step)
```

**Prompt files** (`../prompt-files/plan.md`): each kind also implements its `promptFilesStore`: a folder kind as `inboxFiles` does for its inbox; S3 lists `<prefix><inbox><stem>.files/` without a delimiter, bounded by `files.max_count` + 1, reads each object into the staging folder, refuses keys with `..` or empty segments, writes the folder's objects before the prompt on Put back, and deletes them with the prompt in a by-name `move`. `GET /api/sources/{id}/prompts` items gain `has_files`. A prompt scheduled from a source takes its `<stem>.files` folder with it (`readWaiting` also returns the walked files). A folder that is not a prompt's `<stem>.files` is never read or removed.

**The source interface** (`source.go`):

```go
// source is one place prompts come from and outputs go back to. A value is
// built from one version of the settings and never changes. No method takes
// e.mu. A folder kind may be called with e.mu held. A Remote kind is called
// without it by trigger, publishing and the sources API; only enqueuePrompt
// may call one while its caller holds e.mu, bounded by the source's timeout.
type source interface {
	Config() sourceConfig
	// List names the prompt files of the inbox, sorted by name. Held marks one
	// that a run has taken and that waits to be removed.
	List(ctx context.Context) ([]sourceEntry, error)
	// Read returns an entry's bytes and the entry as read now, with Version
	// and Digest of those bytes. errPromptGone when it vanished. Called without
	// e.mu, by a start and by scheduling a waiting file.
	Read(ctx context.Context, e sourceEntry) ([]byte, sourceEntry, error)
	// Begin starts one start's use of the source and tidies what earlier starts left.
	Begin(ctx context.Context, start sourceStart) (sourceLease, error)
	// Claim takes entries for the start. lost are those another NightAgent took first.
	Claim(ctx context.Context, l sourceLease, entries []sourceEntry) (lost []sourceEntry, err error)
	// Finish ends the lease. committed: the run exists, so in move mode each
	// taken prompt is removed if unchanged; otherwise the claims are given back.
	// It returns what it could not remove or give back.
	Finish(ctx context.Context, l sourceLease, committed bool, taken []sourceEntry) []sourceLeft
	// Put writes a prompt into the inbox. replace false refuses any existing
	// file with an error wrapping fs.ErrExist (S3: If-None-Match: *).
	Put(ctx context.Context, name string, raw []byte, replace bool) error
	// Remove deletes a prompt from the inbox; errPromptGone when it was not there.
	Remove(ctx context.Context, name string) error
	// Publish copies a step's outputs to the source; a no-op without outputs.
	Publish(ctx context.Context, out outputSet) error
	// Check tests reach and permissions. It writes only a probe it removes.
	Check(ctx context.Context) sourceHealth
}

type sourceEntry struct {
	Name    string    // file name in the inbox, a safeName
	Version string    // folder: size and modification time in ns; s3: the ETag without quotes
	Digest  string    // sha256 of the bytes, set by Read
	Size    int64
	Changed time.Time
	Held    bool      // taken by a run (this NightAgent or another) and not yet removed
}
type sourceStart struct {
	Token     string          // new for each start, 16 random bytes in hex
	Instance  string          // this NightAgent, from results/.instance
	Committed map[string]bool // tokens of the runs this NightAgent has
	Trigger   string          // schedule or manual
}
type sourceLease struct {
	Start sourceStart
	state any // the kind's own, such as the folder lock
}
type sourceLeft struct {
	Name string
	Why  string // changed, not_removed, unreadable, unreachable, claim_kept
	Err  error
}
type outputSet struct {
	Run, Step string       // run ID and local step name
	Files     []outputFile // regular files that exist now
	Folder    string       // "results/<run>/<stem>/": remote files below it that are not in Files are removed
}
type outputFile struct {
	Rel  string // path below the outputs root, with "/", such as results/<run>/<stem>.md
	Path string // local absolute path
}
type sourceHealth struct {
	OK       bool          `json:"ok"`
	Checks   []sourceCheck `json:"checks"`
	Warnings []string      `json:"warnings,omitempty"`
}
type sourceCheck struct {
	Name      string `json:"name"` // reach, list, read, write, conditional_write, outputs
	OK        bool   `json:"ok"`
	Detail    string `json:"detail,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
}

// The registry. Each kind registers itself from an init function in its own file.
type sourceKind struct {
	Name, Label string        // "folder", "Shared folder"; "s3", "S3-compatible storage"
	Remote      bool          // its I/O waits for the network, so trigger releases e.mu around it (s3, memory: true)
	Fields      []sourceField // the kind's own settings, in the order a card shows them
	Check       func(c sourceConfig, s *settings) error           // static validation, no I/O
	Open        func(c sourceConfig, env sourceEnv) (source, error) // may read files such as a CA, no network
}
type sourceField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Help     string   `json:"help"`
	Type     string   `json:"type"` // text, number, bool, choice, duration, path, url
	Choices  []string `json:"choices,omitempty"`
	Default  any      `json:"default"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
}
type sourceEnv struct {
	Settings *settings
	StateDir string // results/.sources/<id>, for the kind's own files
}
func registerSourceKind(k sourceKind)
func sourceKindNamed(name string) (sourceKind, bool)

const defaultSourceID = "default"

// source_waiting.go (p1-core, hooks in queue_api.go). Both resolve "" and "default"
// to the inbox, never hold e.mu, and bound the call by the source's timeout.
// Errors: errSourceGone, errSourceUnavailable, errPromptGone.
func (e *engine) waitingFiles(ctx context.Context, sourceID string) ([]waitingFile, error)   // GET /api/queue/waiting?source=
func (e *engine) readWaiting(ctx context.Context, sourceID, file string) ([]byte, sourceEntry, error) // POST /api/queue with file
// folderInbox is the inbox folder of a folder-kind source, for the reorder
// handler that only folders support. ok is false for other kinds.
func folderInbox(c sourceConfig, s *settings) (dir string, ok bool)

type sourceConfig struct {
	ID, Kind, Name string
	Enabled        bool
	Priority       int           // 0..100; orders the Waiting tab's source list and nothing else; default 50
	ScheduleByName bool          // read at each start, by name; default false; `default` takes folders.schedule_by_name
	Snapshot       string        // move, keep or copy; "" uses folders.snapshot
	ReadOnly       bool          // NightAgent never changes this inbox
	Timeout        time.Duration // for one start's work with this source; default 30s, 5s..5m
	Fields         map[string]any // the kind's settings by sourceField.Key, typed
}

// What the Sources page shows besides the settings. p2-engine writes it under
// e.mu; p2-api reads it under e.mu. Kept in memory only.
type sourceState struct {
	LastStart    *sourceStartResult `json:"last_start,omitempty"`
	Publishing   int                `json:"publishing"`
	PublishError string             `json:"publish_error,omitempty"`
	PublishAt    time.Time          `json:"publish_error_at,omitempty"`
}
type sourceStartResult struct {
	At      time.Time `json:"at"`
	Trigger string    `json:"trigger"`
	Taken   int       `json:"taken"`
	Held    int       `json:"held"` // prompts another NightAgent holds
	Skipped string    `json:"skipped,omitempty"` // a reason of source.skipped
	Error   string    `json:"error,omitempty"`
}
```

**Engine and settings additions** (phase 1):

```go
// engine: e.sources atomic.Pointer[sourceSet]; e.sourceStates map[string]sourceState (under e.mu)
type sourceSet struct {
	list []source          // default first, then the file's order
	byID map[string]source
}
func (e *engine) currentSources() *sourceSet
func (e *engine) reopenSources(s *settings) error // after a settings or sources save
// settings
//   sources       []sourceConfig    effective, env applied, default first
//   storedSources []map[string]any  as in the file, for saving
//   sourceEnv     map[string]string "lab-minio.secret_access_key" → variable name
func (s *settings) sourceList() []sourceConfig
func (s *settings) sourceNamed(id string) (sourceConfig, bool)
func effectiveWith(path string, stored config, sources []map[string]any) (*settings, error) // effective(path, c) == effectiveWith(path, c, nil)
func writeSettingsFile(path string, stored config, sources []map[string]any) error          // writes sources: only when non-empty
const maskedSecret = "••••••••"
```

### Config shape

A top-level list in `nightagent.yaml`, outside the section → key map, so `/api/settings` and today's Settings page do not see it:

```yaml
sources:
  - id: default            # the share's inbox; always there, cannot be removed
    priority: 40           # only name, enabled, priority and timeout apply to it; schedule_by_name is folders.schedule_by_name
  - id: team-share
    kind: folder
    name: Team share
    priority: 70
    schedule_by_name: true       # also read at each start, by name; default false
    path: /mnt/team/nightagent   # inbox and outputs are relative to it
    inbox: inbox
    outputs: outputs             # '' publishes nothing
  - id: lab-minio
    kind: s3
    name: Lab MinIO
    priority: 60
    endpoint: https://minio.lab.internal:9000
    region: us-east-1
    bucket: nightagent
    addressing: auto             # auto, path or virtual
    prefix: team-a/              # root of inbox/, outputs/ and .nightagent/
    inbox: inbox/
    outputs: outputs/
    access_key_id: nightagent
    secret_access_key: '…'       # better: NIGHTAGENT_SOURCE_LAB_MINIO_SECRET_ACCESS_KEY
    ca_file: /etc/nightagent/minio-ca.pem
    refresh_interval: 1m
```

- **Common keys:** `id` (`^[a-z][a-z0-9-]{0,31}$`, unique; `default` is the share), `kind`, `name`, `enabled` (true), `priority` (0..100, 50; orders the Waiting tab's list), `schedule_by_name` (false; an error on `default`, which uses `folders.schedule_by_name`), `snapshot` (`move`, `keep`, `copy` or empty; it applies to by-name prompts and to entries scheduled from a by-name source), `read_only` (false; implies keep), `timeout` (30s, 5s..5m).
- **Folder keys:** `path` (required except for `default`; absolute or relative to the config's folder), `inbox` (`inbox`), `outputs` (`outputs`, `''` for none). Inbox and outputs must not overlap each other, another source's, or any NightAgent folder (`results`, `responses`, `archive`, `scheduled`, `logs`), checked as `checkScheduledFolder` does. A missing folder is never created (a share that is not mounted must not fill the local disk); `Check` reports it.
- **S3 keys:** `endpoint` (http or https URL without path, query, fragment or user info; empty means `https://s3.<region>.amazonaws.com`), `region` (`us-east-1`; `auto` for R2), `bucket` (S3 bucket name rules), `addressing` (`auto` = virtual-host for `*.amazonaws.com` with a bucket without dots, path style otherwise), `prefix` (`''`), `inbox` (`inbox/`), `outputs` (`outputs/`, `''` for none), `access_key_id`, `secret_access_key` (secret), `session_token` (secret), `ca_file`, `refresh_interval` (1m, 10s..1h). Prefixes are normalized to end in `/`, may not start with `/` or hold `..`, and inbox and outputs may not overlap. No key id and no secret means anonymous, allowed only with `read_only: true`.
- **Loading:** `loadSettings` splits the top-level mapping: `sources` decodes into `[]map[string]any`, everything else into `config` as today. A `sources` that is not a list of mappings, an unknown key, a wrong type or a duplicate id is an error that starts with `sources.<id>.<key>` (or `sources[<n>]` before an id is known), as `validate`'s errors do. An unknown `kind` is an error (`kind: s3` is unknown until p2-s3 merges).
- **Environment:** `NIGHTAGENT_SOURCE_<ID>_<KEY>`, the id upper-cased with `-` as `_`, overrides one key of a source the file defines (`NIGHTAGENT_SOURCE_LAB_MINIO_SECRET_ACCESS_KEY`, `NIGHTAGENT_SOURCE_DEFAULT_PRIORITY`). The environment cannot add a source. Ids that would make a variable name ambiguous are refused. `nightagent validate` names any `NIGHTAGENT_SOURCE_*` variable that matches no source.
- **Saving:** only the sources API (p2-api) changes the list. Both it and `saveSettings` write through `writeSettingsFile`, atomically, mode 0600, under `e.mu`. A file with no `sources` key stays without one. Source changes apply at once (`reopenSources`), and are logged as `settings.changed` with keys such as `sources.lab-minio.bucket`, secrets hidden.
- **Secrets:** every field with `Secret: true` is masked as `maskedSecret` by the API, kept when the mask is sent back, hidden in `settings.changed`, fed to the scrubber by `settingSecrets`, never printed by `diagnostics`, `doctor` or `validate`, and never part of an error text. A secret reaches only the endpoint of its own source (no ambient credentials, no redirects).
- **Upgrade and rollback:** no key changes. Releases before this one refuse a file with `sources:`; `docs/MIGRATION.md` says to remove it before going back. The new `results/.instance` and `results/.sources/` are dot names, which `recover` and older releases skip.

### Claims and "never twice"

| | Folder (p1 behaviour, p2-engine additions) | S3 (p2-s3) |
|---|---|---|
| Begin | p2: `flock` on `<inbox>/.nightagent-claim.lock`, held to Finish; then retry removal of ledger entries | list `<prefix>.nightagent/claims/`; ours with a committed token → finish removal; ours with an unknown token → release; others' → those prompts are Held |
| List | `ReadDir` as `scanPrompts` does; p2: Held from the ledger | `ListObjectsV2` `prefix=<prefix><inbox>`, `delimiter=/`, `encoding-type=url`, at most 10 pages; Held from claims |
| Claim | nothing to do: the lock holds | per prompt, in chain order: `PUT <prefix>.nightagent/claims/<name>@<etag>` (split at the last `@`) with `If-None-Match: *` and a JSON body `{instance, token, name, etag, at}`; 412 → lost; 409 or a lost reply → retry once, and a 412 whose body has our token counts as held |
| Finish committed, `move` | as `clearInbox` today: remove when byte-equal (`changed` → stays, runs again); p2: an unremoved one goes to the ledger `results/.sources/<id>/taken.json` and is not taken again (Q1) | `HEAD` the prompt; ETag equal → `DELETE` with `If-Match` (404 is fine; 412 → `changed`); then delete the claim. A failure keeps the claim, which keeps the prompt Held |
| Finish not committed | unlock | delete our claims |
| `keep`, `copy`, `read_only` | no lock, no ledger: runs every night, as today | no claims |

These claims, the folder lock and the ledger exist only for a source with `schedule_by_name` on. A source without it is never claimed, locked or cleared: scheduling copies a waiting file's bytes and leaves the file where it is, and `queueHolds` stops a by-name read from running the same source, file and bytes twice.

A chain that loses any of its prompts to another NightAgent is dropped whole for this start and its held claims are released, so a chain never splits across two machines. Nothing uses time-to-live, so clock skew between machines cannot break a claim. `results/.instance` names one NightAgent; copying a results folder to a second machine would give both the same name, and `docs/SOURCES.md` warns against it. A claim of a NightAgent that no longer exists stays until someone deletes it; the Sources status counts it as held elsewhere.

`Check`: a folder lists its inbox and writes and removes a dot-named probe file in the inbox and in outputs; S3 lists the inbox (one key), writes a probe under `<prefix>.nightagent/probe/` twice with `If-None-Match: *` (the second must fail with 412) and under the outputs prefix, then deletes them. A read-only source skips the inbox writes.

Stores without conditional writes ignore `If-None-Match`. `Check` detects it (the second probe write succeeds) and warns: "one NightAgent only". The claims still keep two nights of one NightAgent apart (Q6).

### Scheduling and by-name starts

- **Scheduling a waiting file** (`POST /api/queue` with `source`, plus `file`): `readWaiting` runs outside `e.mu` within the source's timeout; the entry records `source` and `file`, and scheduling's `queueHolds(source, file, digest)` applies. A source that is gone or disabled answers 409 `source_gone`; unreachable, 503 `source_unavailable`; a file that vanished, scheduling's own "file gone" answer. `GET /api/queue/waiting?source=<id>` lists through `source.List`, with `queued` and the by-name chain and step when the source schedules by name; S3 listings are cached for `refresh_interval`, `?refresh=1` lists again at most once per 5 s. `""` and `default` both mean the inbox.
- **Who collects at a start:** `trigger(by, now)` keeps its name, its result and its rule that the caller holds `e.mu`; its body calls `collectStart` in `sources_collect.go` (p2-engine), which stands in for the by-name part of scheduling's `snapshotInbox` step 2 and reads only sources with `schedule_by_name` on (`default` when `folders.schedule_by_name` is on). Under the lock it refuses a busy slot (`run_active`, as today) or a start that is already collecting (`run_active`, message "a start is already collecting prompts"), draws a token, snapshots those sources and the committed tokens, and sets `e.collecting`. If any of them is `Remote`, it unlocks `e.mu` for the collection and for `Finish`, and locks it again before it touches engine state and before it returns (with `defer`, so a panic cannot leave it unlocked). `dispatchInbox`, `POST /api/runs` and `run-now` stay as they are; the `.last-schedule` marker is still written after `trigger` returns. While the loop waits in `trigger` it dispatches nothing else, so new attempts start up to one timeout later; running attempts, step completions and API requests go on. `clearInbox(id, items)` and `snapshotInbox` keep their signatures, because tests call them.
- **Per by-name source, in parallel, each bounded by its `timeout`:** Begin, List, skip Held, Read each, `checkPrompts` (the validation half of today's `scanPrompts`), skip what the queue holds (`queueHolds`), Claim. An error or timeout skips that source for this start (`source.skipped`, reason `unavailable` or `timeout`) and the start goes on with the others. An invalid prompt skips its own source only (reason `invalid_prompt`), so one team's typo does not stop another's night. More than 10,000 entries skips it (`too_many`).
- **No pick:** every runnable by-name prompt of a source is taken; there is no `max_prompts` and nothing is left for a later start. Chains stay whole: in name order, steps by number.
- **Order:** queue chains first, as scheduling's step 4 says, then by-name chains: the inbox's, then each other by-name source's in the file's order (`sourceSet.list`). Priority plays no part. With no `sources:` the order is scheduling's.
- **Names:** queue entries keep their entry names, which the queue keeps unique, with no prefix. By-name prompts of `default` keep their names and chains. By-name prompts of another source become step `<id>.<file>` and chain `<id>.<chain>` (`lab-minio.1a-plan.md`, chain `lab-minio.a`): unique in the run, a valid `safeName`, a valid Git ref part for `{branch}`, and `${step%.*}` in the SSH wrapper equals `outputName`. A clash with an entry's name or under a custom name pattern takes scheduling's `-2` rule, or drops the later source's chain with `source.skipped` reason `name_clash` when no free name exists (Q4). A step name longer than 200 bytes (room for `.state/<name>.log` and other suffixes within a 255-byte file name) is an issue of that prompt, so its source is skipped with `invalid_prompt`; ids are at most 32 bytes, so only a file name near the limit hits it.
- **Nothing runnable:** scheduling's "nothing is scheduled" start error. When a by-name source was skipped, `run.not_started` carries the first skipped source's reason (`invalid_prompt` keeps `file`; `unavailable`, `timeout` and the rest map to `error`). With only `default` this is scheduling's behaviour.
- **Records:** `source.collected` (info) once per by-name source per start: taken, held, duration. `source.skipped` (warn). `prompt.kept` stays the record of a taken prompt left in its source, now with `source` and two more `why` values, `unreachable` and `claim_kept`; p2-engine rewrites its meaning and hint for Q1 (changed ones run again; the others do not, and are removed at a later start). The existing cases in `eventcalls_runs_nightly_test.go` stay valid as records; a test that expects an unremovable prompt to run again changes with Q1, and p2-engine's report names it.
- **Shutdown or crash during collection:** the context is canceled, claims are released with a separate 5 s budget, no run is made. Claims that survive a crash are released by the next Begin, because their token has no run.
- **Recurring prompts** stay in `folders.scheduled` and make runs whose steps have `Source ""`, so a re-enqueue puts them into the default inbox (Q5). The one-slot rule is unchanged: a nightly start still waits behind a recurring run.

### Outputs and publishing

- **Layout in a source** mirrors the local folders below the source's outputs root, so the report's relative links work there too: `results/<run>/<step stem>.md` (answer), `results/<run>/<step stem>.diff` (when one exists), `results/<run>/<step stem>/**` (the harness's step files, the `NIGHTAGENT_RESULTS_DIR` folder), `responses/<run>/<step stem>.html` (report). The run overview is not published (it lists other sources' steps). Names are the local step names, prefix included.
- **When:** `queueReport` (called wherever a step ends) and the report's success branch in `launchReport` call `e.queuePublish(p)`, which sets `Publish` to queued for a step whose source has outputs. p1-core adds `queuePublish` and both calls, so p2-engine edits neither `engine_control.go` (the history plan's H2 owns it in its phase 2) nor `report_make.go`. `dispatchPublish(now)` (one call from `dispatch`) starts a copy outside the lock: at most one per source and two in all, 15 minutes each. Failure: `Tries`+1, `Next` after 1, 2, 4 … minutes, at most 1 hour apart, `source.publish_failed` (warn, folds). Success: `done`, `At`. A source that was removed: `skipped`. `recover` turns `publishing` back into `queued`. The step ends before the copy starts, so the SSH wrapper's copy-back (which finishes before the harness command exits) is always complete.
- **Rules of the copy:** only regular files, found with `Lstat`, never following a symbolic link (a link to `/etc` must not leak into a bucket); paths built only from run and step names, which are `safeName`s; the answer, diff and report are overwritten, never deleted remotely; remote step files that the local step folder no longer has are removed, and only when that local folder exists. S3 uploads use one `PUT` per file (5 GiB limit; a larger file is reported in `Error` and the others go on) with `Content-Type` by extension.
- **The UI** serves every output from the local folders, as today. Local retention is the history plan's business; NightAgent never deletes a published copy (Q7).

### S3 client and the library decision

`go.mod` files from proxy.golang.org, 2026-12-22 (conclusive for the version floor):

| Option | Licence | `go` line of latest | Pulls in | Verdict |
|---|---|---|---|---|
| minio-go v7.4.1 (2026-10-12) | Apache-2.0 | `go 1.26.0` | 14 modules: klauspost/compress (38 MB module), x/net, x/crypto, msgp, ini, uuid, xid, xxh3, yaml v3, … | Would force `go 1.26` in `go.mod` and break "Go 1.21 or later". The last `go 1.21` release is v7.0.70 (2024-04), too old to pin. Estimated (not measured) +4–6 MB binary, vendor 0.4 → about 6–10 MB. |
| aws-sdk-go-v2 service/s3 v1.119.3 (2026-12-22) | Apache-2.0 | `go 1.25` | core, smithy-go, eight internal modules | Same floor problem; the largest; AWS endpoint logic to bend for MinIO. Estimated +8–12 MB. |
| rhnvrm/simples3 v0.11.1 | BSD-2 | `go 1.25.0` | none | Floor problem; conditional writes not known to be supported. |
| **Own client on `net/http`, `crypto/hmac`, `crypto/sha256`, `encoding/xml`** | ours | 1.21 | none | **Chosen.** About 700 lines: SigV4 signing, ListObjectsV2, GET, HEAD, PUT and DELETE with conditional headers, error XML. No vendor or licence change; estimated growth well under 1 MiB, measured by p2-s3. Matches the logger and cron decisions. |

Client rules: no ambient proxy (`Proxy: nil`) and no redirects (`CheckRedirect` returns `http.ErrUseLastResponse`), as the vLLM client; TLS 1.2+ with the system roots plus `ca_file`; dial 10 s, TLS handshake 10 s, response header 30 s, everything inside the source's context deadline; `x-amz-content-sha256` is the payload's hash (files are hashed in a first pass, then streamed); canonical URI encodes every byte except unreserved and `/` (names with space, `+`, `%`, `~` and non-ASCII are tested); three tries with backoff for GET, HEAD, LIST and DELETE on 5xx, `SlowDown` and connection errors; a wrong region reports the `x-amz-bucket-region` it was given ("set region: eu-west-1"); error texts carry `Code` and `Message` only, never the request's headers or `StringToSign`; prompt bodies are read through a limit of 8 MiB (larger: issue "Prompt is larger than 8 MiB"). Only Go 1.21 language features (no range over integers or functions).

### HTTP API (p2-api)

| Method and path | Request and response |
|---|---|
| GET /api/sources | `{etag, kinds: [{name, label, fields}], items: [{id, kind, name, enabled, priority, schedule_by_name, snapshot, read_only, timeout, fields: {…}, builtin, environment: {key: variable}, status: sourceState + {waiting, listed_at}}]}`; secrets masked. Quiet (polled). |
| POST /api/sources | Adds one source: the item without `status`. `If-Match: <etag>` required (428 without, 412 when stale). 201 with the item and the new `etag`. |
| PUT /api/sources/{id} | Replaces one source's settings; `id` and `kind` cannot change; a masked secret keeps its value; an environment-locked key is ignored. `If-Match` required. |
| DELETE /api/sources/{id} | Send `{}`. `default` → 409. Published copies and claims in the source stay. `If-Match` required. |
| POST /api/sources/test | Body: a draft item. A masked secret of an existing id is filled from the saved one. 200 with `sourceHealth` even when `ok` is false; 400 for an invalid draft. Does not take `e.mu`. |
| GET /api/sources/{id}/prompts | The `prompt` list of that source (as `/api/prompts`), each with `held`. S3 listings are cached for `refresh_interval`; `?refresh=1` lists again, at most once per 5 s. Quiet (polled). |
| GET, PUT, DELETE /api/sources/{id}/prompts/{name} | As `/api/prompts/{name}`, through `Put` and `Remove`. 409 for a read-only source. A rename is a `Put` of the new name and a `Remove` of the old. |
| POST /api/sources/{id}/prompts/reorder | As `/api/prompts/reorder`; folder kinds only, through `folderInbox` and a new `swapPromptsIn(dir, first, second string) error` that `swapPrompts` then calls (its signature stays), 409 for S3. |

`/api/prompts*` keeps its exact behaviour and is answered by the same handlers for `default`. To keep `server.go` p1-core's only, p1-core moves the bodies of `GET /api/prompts` and `POST /api/prompts/reorder` out of `api()` into `func (e *engine) promptListAPI(w http.ResponseWriter, r *http.Request, s *settings)` and `func (e *engine) promptReorderAPI(w http.ResponseWriter, r *http.Request, s *settings)` in `server_prompts.go`, unchanged, with the two `case` lines calling them; p2-api then edits only `server_prompts.go`. The `sources` dispatch goes into `api()` just before the `schedules` dispatch (the history plan adds its line just after it). `nightagent doctor` checks each enabled source with `Check`.

The scheduling routes take the source: `POST /api/queue` (`source`, with `file`) and `GET /api/queue/waiting?source=<id>` and `POST /api/queue/import {source}` (scheduling's, by name) go through `readWaiting` and `waitingFiles` in `source_waiting.go`. p1-core adds the two hook lines in `queue_api.go`; p2-api adds the listing cache and the tests. `GET /api/sources/{id}/prompts` serves the Waiting tab's editor and shares the cache.

### UI requirements for the Svelte plan

The Svelte plan absorbs this section into `web/src/pages/settings/**` and `web/src/pages/prompts/**` (owner p2-prepare there), or into a follow-up `feat/sources-ui` if p2-api's endpoints are not yet on `feat/sources` when p2-prepare starts (they are fixed here, so the screens can be built against this table).

- **Settings → Sources section:** one card per source, ordered by priority, then id. The `default` card ("Share", built in) shows its folder read-only (it comes from Folders) and cannot be removed.
- **Card header:** name (or id), kind label from `kinds`, an enabled switch, a status dot (ok, warning, error) from the last start, test or publish, and the priority.
- **Card fields:** Name; Priority 0–100 with the hint "orders the list on the Waiting tab"; "Run its files by their names at each start" (`schedule_by_name`, built-in for `default` as Settings › Folders); After a start (Remove taken prompts / Keep them); Read only; then the kind's `fields`, rendered by `type`. Environment-locked keys are read-only with "Environment · VARIABLE". Secrets show Set or Not set with Replace and Clear, and are never filled in.
- **Actions:** Test connection (sends the draft, lists each check with its latency and every warning, such as "conditional writes not supported: one NightAgent only" or "plain HTTP to another host"), Save, Discard, and Remove with an in-page confirmation saying that outputs and claims already in the source stay.
- **Add source:** a choice of Shared folder or S3-compatible storage opens a new card in edit mode, with an id field checked as typed and the kind's defaults.
- **Errors and conflicts:** an error naming `sources.<id>.<key>` focuses that field; a 412 says the sources changed elsewhere, keeps the draft and offers Reload.
- **Status line:** "3 waiting · last start took 3 by name, 0 held elsewhere · 0 outputs waiting", plus the last error and its time.
- **Waiting tab:** the source switcher of scheduling's S3 and S10, `default` first, then the sources by priority, with waiting counts; the list and editor work per source, with Schedule… per file; Reorder is disabled for S3 with the reason; remote sources show "listed 40 s ago" and a Refresh button. No Sources screen of its own lives on the Prompts page.
- **Run and step pages:** a source chip on steps from other sources (`step.source`, `step.file`), and on the step page the copy's state: "Copied to Lab MinIO at 07:12", or "Waiting to copy, next try 07:30: <error>".
- **Accessibility and layout:** each card is a `section` labelled by its title; switches have labels; test results are `role=status`, errors `role=alert`; 44 px targets; one column at 390 px.

## File map

Scheduling and prompt-files are merged first. Phase 2 starts only after p1-core is merged into `feat/sources`.

| Path | Change | Phase | Owner |
|---|---|---|---|
| `source.go` | new: interface, types, registry, errors, `sourceSet`, `sourceState`, `queuePublish` | 1 | p1-core |
| `source_config.go` | new: parse, validate common keys, environment, secrets list, `effectiveWith`, `writeSettingsFile` | 1 | p1-core |
| `source_folder.go` | new: folder kind; `default` and other folders; today's scan and clear behind the interface | 1 | p1-core |
| `prompt_enqueue.go` | new, or the body of the history plan's H1 replaced: `enqueuePrompt`, `errPositionTaken`, `errSourceGone` | 1 | p1-core |
| `events_sources.go` | new: `source.redirected` | 1 | p1-core |
| `server_sources.go` | new: stub `sourcesAPI` that answers 404 | 1 | p1-core |
| `prompts.go` | `Source`, `File`; `scanPrompts` split into listing and `checkPrompts` | 1 | p1-core |
| `source_waiting.go` | new: `waitingFiles`, `readWaiting` (no cache yet); p2-api adds the listing cache | 1, 2 | p1-core, then p2-api |
| `queue_api.go` | two hook lines: `source` on `POST /api/queue` and `GET /api/queue/waiting` call `readWaiting` and `waitingFiles` (scheduling's file; no other package here edits it) | 1 | p1-core |
| `engine.go` | step and run fields, `publishState`, `sourceFile`, `e.sources`, `e.sourceStates`, open sources in `newEngine` | 1 | p1-core |
| `engine_start.go` | `snapshotInbox` and `clearInbox` through the default source; `writeRun` copies `Source`, `File` (step literal only, no signature change) | 1 | p1-core |
| `engine_control.go` | `queueReport` calls `queuePublish` (one line) | 1 | p1-core |
| `report_make.go` | `launchReport`'s success branch calls `queuePublish` (one line) | 1 | p1-core |
| `config.go` | `loadSettings` splits `sources`; settings fields; `validate` calls `validateSources` from `source_config.go`; nothing next to the `logs` section | 1 | p1-core |
| `server_settings.go` | `writeSettingsFile`, `effectiveWith`, `reopenSources`, `maskedSecret` | 1 | p1-core |
| `server.go` | `sources` dispatch before the `schedules` dispatch (before the lock); `polled` for the two GETs; the `prompts` GET and `prompts/reorder` cases call `server_prompts.go` | 1 | p1-core |
| `server_prompts.go` | `promptListAPI`, `promptReorderAPI`: the two bodies moved from `server.go`, unchanged | 1 | p1-core |
| `scrub_sources.go` | source secrets in `settingSecrets` | 1 | p1-core |
| `events.go` | `source` in `eventAreas`; optional `source` field on `prompt.saved`, `deleted`, `reordered`, `save_failed`, `kept` | 1 | p1-core |
| `events_test.go` | the five `prompt.*` lines gain `source?`; `moreRegisteredEvents` and `registerEventLines` exactly as the history plan's H1 specifies, with the folding count also taken from the lines (unless H1 is on `main` first, then its copy) | 1 | p1-core |
| `main.go` (`validate`) | every folder source; unmatched `NIGHTAGENT_SOURCE_*` names | 1 | p1-core |
| `diagnostics.go` | sources without secrets | 1 | p1-core |
| `docs/CONFIG.md` | "Sources" section: keys, environment, secrets | 1 | p1-core |
| `docs/EVENTS.md` | regenerated (`make event-docs`) | 1 | p1-core |
| `source_contract_test.go` | new: the contract every kind passes (`runSourceContract`) | 1 | p1-core |
| `source_memory_test.go` | new: test-only `memory` kind with faults (down, slow, lost claims, publish errors) | 1 | p1-core |
| `source_help_test.go` | new: `withSources(t, s, items...)` | 1 | p1-core |
| `source_config_test.go`, `source_folder_test.go`, `source_enqueue_test.go`, `eventcalls_sources_test.go` (case and `registerEventLines` for `source.redirected`) | new tests; the history plan's `prompt_enqueue_test.go` stays its own | 1 | p1-core |
| `.plan/sources/**` | this plan, copied in if the coordinator commits plans | 1 | coordinator |
| `sources_collect.go`, `sources_names.go`, `sources_taken.go`, `sources_instance.go`, `sources_publish.go` | new: `collectStart` (by-name sources only), by-name order and names, ledger, `results/.instance`, publishing | 2 | p2-engine |
| `events_sources.go` | add `source.collected`, `source.skipped`, `source.publish_failed` (folds), `source.published` (debug) | 2 | p2-engine |
| `events.go` | `prompt.kept`: meaning, hint and `why` values | 2 | p2-engine |
| `docs/EVENTS.md` | regenerated | 2 | p2-engine |
| `engine_start.go` | `trigger` and step 2 of `snapshotInbox` through `collectStart` (scheduling's steps 3–8 stay) | 2 | p2-engine |
| `engine_dispatch.go` | call `dispatchPublish` | 2 | p2-engine |
| `engine.go` | `recover` requeues `publishing` | 2 | p2-engine |
| `source_folder.go` | inbox lock, ledger, publishing to `outputs` | 2 | p2-engine |
| `testdata/fake-claude/main.go` | `[FILES]` writes a file into `NIGHTAGENT_RESULTS_DIR` | 2 | p2-engine |
| `docs/SOURCES.md` | new: sources as libraries of waiting files, `schedule_by_name`, claims, copies | 2 | p2-engine |
| `sources_*_test.go`, `eventcalls_sources_engine_test.go` (cases and `registerEventLines` for the four `source.*` events) | new tests | 2 | p2-engine |
| `source_s3.go`, `source_s3_claims.go`, `s3client.go`, `s3sign.go`, `s3xml.go` | new: the S3 kind and client | 2 | p2-s3 |
| `s3sign_test.go`, `s3client_test.go`, `s3fake_test.go`, `source_s3_test.go`, `source_s3_live_test.go` | new tests; the in-process fake S3 | 2 | p2-s3 |
| `testdata/s3/**` | new: `e2e.sh`, pinned MinIO | 2 | p2-s3 |
| `.github/workflows/s3-live.yml` | new: check "S3 live", not required | 2 | p2-s3 |
| `docs/SOURCES-S3.md` | new | 2 | p2-s3 |
| `nightagent.example.yaml` | commented `sources:` example, folder and S3 | 2 | p2-s3 |
| `server_sources.go` | the API in place of the stub | 2 | p2-api |
| `server_sources_prompts.go` | new: per-source prompt handlers and the listing cache | 2 | p2-api |
| `server_prompts.go` | `/api/prompts*` answered by the same handlers for `default`; `swapPromptsIn` | 2 | p2-api |
| `main.go` (`doctor`) | `Check` per enabled source | 2 | p2-api |
| `docs/API.md` | the rows above | 2 | p2-api |
| `server_sources_test.go`, `server_sources_prompts_test.go` | new tests | 2 | p2-api |
| `sources_night_test.go` | new: the whole night across folder, second folder and fake S3, SSH-style step files, `enqueuePrompt` round trip; `TestSourcesNightTwoInstances` (two engines, one fake bucket) | 3 | p3-finish |
| `testdata/s3/e2e.sh` | a second NightAgent on the same bucket; each prompt runs once | 3 | p3-finish |
| `CHANGELOG.md`, `README.md`, `docs/DECISIONS.md`, `docs/MIGRATION.md`, `docs/DOCKER.md`, `docs/CONFIG.md` (links) | docs | 3 | p3-finish |

`main.go` and `engine.go` have one owner per phase: p1-core, then p2-api (`doctor`) and p2-engine (`recover`) respectively. `events.go`, `events_sources.go`, `docs/EVENTS.md`, `engine_start.go` and `source_folder.go` pass from p1-core to p2-engine. `server_sources.go` and `server_prompts.go` pass from p1-core to p2-api; `testdata/s3/e2e.sh` from p2-s3 to p3-finish. `server.go`, `config.go`, `events_test.go`, `engine_control.go` and `report_make.go` are p1-core's only. No path has two phase-2 owners, and p2-s3 and p2-api add no event. Phase-2 events register their `registeredEvents` lines from their own test files, so no phase-2 package edits `events_test.go`.

## Shared surface (phase 1 owns all of it)

`source_waiting.go` and the two hooks in `queue_api.go`; the interface and every type above; the kind registry; `sourceConfig` parsing and validation; `prompt.Source`, `prompt.File`, the step and run fields; `enqueuePrompt` and its errors; `queuePublish` and its two calls; `effectiveWith` and `writeSettingsFile`; the `source` event area, the optional `source` fields and `registerEventLines`; the `sources` route, its `polled` entries and the moved `promptListAPI` and `promptReorderAPI`; `sourceState`; `defaultSourceID` and `folderInbox`; the contract suite, the `memory` kind and `withSources`. Phase 2 workers consume these and never edit them; a needed change stops the worker and becomes an amendment.

## Files the other plans also touch

| File | Here | History plan (`feat/history`) | Svelte plan / D11 | Rule |
|---|---|---|---|---|
| `prompts.go` | p1: `Source`, `File`; `scanPrompts` split | H1: `Source`, `RerunOf` | — | Whichever lands first adds `Source`; the other rebases. This plan owns `scanPrompts` and the rest of the file. |
| `engine_start.go` | p1, then p2-engine: step 2 of `snapshotInbox`, `clearInbox`, `trigger`, `noteStartError`; p1's two-field copy in `writeRun`; the rest of `snapshotInbox` is scheduling's | H1: `writeRun` (+`by`), `createRun`, `noteStarted`, `unfinishedInbox` | D11 (repo grouping) | Each plan edits only its own functions; neither changes the other's signatures. If H1 lands first, p1 adds only `File` to the copy. |
| `prompt_enqueue.go` | p1 owns the body | H1 creates it with an inbox-only body | — | If H1 lands first, p1 replaces the body and keeps the two errors; if p1 lands first, H1 drops its copy. Each plan keeps its own test file (`prompt_enqueue_test.go` is history's, `source_enqueue_test.go` this plan's), and history's `TestEnqueuePromptInbox` must pass against this body. |
| `engine.go` | p1 fields, p2-engine `recover` | H1 fields, one loop line | — | Different hunks; the later one rebases. |
| `config.go` | p1 only: `loadSettings`, settings fields, one `validate` call | H1: `history` in `defaults()` after `logs`, one limit row | D11 removes keys | This plan puts nothing next to `logs`; its parsing and validation live in `source_config.go`. |
| `server.go` | p1: `sources` before `schedules`, `polled`, two moved bodies | H1: `history` after `schedules` | Svelte p1 static routes | Different lines; the later one rebases. |
| `engine_control.go` | p1: one `queuePublish` line in `queueReport` | H2 (its phase 2): retry and rerun refusals in `control` | — | Different functions. No phase-2 package of this plan touches it. |
| `events.go`, `docs/EVENTS.md` | p1 (area, fields), p2-engine (`prompt.kept` texts) | H1 (area, `run.started`), H2, H4 | D13 | New events go in each plan's own files (`events_sources.go`; history's `define()` calls in its files). Both add an area to `eventAreas`: the second to land rebases. `docs/EVENTS.md` is only regenerated (`make event-docs`), never merged by hand, by whoever lands later. |
| `events_test.go` | p1: five `prompt.*` lines, `registerEventLines` | H1: `run.started` line, `registerEventLines` | D11 may retire `worktree.*` | Both add the same helper; the second drops its copy. History's helper must also count folding events from the lines, or `source.publish_failed` (folds) fails the fixed "want 7". |
| `report_make.go` | p1: one line | — | Svelte p2-report (only if a field is needed) | The later one rebases. |
| `CHANGELOG.md`, `docs/CONFIG.md`, `docs/API.md`, `docs/DECISIONS.md`, `README.md`, `nightagent.example.yaml` | p1, p2-api, p2-s3, p3 | their own sections | Svelte p3, D11 | Separate sections; the later one rebases. |
| `.devcontainer/devcontainer.json` | needs Docker for MinIO | — | Svelte p1-foundation owns it | Ask Svelte p1 to add the `docker-in-docker` feature (PR #9's e2e needs it too); otherwise p2-s3 runs MinIO in CI only. |

Order: `feat/history`, then `feat/scheduling`, then `feat/prompt-files`, then `feat/sources` (the scheduling plan's build order); each merges to `main` before the next branches. This plan regenerates `docs/EVENTS.md` and waits for "Unit tests" on its head. `enqueuePrompt` has history's body by then.

## Phases

**How the one pull request is built.** `feat/sources` is branched from `main` once scheduling and prompt-files have merged. Each package is one worker on its own branch in its own worktree (named in its heading), branched from `feat/sources` once the packages before it are in. The coordinator merges each finished package into `feat/sources` with a merge commit (by the same neutral author, set the same way), one at a time, then runs `make test` and `make event-docs` there and pushes. After p1-core it opens the pull request `feat/sources` → `main` as a draft, so "Unit tests" runs on every push. Before the merge to `main`: rebase on `main` with `git rebase --rebase-merges main` (the package merge commits stay), regenerate `docs/EVENTS.md`, push, wait for "Unit tests" to pass on that exact head, mark it ready; it merges keeping every commit (a merge commit, not a squash), as the owner chose for #5–#9. If the pull request grows too large to review, p1-core can go to `main` first as its own pull request (it changes no behaviour) and the rest follows as a second.

Rules for every worker, repeated in each brief:
- Work in the GitHub Codespace, never on the Mac. Commit only on your own branch; never push to `main`; only `feat/sources` gets a pull request.
- Commit as the neutral author, set on the command only: `GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit …`. Commit messages and pull request texts carry **no** `Co-Authored-By`, "Generated with" or any other attribution line.
- No personal names, home paths or e-mail addresses in files. Test first: watch each new test fail for the right reason before the code.
- Do not edit a shared-surface file you do not own; stop and report instead.

### Phase 1 — p1-core on `feat/sources-core` (one worker), no behaviour change

- [ ] Types, registry and errors in `source.go`. CHECK: `go vet ./...`
- [ ] Config: parse, validate, environment, secrets, `effectiveWith`, `writeSettingsFile`; `saveSettings` keeps `sources`. CHECK: `make test-only TESTS="TestSourceConfig TestSettingsKeepSources"`
- [ ] Folder kind; `snapshotInbox` and `clearInbox` go through the `default` source; `scanPrompts` keeps its signature and output. CHECK: `make test-only TESTS="TestSourceContract TestSourceFolder TestPromptValidation TestFullNight"`
- [ ] `queuePublish` and its two calls; the two prompt handlers moved into `server_prompts.go`. CHECK: `make test-only TESTS="TestQueuePublish TestHTTPWorkflow"`
- [ ] `memory` kind passes the same contract. CHECK: `make test-only TESTS="TestSourceContract"`
- [ ] `enqueuePrompt` (X1, X4.1) and `registerEventLines` (owned by H1, X2). CHECK: `make test-only TESTS="TestEnqueuePrompt TestEveryEvent TestEventRegistry"`
- [ ] `source_waiting.go` and the hooks in `queue_api.go`: `source` on scheduling and listing, inbox and `memory` source. CHECK: `make test-only TESTS="TestSourceWaiting TestQueueAPI"`
- [ ] Route stub, `polled`, `validate`, `diagnostics`, `docs/CONFIG.md`, `make event-docs`. CHECK: `make event-docs && git diff --exit-code docs/EVENTS.md`
- [ ] Gate. CHECK: `make test && make test-race TESTS="TestEventLog TestStepLog TestSource" && test -z "$(gofmt -l $(git ls-files '*.go' | grep -v '^vendor/'))" && go vet ./... && git diff --exit-code main -- go.mod go.sum vendor`

### Phase 2 — three workers in parallel, each branched from `feat/sources` after p1-core

- **p2-engine — `feat/sources-engine`**
  - [ ] `trigger` through `collectStart`, releasing `e.mu` around remote sources; every existing caller and test unchanged. CHECK: `make test-only TESTS="TestHTTPWorkflow TestRunNow TestServeStops TestRecurringDispatch TestSourcesStart"`
  - [ ] By-name order, names, no pick and no limit; `queueHolds` against entries. CHECK: `make test-only TESTS="TestSourcesByName"`
  - [ ] Down, slow and invalid sources; `source.*` events. CHECK: `make test-only TESTS="TestSourcesCollect TestEveryEvent TestEventsUsed"`
  - [ ] Folder lock, ledger (Q1), two engines on one inbox. CHECK: `make test-only TESTS="TestSourcesFolderClaims"`
  - [ ] Publishing with backoff and recovery; `[FILES]` in fake-claude. CHECK: `make test-only TESTS="TestSourcesPublish"`
  - [ ] Gate. CHECK: `make test && make test-race TESTS="TestEventLog TestStepLog TestSources"`
- **p2-s3 — `feat/sources-s3`**
  - [ ] SigV4 against AWS's worked examples (copy the expected signatures from "Signature Calculations for the Authorization Header: Transferring Payload in a Single Chunk", `sig-v4-header-based-auth.html`). CHECK: `make test-only TESTS="TestS3Sign"`
  - [ ] Client and fake: list pages, encoded names, conditional PUT and DELETE, retries, errors without secrets. CHECK: `make test-only TESTS="TestS3Client"`
  - [ ] The kind passes `runSourceContract` against the fake, also with conditional writes ignored; two source values with different instances claim the same entries and each entry is held by exactly one. CHECK: `make test-only TESTS="TestSourceContract TestS3Source TestS3TwoInstances"`
  - [ ] Live: MinIO pinned by digest (the last community image on quay.io; sources disagree on its tag, so confirm it, or build MinIO from source in the Codespace). CHECK: `sh testdata/s3/e2e.sh` (runs `TestS3Live` against it)
  - [ ] Size. CHECK: build `main` and the branch with `make build`, compare `ls -l build/nightagent`: growth ≤ 1 MiB; `git diff --exit-code main -- go.mod go.sum vendor LICENSES`
  - [ ] Gate. CHECK: `make test`
- **p2-api — `feat/sources-api`**
  - [ ] CRUD with `If-Match`, masking, environment locks, `settings.changed`. CHECK: `make test-only TESTS="TestSourcesAPI"`
  - [ ] Test endpoint without the engine lock (a slow `memory` source does not delay `GET /api/status`). CHECK: `make test-only TESTS="TestSourcesAPITest"`
  - [ ] Per-source prompts and the listing cache (`source_waiting.go`); `/api/prompts` unchanged. CHECK: `make test-only TESTS="TestSourcesAPIPrompts TestHTTPWorkflow"`
  - [ ] `doctor`, `docs/API.md`. CHECK: `make test`

### Phase 3 — p3-finish on `feat/sources-finish` (one worker or the coordinator), after the three phase-2 packages

- [ ] `TestSourcesNight` and `TestSourcesNightTwoInstances` with the real S3 kind on the fake. CHECK: `make test-only TESTS="TestSourcesNight"`
- [ ] Live night in the Codespace, including two NightAgents on one MinIO bucket: `sh testdata/s3/e2e.sh` and PR #9's `sh remote/test-e2e.sh`, both exit 0.
- [ ] Docs: CHANGELOG (Unreleased), README, DECISIONS (the six decisions below), MIGRATION (rollback), DOCKER (S3 with the image), CONFIG links.
- [ ] Gate. CHECK: `make test`; `test "$(git log --format='%an <%ae> %cn <%ce>' main..HEAD | sort -u)" = 'NightAgent <noreply@nightagent.invalid> NightAgent <noreply@nightagent.invalid>' && ! git log --format=%B main..HEAD | grep -Eiq 'co-authored|generated with|anthropic'`; `! git diff main...HEAD | grep '^+' | grep -Eiq 'co-authored|generated with|/Users/|@gmail'` (added lines only: `logsfixtures_samples_test.go` on `main` already holds a sample home path). The coordinator runs the same two checks on each package before merging it into `feat/sources` and on `feat/sources` before the merge to `main`. The pull request text carries no attribution line either.

### Phase 4 — review

Two reviewers by area (engine and claims; S3 client and secrets), one security reviewer (secrets, symbolic links, SSRF through `test`, trust of bucket writers), and one reviewer from another company. Each finding is fixed with a test first, or rejected with a reason.

## Test strategy

### Critical-path tests

```bash
make test                                              # every merge; ~100 s today
make test-race TESTS="TestEventLog TestStepLog TestSource TestSources"
make event-docs && git diff --exit-code docs/EVENTS.md
test -z "$(gofmt -l $(git ls-files '*.go' | grep -v '^vendor/'))" && go vet ./...
sh testdata/s3/e2e.sh                                  # Codespace or the "S3 live" workflow; needs Docker
```

`make test`, `make test-only`, `make test-race` and `make event-docs` exist in the `Makefile`; the `Test…` names are new and each phase creates its own.

### Edge cases

| Case | Axis | Status |
|---|---|---|
| No `sources:` key: same prompts, order, archive, events and run.json (`source` omitted for the default source) | absence | covered — p1 `TestFullNight` unchanged, `TestSourceConfig/absent` |
| `sources:` is a mapping, a string, a list of strings | malformed | covered — `TestSourceConfig/shape` |
| Duplicate id, bad id, unknown kind, unknown key, wrong type, `default` with `path` or `kind: s3` | malformed | covered — `TestSourceConfig/invalid` |
| Ambiguous ids for variable names; unmatched `NIGHTAGENT_SOURCE_*` | malformed | covered — `TestSourceConfig/env`, `validate` test |
| Secret masked in API, kept on resend, cleared by `""`, hidden in `settings.changed`, scrubbed from records | absence | covered — `TestSourcesAPI/secrets`, `TestSourceConfig/scrub` |
| Saving settings keeps `sources`; a file without it stays without | concurrency | covered — `TestSettingsKeepSources` |
| Folder inbox overlaps results, scheduled, another source; missing mount not created | boundaries | covered — `TestSourceConfig/overlap`, `TestSourceFolder/missing` |
| Zero, one, many sources; all disabled; `default` disabled | cardinality | covered — `TestSourcesCollect` |
| A source without `schedule_by_name`: never read at a start, never claimed, locked or cleared; its waiting file scheduled by API runs once and stays | cardinality | covered — `TestSourcesByName/off` |
| Every runnable by-name prompt is taken: no limit, nothing left for a later start | boundaries | covered — `TestSourcesByName/all` |
| `schedule_by_name` on `default` → error; unknown source id on `POST /api/queue` → `source_gone` | malformed | covered — `TestSourceConfig/invalid`, `TestSourceWaiting` |
| Priority changes the Waiting list's order and no run's order; by-name chains follow queue chains, the inbox's first, then the file's order; one source gives scheduling's order | cardinality | covered — `TestSourcesByName/order` (property: every prompt once, chains contiguous), `TestSourcesAPI/order` |
| Scheduling a file of a remote source: read outside `e.mu`, source down → 503 and the queue untouched, file vanished or changed after listing → scheduling's answers, edits afterwards change nothing | concurrency | covered — `TestSourceWaiting/read`, `TestQueueAPI/source changed` |
| A by-name prompt already scheduled by hand (same source, file, bytes) → skipped by `queueHolds`; `move` removes the entry's file after the run only for a by-name source | correctness | covered — `TestSourcesByName/holds` |
| Same file name in two by-name sources; clash with an entry's name or under a custom pattern | concurrency | covered — `TestSourcesByName/names` |
| Source down, slow past its timeout, invalid prompt, over 10,000 entries: night goes on | failure | covered — `TestSourcesCollect` with `memory` faults |
| Every source skipped → `run.not_started` with the first reason | failure | covered — `TestSourcesCollect/none` |
| Run now during a collection; second nightly tick in the same minute | concurrency | covered — `TestSourcesStart` |
| `GET /api/status` answers while a source hangs | concurrency | covered — `TestSourcesStart/lock` |
| Shutdown during collection; crash after claims before run.json | failure | covered — `TestSourcesStart/cancel`, `TestS3Source/sweep` |
| Prompt changed between list and read, between read and clear; deleted meanwhile | concurrency | covered — contract suite |
| Unremovable taken prompt does not run next night (Q1) | time | covered — `TestSourcesFolderClaims/ledger` |
| Two engines, one folder inbox, same second | concurrency | covered — `TestSourcesFolderClaims/two` |
| Two NightAgents, one bucket; chain split by the race | concurrency | covered — source level `TestS3TwoInstances` (p2-s3); engine level `TestSourcesNightTwoInstances` and live `e2e.sh` (p3) |
| Store ignores `If-None-Match` | wrong-but-valid | covered — fake mode; `Check` warning |
| 409 on conditional PUT; lost reply then 412 with our token | failure | covered — `TestS3Client/retry` |
| Wrong region, bad credentials, unknown CA, plain HTTP to a remote host | failure | covered — `TestS3Client/errors`, `Check` warnings |
| Names with space, `+`, `%`, `~`, non-ASCII, 255 bytes | malformed | covered — `TestS3Sign/encoding`, contract |
| `<id>.<file>` over 200 bytes | boundaries | covered — `TestSourcesByName/long` (source skipped, `invalid_prompt`) |
| Object over 8 MiB as a prompt; empty object; key ending in `/` | boundaries | covered — `TestS3Source/limits` |
| Weak or multipart ETags | wrong-but-valid | covered — `TestS3Client/etag` |
| Clock skew between machines | time | out of scope by design — no time-to-live anywhere |
| List lags behind writes (eventual consistency) | time | covered — fake stale-list mode; safety rests on conditional PUT, not on listing |
| Publish: source down then back; removed source; rerun replaces files; local step folder gone | failure | covered — `TestSourcesPublish` |
| Publish: symbolic link in step folder, file over 5 GiB | malformed | covered — link test; size by a fake 5 GiB `Size` |
| Publish: restart during a copy | failure | covered — `TestSourcesPublish/recover` |
| `NIGHTAGENT_STEP` and `NIGHTAGENT_RESULTS_DIR` for a prefixed step match the wrapper's rule | boundaries | covered — `TestSourcesPublish/stepenv`; live by `remote/test-e2e.sh` |
| `enqueuePrompt`: gone, disabled, read-only source → default and `source.redirected`; default disabled → `errSourceGone`; name taken (any bytes) → `fs.ErrExist`; same chain and number waiting → `errPositionTaken`; bad name → `wrongInput`; a start listing the inbox meanwhile sees the whole file or none | absence | covered — `TestEnqueuePrompt`, and history's `TestEnqueuePromptInbox` against this body |
| `queuePublish` for a default step, for a source without outputs, for a source with outputs | absence | covered — `TestQueuePublish` |
| API: stale `If-Match`, missing `If-Match`, remove `default`, change `kind`, environment-locked key | concurrency | covered — `TestSourcesAPI` |
| A hung NFS read cannot be canceled | failure | accepted — the start goes on after the timeout; the goroutine ends when the read returns |
| More prompts than fit in memory | scale | out of scope — prompts are at most 8 MiB in S3 and few per night |

### Coverage

At least 85% of statements in `source*.go`, `sources_*.go`, `s3*.go` and `prompt_enqueue.go`, measured with `go test -mod=vendor -coverprofile=build/cover.out -run 'TestSource|TestSources|TestS3|TestEnqueue|TestQueuePublish' . && go tool cover -func=build/cover.out`. Shape: unit tests for config, pick and SigV4 (table and property); the one contract suite for every kind (folder, `memory`, S3 on the fake); engine integration through `testSettings` and `fake-claude`; API through `httptest` as `eventcalls_requests_test.go` does; one case per new event. `source_s3_live_test.go` is exempt from the number (it needs MinIO) and runs in the Codespace and the "S3 live" workflow.

## Definition of done

- Every check above passes on its package's branch and again on `feat/sources` after each package merges in; "Unit tests" passes on the exact head of `feat/sources` before it merges, and on `main` after.
- The live MinIO night and PR #9's SSH end-to-end pass in the Codespace; the evidence (command, date, exit code) is in the pull request.
- `docs/SOURCES.md`, `docs/SOURCES-S3.md`, `docs/CONFIG.md`, `docs/API.md`, `docs/MIGRATION.md`, CHANGELOG and the six decisions in `docs/DECISIONS.md` are written.
- The Svelte plan has absorbed [UI requirements](#ui-requirements-for-the-svelte-plan), or `feat/sources-ui` is planned.
- The history plan's re-enqueue calls `enqueuePrompt` and its tests pass against it.
- Every commit is by NightAgent with no attribution line.

## Risks and unknowns

- Releasing `e.mu` inside `trigger` changes locking in the oldest code path: state read before the call may change during it. -> Only for remote sources that schedule by name; `e.collecting` keeps other starts out; `trigger` re-reads what it needs after relocking; race tests (`make test-race TESTS="TestSources"`) with a slow remote `memory` source while steps complete and the API is called.
- MinIO no longer publishes community images (October 2025); tags differ between sources. -> p2-s3 pins a digest it verified, or builds MinIO from source in the Codespace; the fake carries the unit suite.
- SigV4 by hand can be wrong in corners. -> AWS's worked examples are exact vectors; MinIO checks every request live; AWS and R2 are tried by hand before release if the owner has accounts.
- Anyone who can write a source's inbox can make the agent run commands as the service account, as with the share today (front matter `workdir`, `extra_args`). -> `docs/SOURCES.md` says so; Q8.
- Binary and vendor growth are estimates for the rejected libraries. -> Not needed for the decision (the `go` line decides); p2-s3 measures ours.
- The history plan edits the same core files. -> The order and rules in [Files the other plans also touch](#files-the-other-plans-also-touch).
- Svelte may start Settings before `feat/sources` merges. -> Follow-up `feat/sources-ui`.
- One pull request holding five packages is slow to review and to rebase. -> Packages stay as merge commits so review can go package by package; p1-core can go to `main` alone first.
- `enqueuePrompt` under the history API's `e.mu` waits on the network for a remote target. -> Bounded by the source's timeout (30 s by default); re-enqueue is a rare, user-started action; the history plan may release the lock around it later without a contract change.
- Q1: a taken prompt that cannot be removed from a folder (permissions): never run it again and keep trying to remove it, or run it again next night as today -> your call; recommend never again; default never again. -> answered 2026-12-23: never run it again and keep trying to remove that exact object (a changed file still runs; `snapshot: keep` repeats on purpose) [REVISIT]
- Q2: a source that is down when the night starts: skip it until the next start, or retry it during the night as a second run -> your call; recommend skip for now; default skip. -> answered 2026-12-23: skip it until the next start; its prompts stay where they are and `source.skipped` says why
- Q3 (decided 2026-12-23, scheduling plan): no automatic collection by priority; `priority` orders the Waiting tab's source list only. Replaces the earlier answer "strict priority, alternating between sources of equal priority".
- Q4 (decided 2026-12-23): queue entries keep their entry names; by-name steps of non-default sources are named `<id>.<file>`, also in the copies (see X4.2).
- Q5: recurring prompts stay in the local `scheduled` folder with local outputs, or each schedule may copy its outputs to a chosen source -> your call; recommend local for now; default local. -> answered 2026-12-23: recurring prompts stay local
- Q6: two NightAgents on a store without conditional writes: warn and go on, or refuse to claim -> your call; recommend warn; default warn. -> answered 2026-12-23: warn and go on
- Q7: NightAgent never deletes copies in a source, even after history removes the run locally (bucket lifecycle rules do that), or it deletes them with the run -> your call; recommend never; default never. -> answered 2026-12-23: never delete copies in a source
- Q8: prompts from a source may use all front matter (`workdir`, `model`, `extra_args`), or each source gets a switch to ignore front matter -> your call; recommend all, with the warning in the docs; default all. -> answered 2026-12-23: all front matter is allowed, with a warning in `docs/SOURCES.md` and in the card's help (`extra_args` reach the harness command) [REVISIT]

## Decisions

These are hard to reverse and go into `docs/DECISIONS.md` in p3 (the repo keeps no `.adr/`):

- **A source is a library of waiting files.** Scheduling copies a file's bytes into the queue; only a source with `schedule_by_name` is read at a start, claimed and cleared. Priority orders the Waiting list and nothing else.
- **Own S3 client, no SDK.** Every maintained S3 module needs `go 1.25`–`1.26` (`go.mod` files above), which breaks "Go 1.21 or later", and the smallest still brings 14 modules. Six operations and SigV4 are about 700 lines.
- **Local folders stay the original; sources get copies.** Keeps the UI, the reports' links, PR #9's wrapper and the runner unchanged, and makes a down bucket a delayed copy, not a lost answer.
- **Claims are objects written with `If-None-Match: *`, one per prompt, and they also mark a prompt as taken until it is removed.** The only atomic primitive that AWS, MinIO and R2 share; no time-to-live, so no clock.
- **By-name steps of non-default sources are named `<id>.<file>`; queue entries keep their entry names.** Paths, URLs, the wrapper and Git refs all accept it; one run holds every source. The default source's steps keep their names and record no `source`, so old runs and new ones read the same.
- **Sources are a top-level list beside the sections,** not a section: `/api/settings` and today's page stay as they are, and each source is one object.

## Amendments

- 2026-12-23: the owner's delegate answered every question, and the two plans were reconciled (binding decisions X1–X4 at the top).

- 2026-12-22 — Plan written against `main` `2a21543` after #5–#8 merged; #9 and D11 assumed merged before p1.
- 2026-12-23 — After the plan review (needs-changes) and the history plan's contracts: `trigger` stays synchronous and lets go of `e.mu` only around remote sources; `events_test.go` is p1-core's only, with history's `registerEventLines` (plus a folding count) for later events; p1-core moves the two prompt handlers from `server.go` into `server_prompts.go` and adds `queuePublish` with its calls in `engine_control.go` and `report_make.go`, so no phase-2 package shares a file with history's phase 2; the two-instance test is split (source level in p2-s3, engine level and live in p3); the success signal names the Q1 change; the attribution gate checks added lines only; step names over 200 bytes skip their source. `enqueuePrompt` takes history's contract: file `prompt_enqueue.go`, errors `fs.ErrExist`, `errPositionTaken`, `errSourceGone`, `wrongInput`, the caller may hold `e.mu`; this plan adds only the fallback to the default source, recorded as `source.redirected` (the `prompt.enqueued` event is history's). The default source is `""` in prompts, steps and `run.json`. Delivery is one pull request, `feat/sources`, with five packages, as the history plan does. Base `main` is now `1513fe5` (#9 merged); D11 keeps `chains.max_parallel_chains`.
- 2026-12-23 — Rebuilt on `../scheduling/plan.md` and `../prompt-files/plan.md`: the scheduling design approved by the owner on 2026-12-23 makes a source a library of waiting files. Removed: automatic collection by priority, `max_prompts`, `source.collected`'s `left` and the alternation of equal priorities (so Q3 is decided, not open). Added: `schedule_by_name` per source (`default` maps `folders.schedule_by_name`); `source` on `POST /api/queue` and `GET /api/queue/waiting`, read outside `e.mu` through `source.Read` and `source.List` (`source_waiting.go`); the `<id>.<file>` prefix only for by-name steps of non-default sources (Q4); the sources UI is the Waiting tab's source switcher. Prompt files (`prompt-files/plan.md` Amendments): each kind implements `promptFilesStore`, and S3 lists `<prefix><inbox><stem>.files/` (the `<stem>.files` naming of `../answers-2.md`). Build order: after scheduling and prompt-files.
