# Task: worker `page-chat` of the app-logs plan — the model finds the answer with few tokens, and nothing it says is taken for more than it is (wave 3)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-chat`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

**Your brief:** `page-chat` in `.plan/app-logs/workers.md`. Read spec 4 (F6, F7), 9 (all), 11 (the chat), 12; the browser contract in plan.md; **plan.md Amendments, "text parts of a chat call"** (the ` | ` table of `{results}` and the `- ` lines of `{work}`, which the stand-in `testdata/fake-vllm` relies on); `tests.md` section 4 / `page-chat`, section 5 (row `chat`) and section 6 (the ten questions). Read the code that exists: `logsapi.go` (page-frame: the chat route and limits), the stubs `logschat.go` (keep `logChatStatus`), `templates/logs-chat.txt`, `web/logs-chat.js`, `web/logs-chat.css`, `eventslogs.go`; `report*.go` (`reportModel.send`, `modelCall`, `modelReply`, `modelError`: the one way to call the model server, with streaming and `reasoning_effort`); `testdata/fake-vllm/*.go` (its words, `-window`, the scripted `Why did` path, `GET /calls`); `web/logs.js`, `web/logs-db.js`.

**Ports:** {PORT} to {PORT9}. At most two workers run browser tests on this machine at once; run your browser part only when you need it.

## Scope — what you own
`logschat.go` (and `logschat_*.go` if it passes ~450 lines), `templates/logs-chat.txt`, `web/logs-chat.js`, `web/logs-chat.css`, `eventslogs.go` (add `chat.answered`, `chat.failed` to the registry as `events.md` section 6 says — the registry then has 71), `logschat_test.go`, `scripts/e2e-logs-chat.cjs`, `scripts/logs-chat-check.cjs` (the ten questions of tests.md section 6 against a real vLLM, run by hand); your status file (slug `page-chat`).

## Off-limits
`web/logs.js`, `web/logs-db.js`, `web/logs-worker.js`, `web/logs.css`, `logsapi.go`, `report*.go` (frozen: mark a needed change `CONTRACT` with the exact change), `web/logs-range.js`, `web/logs-list*` (page-list), `web/logs-sql*`, `web/logs-sqlite.js` (page-sql), `logsread*.go`, `logsdigest*.go`, `logsdownload*.go` (page-reader), `docs/**`, `Makefile`, everything else.

## Acceptance criteria
1. `make test-only TESTS="TestLogChat TestEveryEvent"` passes with every case of tests.md section 4 / page-chat (`TestLogChatCall`, `TestLogChatBudget`, `TestLogChatOne`, `TestLogChatStream`, `TestLogChatSchema`, `TestLogChatTemplate`, `TestLogChatSecrets`) and the two C rows of section 3.
2. `make e2e-logs PART=chat` passes with every step of the `chat` row of tests.md section 5 at 1440 and 390 px, by keyboard, without console errors: A16 (`load`, `sql`, `read`, `answer`, the right row linked, no call above the limit of 9.3 also at `chat_context` 8,000 and with 12 lookups, never more than 16 calls), A17 (each fake-vllm word ends as 9.4 says), A18, A19 (Stop within a second), A25 (a new range mid-question: nothing of the old range is sent afterwards), a second tab, no model set, a question that waits for a long SQL query.
3. Log text never becomes HTML or an instruction: the answer renderer handles paragraphs, lists, bold, code and tables only; links, images and HTML are plain text.
4. `make test` passes; `logschat.go` reaches 85 % statement coverage.
