# Handoff: build Nocturne end to end

You are building **Nocturne**, a self-hosted overnight runner for Claude Code prompts. Build the whole thing, test it thoroughly, and finish by handing over **one zip file** that installs and runs on a Linux VM with **no internet access at all**.

Work autonomously. Don't stop to ask questions. When something is ambiguous, pick the most reasonable option, make it configurable when you can, and write the choice down in `docs/DECISIONS.md`.

---

## 1. What it is, in one paragraph

Before leaving work, the user drops prompt files (`.md`) into a shared folder. At a scheduled time, a Linux VM runs them through the **Claude Code CLI**: in sequence or in parallel, depending on the file names. When Claude hits its token/budget limit, Nocturne waits, retries every few minutes, and **resumes the same Claude session** so no work is lost. When each prompt finishes, an internal **vLLM** model (small, 20–30B parameters, 50k–100k token window) summarizes Claude's output in chunks and Nocturne renders a **beautiful HTML report**. A web UI shows live progress, lets the user edit prompts and settings, and serves the reports. Everything runs offline inside a closed network.

## 2. Hard requirements

1. **Fully offline at runtime.** No CDNs, no Google Fonts, no telemetry, no update checks, no outbound calls except to the configured vLLM URL and whatever the `claude` CLI itself does. Every font, script, style and icon is bundled.
2. **Installable offline from the zip alone.** No `pip install`, `npm install` or `go get` on the target machine. Prefer a **single static Go binary** (`CGO_ENABLED=0`) with the web UI embedded (`embed.FS`). Build for `linux/amd64` and `linux/arm64`.
3. **Rebuildable offline.** Include the full source with dependencies vendored (`go mod vendor`) and the built frontend assets, so the user can change code and rebuild inside the network with only Go installed. If the frontend needs Node to rebuild, say so in the docs. The shipped binary must never need it.
4. **Fully configurable.** Every path, time, limit, pattern, command and template described below lives in one config file. Environment variables override the file, and the Settings page edits the file. Nothing important is hard-coded.
5. **Beautiful and smooth.** This is a product, not an admin panel. See §8 and §9.
6. **Well tested.** Unit, integration and end-to-end tests, plus an offline install test in a network-isolated container. See §11.

## 3. Folder layout (all configurable)

```
<share>/inbox/        user drops prompts here
<share>/results/<run-id>/<name>.md       Claude's raw final answer, one per prompt
<share>/results/<run-id>/.state/          session ids, stream logs, event log (hidden)
<share>/responses/<run-id>/<name>.html    HTML report per prompt
<share>/responses/<run-id>/index.html     overview of the night
<share>/archive/<run-id>/                 snapshot of the prompts that run used
```

- `run-id` = start date and time, e.g. `2026-12-14_1700`.
- When a run starts, **snapshot** the inbox into `archive/<run-id>/` and run from the snapshot. The user can keep editing the inbox for tomorrow.
- Clearing the inbox after a snapshot must be configurable: keep, move or copy. Default: move.

## 4. Prompt files and ordering

- Name pattern (configurable regex): `^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$`
  - The number is the order within a chain.
  - The letter is the chain id. No letter = the default chain.
  - The rest is a readable slug.
  - Examples: `1.md`, `2.md` → one chain. `1a-add-pagination.md` and `2a-write-tests.md` → chain a. `1b-…` and `2b-…` → chain b.
- Steps in a chain run **in order**. Chains run **in parallel**, up to `max_parallel_chains`.
- Files that don't match the pattern are skipped and shown in the UI as "ignored" with the reason.
- **Optional YAML front matter** in a prompt overrides settings for that step: `workdir`, `repo`, `model`, `extra_args`, `timeout`, `max_retries`, `skip_report`. Document every field.
- A duplicate number in the same chain is a validation error shown in the UI before the run, not a crash.

## 5. Running a step

- The command is a configurable template. Default:
  `claude -p {prompt} --output-format stream-json --verbose --append-system-prompt {night_note}`
  - Optional extras through config: `--model`, `--dangerously-skip-permissions` or `--permission-mode`, and anything else.
  - If `claude --help` is available in your environment, check the flags against it. Either way, keep the command fully templated so the user can fix it in the network without rebuilding.
- **Night note** (configurable text, appended to every run): Claude is running unattended overnight. Don't ask questions. Commit work to the current branch. End with a `## Summary` section covering what it did, why, and anything left undone or uncertain.
- Stream the CLI's output **live** to a log file and to the UI over SSE.
- Save the **session id** as soon as it appears in the stream, before the step finishes.
- Per-step timeout (configurable). Kill the whole process group on timeout or cancel.
- General rules, git notes and configuration notes for Claude belong in `~/.claude/CLAUDE.md` on the VM, not in Nocturne. Ship a **template** of that file in the zip and mention it in the docs.

## 6. Budget limits and failures

- **Budget/limit error** = matches any of a configurable list of patterns: regexes over stderr, the result text and the error subtype, plus exit codes. Ship sensible defaults: usage limit reached, rate limit, 429, quota, budget, overloaded.
  - Set the step to `waiting_for_budget`.
  - **Retry every `budget_retry_minutes` (default 5), with no limit by default.** Optional cut-off time is configurable.
  - Retry with `--resume <session_id>` and a configurable "continue where you left off" prompt. If resuming fails because the session is gone, start fresh and say so in the log.
  - Count waits and attempts; the report uses them.
- **Any other error**: retry up to `max_retries` (default 3) with a short backoff, then mark `failed`.
  - A failed step **stops the rest of its chain**: the remaining steps are marked `skipped`. Other chains keep going.
- **Stop starting new steps after** a configurable time (e.g. 07:30). Running steps may finish. Unstarted ones are marked `not_started` and can be re-queued from the UI.
- **Crash-safe.** Keep run state on disk (SQLite through a pure-Go driver, or JSON with atomic writes). If the service restarts mid-night, it picks up where it was, resuming sessions where possible.
- **Manual controls** in the UI: Run now, pause or resume the whole run, cancel a step, retry a step, re-run a chain from a step.

## 7. Git worktrees

- Configurable per repo (front matter `repo`, or a global default repo).
- Each chain gets **its own git worktree** on a new branch. The pattern is configurable; default `night/{date}/chain-{chain}`. The branch is created from a configurable base branch.
- Steps in a chain share the worktree, so step 2 sees step 1's work.
- **Never push.** This is on by default and can be turned off.
- Worktree cleanup policy is configurable: keep, or remove after N days.
- Prompts with no repo just run in their `workdir`.
- After each step, record the commits and diff stats (files changed, +/−) for the report.

## 8. The HTML report (vLLM)

**Connection:** environment variables `VLLM_URL`, `VLLM_TOKEN`, `VLLM_MODEL`, using the OpenAI-compatible `/v1/chat/completions` endpoint. These can also be set in config; the env vars win.

Also configurable:
- context window size (default 64k)
- reserved output tokens
- temperature
- request timeout
- how many report jobs run at once (default 1)
- tokenizer: use vLLM's `/tokenize` endpoint when it exists, otherwise estimate with a configurable characters-per-token ratio

**Pipeline (map → reduce → render):**

1. **Split** Claude's full output (the final result plus the meaningful parts of the stream) into chunks that fit the window, leaving room for the prompt and the answer. Split on paragraph and section boundaries.
2. **Map:** summarize each chunk with a configurable prompt template.
3. **Reduce:** if the summaries together are still too big, summarize them again, recursively, until they fit.
4. **Final pass:** ask the model for **structured JSON**, not raw HTML. Small models write unreliable HTML. Validate it against a schema; on failure, retry with the error message, then fall back to rendering the plain summary. Schema:
   - `title`
   - `tldr`
   - `decisions[]`: each with `what` and `why`
   - `needs_attention[]`
   - `left_undone[]`
   - `notes`
5. **Render** with Nocturne's own HTML template. Facts Nocturne knows itself come from its own records, never from the model:
   - timeline of working and waiting periods
   - start and finish times
   - retries and budget waits
   - branch, commits, diff stats
   - session id and prompt path
6. Write a self-contained `.html` file with fonts and CSS inlined, so it opens straight from the share folder.

Also:
- After each step, write and update `index.html` for the night, with a card per prompt and its status.
- All prompt templates and the report HTML template are editable files on disk, referenced from config.
- A "Regenerate report" button in the UI.
- If vLLM is down, queue the report and retry. Never block the Claude runs.

**Report design** (the mockup is the reference, §9):
- light page with a dark "TL;DR" band
- "How the night went" timeline bar from start to end time: indigo = working, striped amber = usage-limit wait, grey = next step
- two cards side by side: "Why it was done this way" and "Needs your eyes" (amber tint)
- "What changed" file list with +/− counts
- right rail with run facts and buttons: Open diff, Raw Claude output, Rerun this step
- footer naming the model and how many chunk passes were used

## 9. Web UI

**Look:** a night theme.
- Dark navy ground (`#0E1022`), panels `#161936`, borders `#272B50`, text `#ECEDF6`, muted `#A3A7C7`.
- One warm amber accent (`#F2B84B`) like lamplight, indigo (`#8B8FFF`) as secondary, green (`#4FD18B`) for healthy states.
- These colours are the first design. The built-in palette now is in `web/src/tokens.css`, and `themes/dusk.css` keeps the earlier look.
- Fonts: **Inter** for body, **Space Grotesk** for headings, **JetBrains Mono** for paths and code. All self-hosted woff2 files under the OFL license; include the license files.
- A crescent-moon logo mark drawn as inline SVG.
- Calm, generous spacing, rounded 10–12px corners, no gradient washes, no emoji.
- Smooth but subtle transitions.
- Must work well at laptop widths and stay usable on a phone.
- Accessible: real buttons, inputs and labels, visible focus, text contrast of at least 4.5:1.

**Mockups:** https://claude.ai/artifact/Eq1q15waZptrm3sJeK1gYs
They show the morning report, the shared folder, and the Settings page. If you can't open the link, the descriptions in this file are enough.

**Pages:**
1. **Tonight**
   - a live board: each chain as a lane of step cards, with status, elapsed time, waiting-for-budget countdown to the next retry, and the attempt count
   - a "next run in …" strip
   - Run now / Pause / Resume
2. **Runs:** history of nights with counts (done, failed, skipped, budget wait time) and a link to each night's index.
3. **Run detail / step detail:** live log over SSE (auto-scroll with a pause toggle), the step timeline, retries, session id, and buttons for cancel, retry, re-run chain from here, regenerate report.
4. **Prompts:** the inbox as chains (lanes) previewed exactly as they will run.
   - create, edit (markdown editor with preview), rename, delete and reorder
   - reordering renames the files
   - validation errors shown inline
5. **Responses:** browse nights and open the HTML reports. Also serve raw `results/` files.
6. **Settings:** every config option grouped into Schedule, Budget & retries, Chains & git, Claude Code, Report model (vLLM), Folders, Server. Also:
   - mark which values come from environment variables; those are read-only in the UI
   - mask the token
   - "Test Claude" button: runs a tiny prompt and shows the result
   - "Test vLLM connection" button: shows model name and latency
   - validate on save and write the config file atomically

**Server:**
- configurable bind address and port (default `0.0.0.0:8080`)
- optional basic auth
- optional base path for a reverse proxy
- `/healthz`
- JSON API used by the UI, documented in `docs/API.md`

## 10. Configuration

- One file: `nocturne.yaml`. Every key is documented with comments in a shipped `nocturne.example.yaml`.
- Every key can be overridden by an env var: `NOCTURNE_<SECTION>_<KEY>`, plus the `VLLM_*` variables above.
- The CLI:
  - `nocturne serve`
  - `nocturne run-now`
  - `nocturne validate` (checks config and inbox)
  - `nocturne doctor` (checks that `claude` is on PATH, git, folder permissions, vLLM reachable, timezone)
  - `nocturne version`
- Timezone is configurable. Default `Asia/Jerusalem`, default nights Sunday–Thursday at 17:00.

## 11. Testing (must be thorough and must pass)

- **Unit:**
  - name parsing and front matter
  - chain/DAG building
  - scheduler window logic, including DST and midnight crossing
  - error classification
  - retry/backoff
  - token budgeting and chunking
  - JSON schema validation and fallback
  - config loading with env overrides
- **Fakes, shipped in `testdata/` and usable by the user too:**
  - **`fake-claude`**: a script or binary that mimics the CLI's stream-json output and session ids. Driven by markers in the prompt: succeed; hit the budget limit N times then succeed; fail; hang; produce very long output.
  - **`fake-vllm`**: a small OpenAI-compatible server returning deterministic summaries and valid or invalid JSON on demand, plus `/tokenize`.
- **Integration:** a full night with fakes covering every case:
  - two parallel chains
  - budget waits with resume (the retry interval shortened by config for tests)
  - a failure that skips the rest of its chain while the other chain finishes
  - crash and restart mid-run
  - the stop-after time
  - worktrees and branches created on a temp git repo
  - reports and index generated
- **End-to-end UI:** Playwright, run against the real binary with fakes:
  - every page loads with no console errors
  - live log updates
  - editing and reordering prompts
  - saving settings
  - opening a report
- Take screenshots of every page and of a report at desktop and phone width, look at them, and fix anything that looks off.
- **Offline acceptance:** in a container with `--network none`, unzip the deliverable, install it with the shipped script, run `nocturne doctor` and a full night with the fakes, and confirm reports render with fonts. Also confirm with a request log or a blocked network that the UI makes **zero** external requests.
- Put CI-style commands in a `Makefile`: `make test`, `make e2e`, `make offline-check`, `make dist`.

## 12. Deliverable: one zip

`nocturne-<version>.zip` containing:

```
bin/nocturne-linux-amd64
bin/nocturne-linux-arm64
nocturne.example.yaml           fully commented
install.sh                      offline install: copies binary, creates folders and a service user, installs systemd unit; idempotent
uninstall.sh
systemd/nocturne.service
templates/                      report HTML, summarizer prompts, night note, continue prompt (all editable)
claude/CLAUDE.md.template       starting point for the VM's global rules (git usage, worktree etiquette, config notes)
examples/inbox/                 sample prompts showing chains and front matter
testdata/                       fake-claude, fake-vllm, sample night
src/                            full source, vendored deps, built UI assets, Makefile
docs/
  README.md                     what it is, quick start in 5 commands, screenshots
  CONFIG.md                     every option
  OPERATIONS.md                 install, upgrade, logs, backup, troubleshooting, adapting to a new network
  API.md
  DECISIONS.md
  screenshots/
CHANGELOG.md
LICENSES/                       third-party and font licenses
SHA256SUMS
```

## 13. Definition of done

- [ ] `make test`, `make e2e` and `make offline-check` all pass. Say how many tests ran.
- [ ] A full simulated night works end to end with the fakes: parallel chains, budget wait and resume, failure isolation, restart recovery, reports.
- [ ] The UI makes zero external network requests, and all fonts and assets are bundled.
- [ ] Every setting is documented and works from the file, env vars and the Settings page.
- [ ] Screenshots reviewed; the UI and reports look polished at desktop and phone width.
- [ ] The zip installs and runs in a fresh, network-isolated Linux container using only its own contents.
- [ ] Final message: the zip, a short summary, the test results, any known limitations, and the first three things to configure inside the closed network (the `claude` command template, the budget error patterns, the `VLLM_*` variables).
