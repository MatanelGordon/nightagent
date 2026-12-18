# Configuration

The shipped `nightagent.example.yaml` lists and comments every option. Open Settings for the effective value and the source of any override. In the CLI use `nightagent -config PATH COMMAND`. The default is `nightagent.yaml` in the current directory.

Every YAML key can be overridden with `NIGHTAGENT_<SECTION>_<KEY>`. For example, set `NIGHTAGENT_SERVER_PORT=9080`. List environment variables accept YAML or JSON arrays such as `["Sunday","Monday"]`. Values are used in this order, highest priority first.

1. `VLLM_URL`, `VLLM_MODEL`, or `VLLM_TOKEN` for their corresponding report settings.
2. `NIGHTAGENT_*`.
3. YAML file.
4. Built-in defaults.

The Settings page has a tab for each section of the YAML file, and an "i" next to each setting that explains it. **Save settings** saves the changes in all tabs.

The page masks secrets, displays environment overrides as read-only, and writes YAML through a synced temporary file and atomic rename. The save preserves settings, while YAML comments remain in the example file. Listener address, port, base path, and folder paths take effect at restart. Other edits apply to subsequent operations. On each configured day, `schedule.start` snapshots the inbox and opens the execution window. At `schedule.stop_after`, NightAgent stops starting attempts, including retries. Attempts already running can finish. Times use `schedule.timezone`. If the stop time is earlier than the start time, the scheduled window crosses midnight. Run now starts immediately and uses the next occurrence of each configured cutoff time. Running processes keep the configuration they started with.

## Choose a harness

The harness is the coding agent NightAgent runs. The `harness` section spells out its command, so switching means changing the command, not learning a new set of options. On the Settings page, **Fill in a harness** writes any of the recipes below into the form. Save, then press **Test harness**, or run `nightagent doctor`, which prints the exact commands for new and saved sessions. In a YAML file, replace these keys in the `harness` section you already have, and clear `model` if it names another harness's model.

| Setting | What it controls |
| --- | --- |
| `command` | Executable and arguments for a new session. |
| `extra_args` | Flags added to every run, such as `--dangerously-skip-permissions`. They go where `{extra_args}` stands, or at the end of the command. `model` and the prompt's own `model` and `extra_args` follow them. |
| `resume_args` | Arguments that continue a saved session, added after the extra flags. With neither these nor a `resume_command`, a waiting prompt starts over in a new session. |
| `resume_command` | The whole command for a saved session, for a harness that resumes differently. When set, `command` and `resume_args` are not used for saved sessions. |

Each YAML array entry is one argument, and no shell is involved. `{prompt}`, `{night_note}` and `{session_id}` are replaced inside an argument. `{extra_args}` must be an entry of its own. End a command with `--` and `'{prompt}'` when the harness allows it, so that a prompt starting with a dash, such as a Markdown list, is not read as a flag. Such a command needs `'{extra_args}'` before the `--`, because flags after it are read as text. `nightagent doctor` warns when it is missing.

The flags in the recipes for Claude Code, Codex and Copilot skip permission checks, so the harness can run any command as the service account. Use them on a VM where that is acceptable. Without them, set `extra_args: []`, but nobody is there at night to approve anything, so the harness usually cannot edit, test or commit, and the step can still end as done.

### Claude Code

```yaml
harness:
  command: [claude, -p, --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
  resume_command: []
  resume_args: [--resume, '{session_id}']
  extra_args: [--dangerously-skip-permissions]  # works without asking
```

### Codex

```yaml
harness:
  command: [codex, exec, --json, --skip-git-repo-check, '{extra_args}', --, "{night_note}\n\n{prompt}"]
  resume_command: [codex, exec, '{extra_args}', resume, --json, --skip-git-repo-check, --, '{session_id}', '{prompt}']
  resume_args: []
  extra_args: [--dangerously-bypass-approvals-and-sandbox]  # works without asking
```

Without a flag, Codex can only read files. `extra_args: [--sandbox, workspace-write]` lets it edit the working directory with its sandbox on, but it cannot commit, because the sandbox protects `.git`. On Linux the sandbox also needs unprivileged user namespaces, which some distributions turn off. Write a flag that accepts several values with an equals sign, such as `--image=plan.png`, or it takes the next argument too.

### Copilot

```yaml
harness:
  command: [copilot, -p, "{night_note}\n\n{prompt}", --output-format, json, --stream, 'off', --no-ask-user, --no-auto-update]
  resume_command: []
  resume_args: ['--resume={session_id}']
  extra_args: [--allow-all]  # works without asking
```

### Pi

```yaml
harness:
  command: [pi, --print, --mode, json, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
  resume_command: []
  resume_args: [--session, '{session_id}']
  extra_args: []
```

Pi does not ask for permission, so it needs no extra flag.

### Anything else

Any command that takes a prompt and exits works, including your own wrapper script:

```yaml
harness:
  command: [/usr/local/bin/my-agent, --prompt, '{prompt}']
```

NightAgent recognises the JSON lines of the four harnesses above, and of tools that copy Claude's `stream-json`. From them it reads the session, the final answer and failures. From any other harness it takes everything printed to standard output as the answer, and a nonzero exit code as a failure.

A failure counts as a usage limit when `budget.patterns` matches the reason the harness gives. If it gives none, the last ten lines of standard error count, without stack traces, and so does the last line of a plain-text answer, unless the attempt timed out. Without a recognised session, the wait starts the prompt again from the beginning. A run that Claude Code stops at your own `--max-budget-usd` fails at once, because another attempt would spend that amount again.

You can switch while a run is active. Attempts already running finish with the old command. A step that is waiting starts a new session in the new harness, in the same worktree, and its timeline says so. NightAgent tells harnesses apart by the name of the executable. If both commands start with the same launcher, such as `npx`, the new harness is first asked for the old session, and starts a new one when it reports that the session does not exist.

### Settings from earlier releases

Earlier releases kept these settings under `claude`. `claude.command`, `NIGHTAGENT_CLAUDE_COMMAND` and the others still work, and saving from the Settings page moves them to `harness`. If both are set in YAML, `harness` wins; the API refuses a request that sends both. `GET /api/settings` returns them under `harness` only.

## Prompts

The default name layout is `<step>[chain][-slug].md`. For example, `1a-review.md` and `2a-test.md` run sequentially, while `1b-docs.md` runs in its own chain. Files such as `notes.md` are listed as ignored. A duplicate numeric position in a chain blocks the run. Number exchanges preserve file content, slug, and chain suffix. Share folders should be on a filesystem that supports advisory locking, atomic rename, and file synchronization.

A prompt may start with YAML front matter between two `---` lines.

| Field | Effect |
| --- | --- |
| `workdir` | With no repo, an absolute path or a path relative to the configuration directory. With a repo, a relative subdirectory of the worktree. |
| `repo` | Local Git repository path. All steps in a chain must resolve to the same repository setting. |
| `model` | Model to pass using `--model`. |
| `extra_args` | Additional literal argv entries after the global extras and model. |
| `timeout` | Attempt time as a Go duration, for example `25m` or `1h15m`. |
| `max_retries` | Ordinary retry count after the first failure. Zero disables ordinary retries. |
| `skip_report` | Skip automatic report generation for the step. The operator can still request a report. |

## Command and template inputs

`claude-setup` reuses `harness.command`, `harness.extra_args` and `harness.model` for its merge session, with a setup note in place of `{night_note}`. `claude.settings_wanted` names a JSON file holding the Claude Code settings NightAgent wants; the default asks for `env.CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` (no autoupdater, telemetry or error reporting on an offline VM) and denies `Bash(git push:*)` to match `chains.never_push`. Remove the deny rule if you allow pushes. `claude.settings_prompt` is the merge instruction template; it receives `{target}`, `{current}` (your settings with secrets hidden) and `{wanted}`. See [Operations](OPERATIONS.md#merge-nightagents-claude-settings).

A saved session gets the text of `harness.continue_prompt` as its `{prompt}`. A missing session triggers a fresh attempt. NightAgent knows the messages of the four harnesses, and `budget.lost_session_pattern` adds yours.

The summarizer JSON schema uses `title`, `tldr`, `decisions` with `what` and `why`, `needs_attention`, `left_undone`, and `notes`. The Go HTML template receives run metadata, step state, a timeline, the validated summary, and report links. HTML is escaped by Go's template package. Template edits influence new or regenerated reports.

Short reports go directly to the final JSON prompt. Longer transcripts use the map and reduce templates. The renderer supplies the report layout and timeline, removes fenced patches from the model input, and links GitHub PRs mentioned in the final result. The report shows provider token counts and cost when available.

For an authorized OpenRouter test, use `VLLM_URL=https://openrouter.ai/api/v1` and an OpenRouter model ID. Set `report.reasoning_effort: none` if the model supports it and you want to reserve the output budget for the summary. The example leaves this setting empty for internal vLLM deployments.
