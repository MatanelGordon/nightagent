# Review 2 — server: The Logs page on the server: API, range reader, digest, raw lines, downloads, the chat calls
Commit: f32f4ab482a10bb004990e1a836c43b5ed02e64d   Scope: `git diff d9df07d..HEAD -- logsapi.go 'logsread*.go' 'logsdigest*.go' 'logsdownload*.go' 'logschat*.go' templates/logs-chat.txt`, read whole, with report_model.go (send, readStream, newModelError) and harnessoutput.go where these call into them

I proved every finding with a scratch test, run against the read-only worktree through an overlay, so the worktree was not touched: `go test -mod=vendor -count=1 -overlay /private/tmp/claude-501/review-server/overlay.json -run 'TestReview' -v .` (file `/private/tmp/claude-501/review-server/zz_review_test.go`). The test names are given per finding. At this commit `TestReviewTimeAutumn` passes. It only shows a time. `TestReviewFollowPlain` passes too, because it only logs the bytes read. Every other `TestReview…` fails.

| # | Weight | Place | Finding | How to make it happen | Fix |
|---|---|---|---|---|---|
| server-1 | CRITICAL | logsdigest_copilot.go:267-272 (`logDigestHideHead`), :276-281 (`logDigestHideTail`); logsdigest.go:195-200 (`plain`), :264 (`called` keeps the input cut at 4,396) | The first part of a known secret can reach a session row, and through it the browser's SQLite and the model's results (A7, 6.7: "hidden in the whole line before it is cut"). The digest cuts the text to 300 + 4,096 shown characters, hides the secrets in that part, and then cuts the result to 300. Each `[hidden]` is shorter than the secret it replaces. So when known secrets fill most of the 4,396 characters, the hidden text is shorter than 300. The final cut then keeps the end of the window, where the head of the secret that the window split was never hidden, because only the whole value matches. Round 1 fixed the gap case (page-1, a secret after many blanks). The shrinking case is still open. `TestLogDigestSecrets` puts a single secret behind padding, so it cannot see this. The case needs a line whose start is mostly copies of a known secret, which is unlikely. Example: about 28 copies of one 150-character token (a JWT-style gateway token) on one line, with no gaps. | `TestReviewDigestShrinkRange`: `NIGHTAGENT_REVIEW_TOKEN` = `eyJ`+150 letters (153 characters). The step log holds one line `[stderr] ` + 29 copies of it. The range row's message is `[hidden]`×28 followed by **75 characters of the token**. `TestReviewDigestShrink` shows the same for `session.output`, `session.stderr`, `session.said` and the message and `input` of `session.tool_called`. | In `logDigestHideHead`, `plain` and `logDigestHideTail`: when the window cut the text and the hidden window has fewer than `limit` shown characters left, hide the whole text, or double the window until it does not. In `called`, keep `d.text(input)` (hidden and cut, so hiding it again changes nothing) instead of the unhidden 4,396-character head. Add the repeated-secret case to `TestLogDigestSecrets`. |
| server-2 | MEDIUM | logsread_http.go:85-87 (`logsStreamRange`); logsdownload.go:52-54 (`finish`, also used by the ZIP at logsdownload_zip.go:89) | A browser that goes away before the first 64 KB were sent produces an `error` record `request.failed` with `err: context canceled` and `status: 500`. Before the first flush, every error goes to `logsFailed`, and that function writes `request.failed` for anything that is neither a 400 nor a 404. `logsBroken` leaves out a client that went away, but only after the answer has begun. This happens whenever the operator presses **Stop**, or picks a new range, while the server is still reading. Two examples: a range that begins inside long sessions, where the part before `from` is read but not sent, and the first 64 KB of a download or ZIP. The Problems chip then shows an error that NightAgent did not have (events.md: "failed because of NightAgent or the share"). | `TestReviewRangeCanceledEarly`: a request whose context ends after the state line. `logsStreamRange` writes `request.failed` "A request of the Logs page failed: context canceled" `{status: 500, path: /api/logs/range}`. `logDownloadFile` does the same. | In `logsStreamRange` and in `logDownloadWriter.finish`, return without an answer or a record when `r.Context().Err() != nil`, before calling `logsFailed`. Add this case to `TestLogsAPIBroken`, with the request bound to the context it cancels. Today the test cancels a context that no request uses. |
| server-3 | MEDIUM | logsread_resume.go:31 with logsread_marks.go:95-114 (`attemptsBefore` from `scanned` 0); logsdigest_state.go:52-58 with logsread_resume.go:79-82; test logsread_follow_test.go:223-247 | Spec 7.2 (as changed in round 1) says that only after a restart does the reader "read the 4 MB before that row". It is not met in two ways. **(a)** After a restart, the first round behind an after counts the attempt lines by reading the whole step log up to the window. With ten sessions of 40 MB, the first Follow round after a restart reads about 400 MB of the share, against A21's "less than 10 MB" and "continues after a restart". `TestLogRangeFollowRestart` cannot catch this: its log is about 5 MB and its bound is 2 × 4 MB + 2 MB, which is above the whole file. **(b)** The digest state is not kept once the harness's plain output in the attempt passes 256 KB. `harnessOutput.plain` keeps up to 2 MB for a harness that writes no JSON (a custom harness command). So every Follow round of such a growing session takes the window path again, about 5 MB per round. Three such sessions break A21. | (a) `TestReviewRestartReadsAll`: one 40 MB session, a load, then the marks are forgotten as a restart does, and one line is added. The next round reads **40.0 MB**. (b) `TestReviewFollowPlain`: a 6 MB plain-text session. Each of three rounds that adds one line reads **5.3 MB**. | (a) Do not scan the prefix when the marks know nothing. Seed the attempt number from run.json instead: pass `step.Attempts` in `logReadPlan`, minus the attempt lines from the window start to the end of the log. Or amend 7.2 and A21 to allow one whole read per session after a restart. In either case, give `TestLogRangeFollowRestart` a log far above 10 MB, so that its bound means something. (b) Keep only the tail of `plain` in `logDigestState` that `explanation()` reads (its last line, or the last 256 KB), so that the state stays small. |
| server-4 | MEDIUM | logsread_raw.go:184-187 with logsdigest_copilot.go:197-203 (`piEnd`) | The full text (`view=text`) of a Pi `session.failed` row is "Finished". `logRawSession` digests a JSON line alone, with a fresh digest, and sends only a `session.failed` part through the window before it. But Pi's `agent_end` decides between failed and finished from `d.output.failure`, which the lines before it set. Alone, the line becomes `session.finished` part 0, which is found and returned. **Full text** in the details then contradicts the row, and the chat's `read` of that row tells the model that the session finished. | `TestReviewPiFailedRaw`: `testdata/harness/pi-limit.jsonl` as a step log. The range row is `Failed: 429: {"type":"rate_limit_error",…}`, and `logRaw(ref, "text")` gives `"Finished"`. | In `logRawSession`, send `session.finished` through `logRawWithBefore` too (`part.event != sessionFailed && part.event != sessionFinished`), or any row of an `agent_end` line. Add a Pi failure to `TestLogRaw`. |
| server-5 | LOW | logsread_session.go:167-172 | A step-log line above 32 MB counts as damaged even when it lies outside the range: before `from` (the part read for state but not sent) or at or after `to`. The reader never asks the time of a long line, although `.times` has it. The page then says "1 damaged line was skipped" for a range in which there is none. This is page-25 of round 1 (fixed for NightAgent's own records), still present in sessions. | `TestReviewLongLineBeforeRange`: lines "before" (0 s), 32 MB + 1 (1 s), "inside" (1 h). A range from 30 min gives the row "inside" with `damaged` 1. A range to 1 ms gives the row "before" with `damaged` 1. | For a long line, call `s.times.at(at, s.lines.offset, nil)`. End the source at `to` as for other lines, and count it only when `ms >= from` (without an after) or `at >= after.Offset` (with one). |
| server-6 | LOW | logsread_resume.go:55-61 (`goOn`) | `goOn` drops the rows that the last request made and did not send when their time is at or after this request's `to`, and stores a resume without them. The next request behind the same row then never gets them, so a row goes missing (A8). The page never makes `to` earlier behind the same after: Follow only sets it to open. So this happens only through the API, or through a later page that does. | `TestReviewResumeDropsRows`: one line with two tool calls at 10 s. Part 1 with `max_rows` 2 sends "Bash: one". Part 2 behind it with `to` 5 s sends nothing. Part 3 behind part 2's last row with an open end gives "later". "Bash: two" is lost: one read gives "first Bash: one Bash: two later". | Keep the dropped rows, for example in a `held` slice that `resumeHere` puts back in front of `s.rows`, so that the resume is the same whatever this request's `to` was. |

## Checked and fine
- Round 1 fixes in this scope, checked in the code and their tests:
  - security-1: raw takes one of four places; downloads take a long slot. Kept texts are checked against SameFile, size and mtime.
  - security-2: `logRawHideJSON` and `d.json` hide each text after decoding it.
  - security-3: `newModelError` and `readStream` hide before they cut.
  - security-4: the state line goes through `logReadHideState`.
  - security-6: a buffer is let go after a line above 1 MB.
  - security-7: unsafe step names are skipped in the reader, raw and the ZIP.
  - page-3: unreadable files are skipped and counted in the range, size and ZIP.
  - page-7: `TestLogDownloadGone` now uses a multi-MB range and asserts bytes and writes.
  - page-10, 11, 12 and 13: windowed times and calls, `quiet`, and the resume. `TestLogRangeTimesWindow`, `CallsWindow`, `FollowBefore` and `FollowQuiet` cover them, comparing parts with one read and bounding the bytes read. I read these tests but did not mutate the code to make them fail.
  - page-15: `logsBroken` after the first byte.
  - page-25: for app records only; see server-5 for sessions.
  - page-26: `http.NewResponseController` through `answerWriter`.
  - page-29: `logChatData`.
  - page-32: an error line first gives "stopped early".
  - nemotron-3: raw reads the whole text before it answers.
  - nemotron-4: least recently used eviction by `used`.
- Range order and limits:
  - The merge always sends the earliest row, with NightAgent first, then step, then run at equal times.
  - It stops exactly at `max_rows` and `max_bytes` (bytes per part, which the page sums the same way). `more_from` is the next row's time.
  - `last` keeps the after of a source that sent nothing.
  - Load from and Continue cannot send a row before the new `from`, because `more_from` is the minimum over unsent rows.
  - `TestLogRangeLimit` stops in 500 rows of one moment with limits of 1 to 499 and continues through the resume path.
- NightAgent's own records:
  - Files are chosen by the time in their name. Bisection only ever starts too early.
  - The source ends at the first record at or after `to`. With an after it reads from its offset, and a removed after-file goes on with the next one and notes it.
  - A half line in the newest file is not damaged and is not sent until it is complete.
- Step sessions:
  - A missing, locked or folder `.times` gives estimated times.
  - Times never go back inside one read or in `goOn`, because `last` is restored.
  - `nothingNew` reads nothing when there is no new newline.
  - A cut connection leads to the window path, not to the resume, so no row is lost.
  - Marks are copied per request, so concurrent requests only cost speed.
- `parseLogRef`, `logsAfter` and `logsSources`:
  - Only known runs, safe names and chosen sources are accepted.
  - Unknown parameters, repeated parameters, wrong dates and `to <= from` all give 400.
  - An autumn time without a zone is read as the first of the two.
- Raw:
  - Only a line that begins at the ref is read: a byte before it must be a newline, and a long line is a 404.
  - Parts and `next` count characters and never cut one. A download is read once before its headers. A removed file gives 404.
- Downloads:
  - The first line says that the file is complete only with its last line, and the last line gives the rows, the damaged lines and the note. The text format marks `≈`.
  - The ZIP's records filter on the parsed `run`, and its session lines are hidden. The private-key state carries across lines.
  - `README.txt` names what was cut, removed, unreadable, longer than 32 MB, or has an unsafe name. Nothing is written to the disk.
- Chat calls:
  - L, R and the limit follow 9.3: 11,800 at the default, 5,800 at 8,000, and off below 8,000.
  - Tokens are counted with `/tokenize` messages, then text plus 200, then an estimate plus a quarter, which is remembered per settings value.
  - A call above the limit and a "too long" from the server both give 413.
  - A server that refuses `response_format` gets the call again without it, and this is remembered until a settings change.
  - An action behind `<think>` is read, and broken or cut-off JSON gives `problem`.
  - The answer streams `delta.content` only, takes usage from the chunks, and sends one "stopped early" for an error line, a missing `[DONE]`, `length` or a broken connection.
  - `ctx` cancels `/tokenize` and the call, and `TestLogChatStream` asserts within a second.
  - One call at a time across all tabs, with 409 at once.
  - The template is filled in one pass, so text cannot inject braces, and the `<results>` tags are neutralised.
  - `chat.answered` adds the answer call, and the question is never in a record.
- File sizes are all below 800 lines. The largest is logschat_test.go with 776.
