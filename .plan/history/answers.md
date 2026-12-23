# Answers: history and sources plans

Checked at `origin/main` `1513fe5`.

## History
- **Q1: History tab inside Prompts.** The owner fixed the rail as one list (DESIGN.md).
- **Q2: Keep old copies `keep_days` more days after the first start.** In `move` mode a copy is the only original. **REVISIT**
- **Q3: Prompt copies only.** Answers, reports and run pages stay.
- **Q4: Refuse with 409 `run_active` and offer "Put back".** Same rule as Run now.
- **Q5: No CLI.** Not asked for.

## Sources
- **Q1: Never run it again; keep trying to remove it.** It already ran, and repeats cost usage. A changed file still runs; `snapshot: keep` repeats on purpose. **REVISIT**
- **Q2: Skip until the next start.** The prompts stay there, and `source.skipped` says why.
- **Q3: Strict, alternating within a tie.** That is "give priority to each one".
- **Q4: Prefix `<id>.<file>`.** Refusing a night over a name clash is worse (X4.2).
- **Q5: Local.** Not asked for.
- **Q6: Warn and go on.** "MinIO or whatever" must work for one NightAgent.
- **Q7: Never delete copies.** History removes only prompt copies.
- **Q8: All front matter, warned in `docs/SOURCES.md` and the card's help.** Ignoring `workdir` would run a prompt in the wrong folder, but `extra_args` reach the harness command (`harness.go:136`). **REVISIT**

## X1: no I/O under `e.mu` during re-enqueue
```go
// prompt_enqueue.go: the same contract in H1's body and p1-core's
var errSourceUnavailable = errors.New("this source cannot be reached now")
func (e *engine) enqueuePrompt(ctx context.Context, sourceID, name string, raw []byte) error
```
- The caller must not hold `e.mu`. `enqueuePrompt` takes it only to copy `e.s`; its check and write run under a new `e.enqueueMu` (H1 adds it), within `ctx` and the source's `timeout`.
- H4 holds `e.mu` only for `historyItem` and to copy the step's fields.
- No Remote source method runs under `e.mu`; the exception in `source.go` goes.
- Never-replace comes from the store (`os.Link`, `If-None-Match: *`).
- The caller sees `nil` once durable, `fs.ErrExist`, `errPositionTaken`, `errSourceGone`, `wrongInput`, or `errSourceUnavailable` (503 `source_unavailable`, retryable). Anything else is 500. Both record `prompt.enqueue_failed`.
- After `trigger` relocks, it checks the slot rule again before `createRun`; on failure it gives its claims back and returns `run_active`.

Reason: a slow bucket would otherwise freeze dispatch and every API call.

## X2: confirmed, with corrections
- H1 owns `registerEventLines`; p1-core adds no copy. It takes the total and the folding count from the lines (`events_test.go:154` fixes 7).
- The base-table guard is its line count at H1's base (71 today; D11 may change it).
- `prompt.enqueued` and `prompt.enqueue_failed` are history's. `source.redirected` is dropped (X4.1).

## X3: order
1. D11 on `main`.
2. **H1** on `feat/history`. It also takes `File` on `prompt` and `step`, `sourceFile()`, `enqueueMu`, and H2's refusal in `engine_control.go`.
3. At once: **p1-core** (`feat/sources`, branched from H1) ∥ **H2 ∥ H3 ∥ H4**. Their files are disjoint.
4. After p1-core: **p2-engine ∥ p2-s3 ∥ p2-api**, then p3-finish.
5. `feat/history` merges first and is never rebased after step 3. Both branches take `main` by merge and regenerate `docs/EVENTS.md`. Both PRs target `main`, where CI runs.

Reason: history's phase 2 need not wait.

## X4: other contradictions
1. **Gone source.** History answers 409 `source_gone`; sources redirects silently, so `TestEnqueuePromptInbox` cannot pass both bodies. No redirect: `errSourceGone` covers gone, disabled and read-only, and the UI offers the inbox. **REVISIT**
2. **Prefixed names.** History takes base name and order from `step.sourceFile()`, never `Name`. Run again copies `File`.
3. **Stale claims.** A claim or ledger entry names one object (folder: name, size, mtime, digest; S3: name, ETag, Last-Modified). A removal retry deletes only that object, otherwise only the claim. Without this, a re-enqueued identical prompt is deleted unrun.
4. **Token.** `run.Token` must be in the first `run.json`. p1-core adds `e.startToken` and one line in `writeRun`; p2-engine sets it around `createRun`. No signature changes.
5. `queuePublish` is called outside `queueReport`'s `SkipReport` test.
6. Downgrade notes go in `docs/OPERATIONS.md`, not `docs/MIGRATION.md`.

## REVISIT
- History Q2: the update starts removing old prompt copies.
- Sources Q1: an unremovable prompt no longer repeats nightly.
- Sources Q8: source writers can set harness flags.
- X4.1: re-enqueue to an unusable source asks first.
