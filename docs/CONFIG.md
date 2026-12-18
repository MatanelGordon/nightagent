# Configuration

The shipped `nightagent.example.yaml` lists and comments every option. Open Settings for the effective value and the source of any override. In the CLI use `nightagent -config PATH COMMAND`. The default is `nightagent.yaml` in the current directory.

Every YAML key can be overridden with `NIGHTAGENT_<SECTION>_<KEY>`. For example, set `NIGHTAGENT_SERVER_PORT=9080`. List environment variables accept YAML or JSON arrays such as `["Sunday","Monday"]`. Values are used in this order, highest priority first.

1. `VLLM_URL`, `VLLM_MODEL`, or `VLLM_TOKEN` for their corresponding report settings.
2. `NIGHTAGENT_*`.
3. YAML file.
4. Built-in defaults.

The Settings UI masks secrets, displays environment overrides as read-only, and writes YAML through a synced temporary file and atomic rename. The save preserves settings, while YAML comments remain in the example file. Listener address, port, base path, and folder paths take effect at restart. Other edits apply to subsequent operations. On each configured day, `schedule.start` snapshots the inbox and opens the execution window. At `schedule.stop_after`, NightAgent stops starting attempts, including retries. Attempts already running can finish. Times use `schedule.timezone`. If the stop time is earlier than the start time, the scheduled window crosses midnight. Run now starts immediately and uses the next occurrence of each configured cutoff time. Running processes keep the configuration they started with.

## Prompts

The default name layout is `<step>[chain][-slug].md`. For example, `1a-review.md` and `2a-test.md` run sequentially, while `1b-docs.md` runs in its own chain. Files such as `notes.md` are listed as ignored. A duplicate numeric position in a chain blocks the run. Number exchanges preserve file content, slug, and chain suffix. Share folders should be on a filesystem that supports advisory locking, atomic rename, and file synchronization.

A prompt may start with YAML front matter between two `---` lines.

| Field | Effect |
| --- | --- |
| `workdir` | With no repo, an absolute path or a path relative to the configuration directory. With a repo, a relative subdirectory of the worktree. |
| `repo` | Local Git repository path. All steps in a chain must resolve to the same repository setting. |
| `model` | Claude model to pass using `--model`. |
| `extra_args` | Additional literal argv entries after the global extras and model. |
| `timeout` | Attempt time as a Go duration, for example `25m` or `1h15m`. |
| `max_retries` | Ordinary retry count after the first failure. Zero disables ordinary retries. |
| `skip_report` | Skip automatic report generation for the step. The operator can still request a report. |

## Command and template inputs

`claude-setup` reuses `claude.command`, `claude.extra_args` and `claude.model` for its merge session, with a setup note in place of `{night_note}`. `claude.settings_wanted` names a JSON file holding the Claude Code settings NightAgent wants; the default asks for `env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` (no autoupdater, telemetry or error reporting on an offline VM) and denies `Bash(git push:*)` to match `chains.never_push`. Remove the deny rule if you allow pushes. `claude.settings_prompt` is the merge instruction template; it receives `{target}`, `{current}` (your settings with secrets hidden) and `{wanted}`. See [Operations](OPERATIONS.md#merge-nightagents-claude-settings).

Each command YAML array entry is a distinct argument. `{prompt}`, `{night_note}`, and `{session_id}` are substituted inside argument strings. The resume command uses the continuation file as its prompt. A missing session triggers a fresh attempt if its diagnostic matches `budget.lost_session_pattern`.

The summarizer JSON schema uses `title`, `tldr`, `decisions` with `what` and `why`, `needs_attention`, `left_undone`, and `notes`. The Go HTML template receives run metadata, step state, a timeline, the validated summary, and report links. HTML is escaped by Go's template package. Template edits influence new or regenerated reports.

Short reports go directly to the final JSON prompt. Longer transcripts use the map and reduce templates. The renderer supplies the report layout and timeline, removes fenced patches from the model input, and links GitHub PRs mentioned in Claude’s final result. The report shows provider token counts and cost when available.

For an authorized OpenRouter test, use `VLLM_URL=https://openrouter.ai/api/v1` and an OpenRouter model ID. Set `report.reasoning_effort: none` if the model supports it and you want to reserve the output budget for the summary. The example leaves this setting empty for internal vLLM deployments.
