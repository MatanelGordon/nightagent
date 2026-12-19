# Task: worker `recorder` — record the four real agent programs making one tool call that works and one that fails

You are an autonomous coding subagent in an isolated git worktree: `~/Desktop/Projects/_worktrees/.wt-nightagent-logs/recorder` (branch `sa/recorder`). Work only there. Do not ask questions; choose, go on, and name the choice in the report.

## Context
This is step 2 of `page-samples` in `.plan/app-logs/workers.md`; read plan.md "Tool calls in samples" first. Today `testdata/harness/` holds eight samples (`claude.jsonl`, `codex.jsonl`, `copilot.jsonl`, `pi.jsonl` and their `-limit` twins) with no tool calls. The Logs page will turn session lines into rows (`events.md` section 9), and needs real lines of each program for a tool call that works and one that fails.

Everything needed already exists from an earlier piece of work:
- `.plan/harness/gates/mock-provider.py` — a loopback stand-in for the Anthropic Messages, OpenAI Chat Completions and OpenAI Responses APIs. A prompt that holds `[RUN: command]` first gets a call to the harness's own shell tool with that command; after the tool result it answers with text. It makes one tool call per session.
- `.plan/harness/gates/check-vm.sh` and `vm-harness.py` — how the four real CLIs (`@anthropic-ai/claude-code`, `@openai/codex`, `@github/copilot`, `@earendil-works/pi-coding-agent`) are installed in a Lima VM under `~/harness-check` with Node 24, and how each is pointed at the mock with only environment variables and a temporary HOME (see `prepare()` and `environment()` in `vm-harness.py`). Their command lines are the recipes in `docs/CONFIG.md` (sections "### Claude Code", "### Codex", "### Copilot", "### Pi").

A Lima VM for you is running: `limactl shell --workdir /tmp nightagent-logs bash …`. Your home folder on the Mac is mounted in it (read-only), and `/tmp/lima` is shared writable. It has network access for `npm` and Node downloads. Do not touch the other VMs (`nightagent-check`, `nightagent-pages`).

## What to do
1. Write `.plan/app-logs/gates/record-tools.sh` (+ a helper Python file beside it if useful) that, inside the VM: installs Node and the four CLIs as `check-vm.sh` does (reuse `~/harness-check` in the VM if it is there), starts `mock-provider.py` on a free port, and for each program runs its recipe command directly (not through NightAgent) twice in a fresh temporary HOME and work folder: once with the prompt `[RUN: echo tools-ok]` and once with `[RUN: ls /no-such-folder]`, each with the permission flags of its recipe so the tool really runs. It saves standard output (the JSON lines) of each run to `/tmp/lima/recordings/<program>-<ok|fail>.jsonl`.
2. Turn the two recordings of each program into one file `testdata/harness/<program>-tools.jsonl`: the lines of the working run, then the lines of the failing run. Remove what is not needed and would identify a person or machine: replace home folders and temporary paths with `/home/night/work`, user and host names with `night`, keep session ids and tool-call ids consistent within one file but make them neutral (e.g. `session-ok`, `call-1`), drop huge lists that only describe the installation (as the existing `claude.jsonl` keeps them is fine — compare with it). Do not invent lines: every kept line is a real line of the program, with values replaced only as described.
3. If a program cannot be recorded (it refuses the mock, or crashes), take the shape from its published source, name the source and version in a comment line of your report and in `.plan/app-logs/gates/record-tools.md`, and write the file from that shape. Say which ones were recorded and which were not.
4. Write `.plan/app-logs/gates/record-tools.md`: how to run the recording again, the CLI versions used, and what was replaced.

## Scope — what you own
`testdata/harness/claude-tools.jsonl`, `codex-tools.jsonl`, `copilot-tools.jsonl`, `pi-tools.jsonl`; `.plan/app-logs/gates/record-tools.sh`, `.plan/app-logs/gates/record-tools.md` and one helper file beside them; your status file `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/recorder.md`.

## Off-limits
Everything else, including every Go file, `testdata/harness/*` that exist today, `testdata/fake-*`, and the other VMs.

## Acceptance criteria
1. The four files exist; each has a tool call with a command that works (`echo tools-ok`) and its successful result, and a tool call whose command fails (`ls /no-such-folder`) and its failing result, in the program's own line shapes.
2. `grep -rniE '/Users/|/home/[a-z]+/(?!work)|@gmail|lima' testdata/harness/*-tools.jsonl` finds nothing (use `grep -P` or an equivalent check), and no API key or token value is in them.
3. `record-tools.sh` runs again from the worktree root and produces the same kinds of lines.
4. `git diff --name-only` of your branch lists only your Scope.

## Commit
After each green step, with the neutral author:
```bash
git add -A && GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit -m "test: <description>"
```

## Progress and report
Keep your status file current (format: `# recorder`, `STATUS: RUNNING|DONE|PARTIAL|BLOCKED`, `STEP`, `CHANGED`, `NOTES`). Final message under 200 words: `STATUS`, `CHANGED`, which programs were recorded and which shaped from source (with versions), anything the digest writer must know about each program's tool lines.
