# Return: the stand-ins are not done yet — fix these defects

Your first iteration (commits 5a23261, abf809f) left fake-vllm incomplete. Its tests passed only because they did not check these points. The brief below still holds in full; fix every item, and add a test for each to `logsfixtures_test.go`, written first and seen failing.

IMPORTANT: `HANDOFF.md` at the root is a file of the project. Your first iteration overwrote it and then deleted it; the coordinator restored it in commit "chore: restore the project's HANDOFF.md". Never touch `HANDOFF.md`. Your own handoff file is `WORKER-HANDOFF.md`.

## Defects
1. **Server-sent events are malformed.** Every streamed chunk must be written as `data: <json>\n\n` — the reasoning chunks, every content chunk, the finish chunk, the usage chunk and the error line (`data: {"error":{…}}`). Today they are bare JSON lines. Write one helper `sendEvent(w, flusher, value)` and use it everywhere. Test: every non-empty line of a stream begins with `data: `.
2. **The scripted `Why did` path is missing** (it is a placeholder comment that always answers). Implement it as the brief says: count the lines that begin with `- ` between the line `WORK SO FAR` and the line `<results>` in the **whole user message** (not in the extracted question); 0 → `load` with `target` `<run>/<step>` from the `RUNS ` and `FAILED [#` lines of the message; 1 → the given `sql`; 2 → `read` with the `id` of the first data row of the ` | ` table inside `<results>…</results>` (find the column named `id` in the header line); 3+ → `answer`. Test all four stages with a message shaped like the template of spec section 9.5.
3. **The answer text is wrong.** For a `Why did` question the id comes from the line of WORK SO FAR that begins with `- read ` (its next word); the text is `The step failed because a command failed, see [#<id>].` Without such a line the text is exactly `I could not find it.` — never a link around it.
4. **THINK** must put `<think>Let me look.</think>` before the content of every non-streamed reply (action, notes, other), and send two reasoning chunks (`delta.reasoning_content` and `delta.reasoning`) first in a stream.
5. **NO_SCHEMA retry.** The client then sends the same action call without `response_format`. A request is an **action** call when it has `response_format`, or when its message contains `Reply with one JSON object with the keys note, action` (the action task text of spec 9.5). Without the schema it still gets the action JSON (as plain text, after `<think>…</think>` when THINK). Today it gets the report text.
6. **Usage numbers are fake.** `prompt_tokens` must be P (the count of rule 1 of the brief), `completion_tokens` C = `(len(content)+2)/3` of what was sent, in replies and in the stream's usage chunk. No placeholder 100.
7. **SLOW.** A non-streamed reply waits 30 seconds (stop at once when the client goes away). A streamed answer sends one word every 500 ms for 60 seconds (repeat the words of the answer until 60 s are over). Test: a client that cancels after 300 ms sees the server's handler end within a second (e.g. `/calls` answers and the process is still fine; or measure that the response body read ends promptly).
8. `/tokenize` must report `max_model_len` = the `-window` value, or 32768 when it is 0.
9. Remove the duplicated stream loops: one function builds the chunks for the answer, the words (DROP, ERROR_LINE, SLOW) only change how many and how fast.
10. fake-claude: use one regexp `\[(TOOL|TOOLFAIL):([^\]]+)\]` with `FindAllStringSubmatch` (already in prompt order) instead of two regexps and a hand-written sort.

## Done when
- `make fixtures && go test -mod=vendor -count=1 -run 'TestFakeModel|TestFakeClaudeTools' .` passes with tests for items 1–8.
- `make test` passes; `gofmt -l testdata logsfixtures_test.go` prints nothing.
- `git diff --name-only ca57be2..HEAD` lists only `testdata/fake-claude/main.go`, `testdata/fake-vllm/*`, `logsfixtures_test.go`.

---

# Task: new words for the two test stand-in programs (fake-claude, fake-vllm)

You are an autonomous coding subagent working in an isolated git worktree:
`~/Desktop/Projects/_worktrees/.wt-nightagent-logs/standins`.
Implement this end to end. Do not ask questions — if something is ambiguous, pick the most conventional option, proceed, and note the choice in your report.

FIRST: if `WORKER-HANDOFF.md` exists at the worktree root, read it and continue from its NEXT line.

## Context
NightAgent is a Go service. Tests use two small stand-in programs, built by `make fixtures` into `build/`:
- `testdata/fake-claude/main.go` pretends to be Claude Code (prints stream-json lines). Read it first.
- `testdata/fake-vllm/main.go` pretends to be a vLLM model server. Read it first.
The existing words and flags (`[BUDGET:n]`, `[FAIL]`, `[HANG]`, `[LONG]`, `[SLEEP:2s]`, `[HTML]`, `-address`, `-invalid`, the "Return only a JSON object" reply, `/tokenize` with `{"prompt"}`) MUST keep their exact meaning: old tests, `scripts/e2e.cjs` and `testdata/offline-check.sh` use them.
Background (read-only, do not edit): `.plan/app-logs/spec.md` sections 9.2 to 9.6, `.plan/app-logs/tests.md` section 2 ("Words that steer the stand-in programs") and the row `TestFakeModel`/`TestFakeClaudeTools` in section 4.

## Scope — what you own
You may create/modify ONLY:
- `testdata/fake-claude/main.go`
- `testdata/fake-vllm/main.go` (you may split it into several files in `testdata/fake-vllm/`)
- `logsfixtures_test.go` (new; only the tests `TestFakeModel` and `TestFakeClaudeTools`)
- `WORKER-HANDOFF.md` (worktree root; delete it in your last iteration)
- `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/standins.md` (your status file)

## Off-limits
Everything else. Another agent is changing most Go files of the root package right now. Do not edit any other `.go` file,
the `Makefile`, `scripts/`, `web/`, `docs/`, `.plan/` (except your status file).

## What to build

### fake-claude: two new words, after `-p` in the prompt
- `[TOOL:<command>]` — before the final `result` line, print two lines exactly like Claude Code's stream-json:
  1. `{"type":"assistant","session_id":S,"message":{"content":[{"type":"tool_use","id":"toolu_fake_<n>","name":"Bash","input":{"command":"<command>","description":"Run <command>"}}]}}`
  2. `{"type":"user","session_id":S,"message":{"content":[{"type":"tool_result","tool_use_id":"toolu_fake_<n>","content":"fake output of <command>","is_error":false}]}}`
- `[TOOLFAIL:<command>]` — the same two lines, but the result has `"is_error":true` and `"content":"Exit code 1\nfake error of <command>"`.
- Several words in one prompt give one pair each, in the order they appear; `<n>` counts 1, 2, 3… The command does NOT run.
- These words do not change the exit code or the final result line (unless `[FAIL]` etc. also appear, which keep their meaning).

### fake-vllm: vLLM-like behaviour for the log chat
1. `/tokenize` also accepts `{"messages":[{"role":"user","content":"…"}]}` (vLLM's chat form). Count = sum over messages of `(len(content)+2)/3`, plus 8 per message for the chat template. Reply `{"count":N,"max_model_len":W}` (W = `-window`, or 32768).
   The old `{"prompt":"…"}` form keeps `(len+2)/3` exactly.
2. New flag `-window n` (default 0 = no limit). For `/v1/chat/completions`, if the messages' count (as in 1) plus `max_tokens` is above n, answer HTTP 400 with
   `{"object":"error","message":"This model's maximum context length is n tokens. However, you requested M tokens (P in the messages, K in the completion). Please reduce the length of the messages or completion.","type":"BadRequestError","param":null,"code":400}`.
3. The **question**: if the user message contains a line `QUESTION`, the question is the text after that line up to the next line `WORK SO FAR`; otherwise the whole message. All words below are looked for in the question only.
4. Words in the question:
   - `NO_SCHEMA`: a request with `response_format` gets HTTP 400 `{"object":"error","message":"response_format json_schema is not supported by this server","type":"BadRequestError","param":null,"code":400}`. The same request without `response_format` is answered normally, with the JSON as plain text.
   - `THINK`: the plain-text answer begins with `<think>Let me look.</think>` before the JSON or text; in a stream, first send two chunks with `delta.reasoning_content` (and also `delta.reasoning`), which a client must ignore.
   - `BROKEN_JSON`: an action reply is `{"note": "cut` (not valid JSON).
   - `BAD_SQL`: an action reply is `{"note":"","action":"sql","sql":"selec * fro logs","target":"","question":""}`.
   - `LOOP`: every action reply is `{"note":"again","action":"sql","sql":"select count(*) from logs","target":"","question":""}`.
   - `TOO_LONG`: the reply is cut: `finish_reason` is `"length"` and the content is `{"note":"this reply was cut at its limi`.
   - `SLOW`: a streamed answer sends one word every 500 ms for 60 seconds; a non-streamed reply waits 30 s. Both stop at once when the client closes the connection (watch `r.Context().Done()`).
   - `DROP`: a streamed answer sends three words and then closes the connection without `data: [DONE]`.
   - `NO_USAGE`: no `usage` anywhere (neither in the JSON reply nor in the stream).
   - `ERROR_LINE`: a streamed answer sends two words, then `data: {"error":{"message":"internal server error","type":"InternalServerError","code":500}}` and ends.
5. Kinds of calls (from the request):
   - **action**: the request has `response_format` (and no `stream`). Reply JSON `{"note","action","sql","target","question"}` (all five keys, unused ones `""`) as the message content.
     Default action: `{"note":"I know enough.","action":"answer","sql":"","target":"","question":""}`.
     **Scripted path** when the question begins with `Why did`: count the lookups already done = the number of lines that begin with `- ` between the lines `WORK SO FAR` and `<results>`.
       0 → `load`, `target` = `<run>/<step>`: run = the first word after `RUNS ` in the overview line (up to `:`), step = the word after `]` in the line that begins with `FAILED [#` (e.g. `FAILED [#1204] 02a-refactor.md 21:04 …` → `02a-refactor.md`).
       1 → `sql`, `sql` = `select id, time, message from logs where event = 'session.tool_failed' and step = '<step>' order by ts, id limit 40`.
       2 → `read`, `target` = the `id` of the first data row inside `<results>…</results>`. Rows are lines with columns separated by ` | `; the first line is the header; find the column named `id`.
       3 or more → `answer`.
   - **notes**: no `response_format`, and the message contains `Read the rows in <results>`. Reply the text `The rows show a failed command [#<first id in results>].` or `nothing` if there are no rows.
   - **answer**: `"stream": true`. Stream SSE like vLLM: one `data: {"id":"…","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":"<word> "},"finish_reason":null}]}` per word, then a chunk with `"finish_reason":"stop"` and empty delta, then — when `stream_options.include_usage` is true and not `NO_USAGE` — `data: {"choices":[],"usage":{"prompt_tokens":P,"completion_tokens":C,"total_tokens":P+C}}`, then `data: [DONE]`. Header `Content-Type: text/event-stream`. Flush after each line.
     The answer text for a `Why did` question names the read row: `The step failed because a command failed, see [#<id>].` where id is the `target` of the `read` line in WORK SO FAR if present; otherwise `I could not find it.`
   - Anything else (the reports): exactly today's behaviour.
6. Non-streamed replies get `"finish_reason":"stop"` (or `length`) and, unless `NO_USAGE`, `"usage":{"prompt_tokens":P,"completion_tokens":C,"total_tokens":…}` with P from rule 1 and C = `(len(content)+2)/3`.
7. `GET /calls` returns a JSON array of every chat request received so far, in order: `{"kind":"action|notes|answer|other","tokens":P,"max_tokens":…,"has_schema":bool,"stream":bool,"body":<the request JSON as an object>}`. `DELETE /calls` empties it. Guard it with a mutex.

### Tests in `logsfixtures_test.go` (package main, the root package)
- `TestFakeModel`: start `build/fake-vllm -address 127.0.0.1:<free port> -window 3000` as a subprocess (find a free port by listening on `127.0.0.1:0` and closing; wait until it answers), and check every rule above with plain `net/http`: each word; a prompt above `-window` gives 400 with that message; `/tokenize` both forms; a stream ends with a usage chunk whose `choices` is empty, then `data: [DONE]`; `response_format` refused with `NO_SCHEMA`; the scripted `Why did` path gives load, sql, read, answer for the four stages; `/calls` lists them. Kill the process at the end (`t.Cleanup`).
- `TestFakeClaudeTools`: run `build/fake-claude -p "[TOOL:npm test] [TOOLFAIL:npm run lint] done"` with `FAKE_CLAUDE_STATE` set to `t.TempDir()`; decode every stdout line as JSON; check the tool_use/tool_result pairs, ids, `is_error`, order, and that the last line is the success `result`.
- Skip with `t.Skip` if the binary does not exist (it is built by `make fixtures`, which `make test` runs first). Never call `t.Parallel`.

## Acceptance criteria
1. `make fixtures && go test -mod=vendor -count=1 -run 'TestFakeModel|TestFakeClaudeTools' .` passes.
2. `make test` passes (all old tests unchanged).
3. `gofmt -l testdata logsfixtures_test.go` prints nothing; `go vet ./testdata/...` passes.
4. `git diff --name-only HEAD~0` at the end, and `git log` of your branch, touch only your Scope.

## Environment
- Use the system `go` (1.27.5). `go.mod` is Go 1.21 language level: no range-over-int, no range-over-func, no `slices`/`maps` packages beyond what Go 1.21 has. No new dependency; GOPROXY is off.
- `make test` takes about 75 seconds.

## Commit
Commit after each step that leaves tests green, with the neutral author:
```bash
git add -A && GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "test: <description>"
```
Finish with no uncommitted changes.

## Iterations and WORKER-HANDOFF.md
Work in slices. When you have used most of your budget, or after each finished part, overwrite `WORKER-HANDOFF.md` (never append) with:
```
# OBJECTIVE (verbatim)
New words for fake-claude and fake-vllm as in .plan/app-logs/prompts/standins.md
# DONE      — with commit shas and test output
# NEXT      — the single next action
# BLOCKED   — what stopped you
# DECISIONS — assumptions made
```
and commit it. In the final iteration, when everything passes, delete `WORKER-HANDOFF.md` and commit.

## Progress reporting (required)
Overwrite `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/standins.md` when you start, after each step, and at the end (under 20 lines):
```
# standins
STARTED: <HH:MM>
STATUS: RUNNING | DONE | PARTIAL | BLOCKED
STEP: <now>
CHANGED: <paths>
TESTS: <command> -> pass|fail
NOTES:
- <decisions>
```

## Output contract
Do not echo file contents, diffs or logs. Your FINAL message must be under 200 words:
```
STATUS: DONE | PARTIAL | BLOCKED
CHANGED: <paths>
TESTS: <command> -> pass|fail (N passed)
NOTES: <=3 bullets
BLOCKED: <omit unless STATUS != DONE>
```
