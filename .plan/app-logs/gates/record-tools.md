# Recording the tool calls of the four harnesses

`testdata/harness/<program>-tools.jsonl` (claude, codex, copilot, pi) are real lines of the
four CLIs, each making one shell tool call that works (`echo tools-ok`) and one that fails
(`ls /no-such-folder`). All four were recorded; none was shaped from source.

## Run it again

From the root of the worktree, with a Lima VM running:

```sh
NIGHTAGENT_VM=nightagent-logs .plan/app-logs/gates/record-tools.sh
```

1. In the VM, Node 24 and the four CLIs go to `~/harness-check` as `.plan/harness/gates/check-vm.sh`
   puts them there; an existing installation is reused.
2. `record-tools.py record` starts `.plan/harness/gates/mock-provider.py` on a free port and runs each
   CLI with its recipe from `docs/CONFIG.md`, not through NightAgent: flags and `--model` where
   `{extra_args}` stands, or at the end (Copilot), as NightAgent fills them. `{night_note}` is
   `templates/night-note.txt`. Each program runs twice, in a fresh HOME and work folder, with the
   prompt `[RUN: echo tools-ok]` and then `[RUN: ls /no-such-folder]`. The provider settings and
   environment are those of `vm-harness.py`, plus `TZ=UTC`.
3. Standard output goes to `/tmp/lima/recordings/<program>-<ok|fail>.jsonl`, with `.stderr`,
   `.meta.json` (command line, folders, user, host, exit code), `mock.log` and `versions.json` beside it.
4. On the host, `record-tools.py clean` writes the four files: the lines of the working run, then
   those of the failing run. It stops if a run lacks its command or output, if a line is not JSON,
   or if anything of the check below is left.

Check afterwards (macOS grep has no `-P`):

```sh
perl -ne '$f=1 if /\/Users\/|\/home\/[a-z]+\/(?!work)|\@gmail|lima/i; END{exit $f}' testdata/harness/*-tools.jsonl
```

## Versions used

| Program | Package | Version |
|---|---|---|
| Claude Code | `@anthropic-ai/claude-code` | 2.1.353 |
| Codex | `@openai/codex` | 0.179.0 |
| Copilot | `@github/copilot` | 1.0.129 |
| Pi | `@earendil-works/pi-coding-agent` | 1.10.0 |
| Node | | v24.24.0 |

## What was replaced

Only values; no line was added, removed or reordered.

- The temporary work folder, the temporary HOME, their parent, the VM's home and `~/harness-check`
  become `/home/night/work`, also in Claude Code's dashed form (`-home-night-work`). So Pi's docs
  paths read `/home/night/work/pi/node_modules/...` and Claude Code's memory path
  `/home/night/work/.claude/projects/-home-night-work/memory/`.
- The VM's user and host names become `night` (neither appeared outside paths).
- Session ids become `session-ok` and `session-fail` (Claude Code `session_id`, Codex `thread_id`,
  Copilot `sessionId`, Pi `id`), everywhere they appear.
- The mock's tool-call ids `toolu_mock` (Claude Code) and `call_mock` (Copilot, Pi) become `call-1`
  in the working run and `call-2` in the failing one. Codex prints no call id; its `item_1` is its own.
- Lists that only describe the installation are emptied, as in `claude.jsonl`: `tools`,
  `slash_commands`, `agents`, `skills`, `plugins` of Claude Code's `system`/`init` line, and `skills`
  of Copilot's `session.skills_loaded`. Pi's `toolsAdded` stay, as in `pi.jsonl`.

Kept as they came: timestamps, other UUIDs (message, event and parent ids), usage and cost, the
mock's message ids (`msg_tool`, `chat_tool`, ...), and Claude Code's `messaging_socket_path`
(`/tmp/cc-socks/<pid>.sock`, it names nothing). The fake key `test-key-1` appears in no line.

A new run gives the same kinds of lines in the same order. Besides times and ids, only Copilot's
prompt-cache hashes in `session.usage_checkpoint` and how much text Pi's `message_start` of the
answer already holds change from run to run.

## The tool lines of each program

| Program | Call | Result | How the failure shows |
|---|---|---|---|
| Claude Code | `assistant`, part `tool_use` (`id`, `name: Bash`, `input.command`) | `user`, part `tool_result` (`tool_use_id`) | `is_error: true`, content `Exit code 2\n...`; `tool_use_result` is then a string, not an object |
| Codex | `item.started` of `command_execution`, `command` is `/bin/bash -lc '<command>'` | `item.completed` of the same `item.id` | `exit_code: 2`, `status: failed` |
| Copilot | `assistant.message` `toolRequests[]` (`toolCallId`, `name: bash`, `arguments.command`), then `tool.execution_start` | `tool.execution_complete` (`tool.shell_output` streams it first) | **`success` stays `true`**; only `toolTelemetry.metrics.exit_code: 2`, `toolTelemetry.properties.shell_error_category: command_nonzero_exit` and the content's end `<shellId: 0 completed with exit code 2>` say so |
| Pi | `message_end` of the assistant, part `toolCall` (`id`, `name: bash`, `arguments.command`), then `tool_execution_start` | `tool_execution_end`, and `message_end` with `role: toolResult` | `isError: true`, `result.structuredContent.exit_code: 2`, text ends `Command exited with code 2` |

Other lines worth knowing: Claude Code writes a `rate_limit_event` with status `allowed` after the
call. Codex starts every session with an `item.completed` of type `error`, severity `warning`, about
the unknown model, and numbers its items from `item_0` in each session. Copilot writes many
`ephemeral` lines (`session.background_tasks_changed`, `model.call_*`). Pi repeats each message in
`message_start`, `turn_end` (with `toolResults`) and `agent_end`, and ends with `agent_settled`.
