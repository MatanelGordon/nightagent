# Review 2 — nemotron: Second opinion: are the high findings of round 1 really fixed?
Commit: f32f4ab   Scope: *.go (excl. vendor, testdata)

| # | Weight | Place | Finding | How to make it happen | Fix |
|---|---|---|---|---|---|
| nemotron-1 | HIGH | logschat_call.go:257, :334 | Model server error messages reach the browser without scrubbing in `failed()` and `stoppedEarly()`. The `failed()` handler sends `err.Error()` directly for non-`modelError` errors (network errors, JSON decode errors, context cancellation). `stoppedEarly()` returns `err.Error()` for non-`io.ErrUnexpectedEOF` errors. Only `part.Error` in streams is scrubbed (report_model.go:260). | 1. Configure a model server that returns invalid JSON on a non-streaming call. 2. Send a chat `action` call. 3. The JSON decode error from `readReply` reaches `failed()` and is sent to browser unsrubbed. Or: cancel the request context mid-stream; `scanner.Err()` reaches `stoppedEarly()` unsrubbed. | In `failed()`, scrub `err.Error()` with `events.scrubber().text()` before sending. In `stoppedEarly()`, scrub the `err.Error()` case. |
| nemotron-2 | MEDIUM | logschat_call.go:370-378 | `logChatLines.line()` ignores write/flush errors. If the client disconnects during a streamed answer, the server continues processing the model stream and calling `shown.add()` without knowing the connection is gone. The `logsBroken` pattern used for range streaming is not applied here. | 1. Start a streamed chat answer. 2. Close the browser tab/connection mid-stream. 3. Server keeps reading from model server and calling `out.line()` which fails silently. | Capture `err` from `o.w.Write` and `Flush`; if error and not context cancellation, stop processing and return. |
| nemotron-3 | LOW | scrub.go:88-94 | `plainBearer` keeps a bearer token without digits, no dots, and <16 chars (e.g., "Bearer my-secret"). The regex `(?i)(\bbearer\s+)[A-Za-z0-9._~+/=-]{8,}` matches it, but `plainBearer` returns true for "my-secret" (no digits, no dots, len<16), so it stays visible. A 15-char alphanumeric token with dashes is a plausible secret. | Set a setting value or env var to `Bearer my-secret-token` (15 chars, no digits). It appears in logs unsrubbed. | Raise `minPlainBearer` to 32, or require at least one digit/colon/slash in the value, or drop the `plainBearer` exception entirely (the generic `secretKey`/`secretName` patterns catch named secrets). |

## Checked and fine
- security-1: `logsRawPlaces` semaphore (4 slots) bounds concurrent raw requests; `logsRawAnswer` reads full text once before responding (logsread_http.go:164-210).
- security-2: `logRawHideLine`/`logRawHideJSON` in logsread_hide.go decode JSON first, then scrub decoded strings — secrets with `"` or `\` are hidden.
- security-3 (partial): `part.Error` in streams is scrubbed at report_model.go:260 (`events.scrubber().text(string(part.Error))`).
- security-4: `logReadHideState` scrubs step `Note` fields using `texts.fresh().text(p.Note)` (logsread_range.go:197-210).
- core-1: `maxTotalMB = 1 << 20` (1 TB) in config.go:361; `megabytes()` caps at `math.MaxInt64` (eventlog.go:186-190).
- nemotron-3: `logsRawAnswer` reads entire text before any write; no multi-part streaming (logsread_http.go:189-207).
- Scrubber reads environment only at open/configure and on settings change, not per-line (eventlog_secrets.go:50-58).
- Chat template secrets: `logChatPrompt` uses `hide.fresh().text()` on all browser-supplied fields (logschat.go:147-158).
- Private key hiding across lines works via `scrubber.inKey` state (scrub.go:120-145).
