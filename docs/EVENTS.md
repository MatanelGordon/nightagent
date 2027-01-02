# Events

<!-- Written by make event-docs from events.go and eventslogs.go. Do not edit by hand. -->

Every record in NightAgent's log files names one of the events below. [LOGS.md](LOGS.md) says where the files are and how to read them.

- A record has `time`, `level`, `event`, `message` and `src`, and `run`, `step` and `schedule` when they apply. The fields below are under `data`.
- Every `warn` and `error` has `err`, the full error text, and a hint: what to do.
- An *optional* field is left out when it does not apply.
- An event that *folds* is written once. The same record again within ten minutes is counted, and after ten minutes, or when NightAgent stops, one more record follows with `repeats`, `since` and `until`.
- Names of fields end in their unit: `_ms`, `_s`, `_at` (a time in UTC), `_bytes`. Others are counts, names or words.
- `debug` events are written only when `logs.level` is `debug`. `service.*` events are written at every level.

128 events: [Service and web server](#service-and-web-server) · [Runs](#runs) · [Steps](#steps) · [Worktrees and Git](#worktrees-and-git) · [Prompts](#prompts) · [Queue](#queue) · [Projects](#projects) · [History](#history) · [Reports, the model and the tests](#reports-the-model-and-the-tests) · [The chat of the Activity page](#the-chat-of-the-activity-page) · [Schedules](#schedules) · [MCP and hooks](#mcp-and-hooks) · [The log itself](#the-log-itself) · [source](#source) · [ui](#ui) · [Rows of a step's session](#rows-of-a-steps-session) · [Adding an event](#adding-an-event)

## Service and web server

### `service.started`

**info**. NightAgent is ready. The message keeps today's words "NightAgent … listening on …"

| Field | Meaning |
|---|---|
| `version` | The release of NightAgent. |
| `mode` | serve for the service, run-now for a run started in a terminal without the service. |
| `address` | Where the page and the API listen, with the real port. Empty for run-now. |
| `previous_stop` | How the last stop went: clean, failed, unclean, or none on the first start. |
| `runs` | The runs found on the share. |

### `service.stopped`

**info**. NightAgent ended in an orderly way. Last record of a clean stop.

| Field | Meaning |
|---|---|
| `mode` | serve or run-now. |
| `reason` | signal: it was asked to stop; finished: run-now ended with its run. |
| `uptime_s` | Seconds since the start. |

### `service.failed`

**error**. NightAgent could not start, or ended because of an error. Then it is the last record instead of service.stopped. Before the lock is held it goes to the journal only.

What to do: Read the error. Under systemd, NightAgent tries to start again every 5 seconds.

| Field | Meaning |
|---|---|
| `phase` | start: before the service was ready; running: after. |
| `err` | The full error text, at most 2,000 characters. |

### `server.problem`

**error**, folds. The web server had an internal error, for example a crash in a request.

Repeats fold when `run`, `step`, `schedule` and `err` are the same.

What to do: This is a bug in NightAgent. Download this range and report it.

| Field | Meaning |
|---|---|
| `err` | What the web server wrote, cut. |

### `request.failed`

**error**, folds. A request of the browser failed because of NightAgent or the share, not because of its input.

Repeats fold when `run`, `step`, `schedule`, `err`, `method`, `path` and `status` are the same.

What to do: Check the free space and the permissions of the share.

| Field | Meaning |
|---|---|
| `method` | The HTTP method. |
| `path` | The path of the request, without its query. |
| `status` | The HTTP status of the answer. |
| `err` | The full error text, at most 2,000 characters. |

### `request.handled`

**debug**. A request was answered. Not for status polling, log reads, live views and static files.

| Field | Meaning |
|---|---|
| `method` | The HTTP method. |
| `path` | The path of the request, without its query. |
| `status` | The HTTP status of the answer. |
| `duration_ms` | How long the answer took. |

### `login.refused`

**warn**, folds. Someone sent a wrong name or password. err is "wrong name or password"

Repeats fold when `run`, `step`, `schedule`, `err` and `address` are the same.

What to do: If this was not you, check who can reach NightAgent.

| Field | Meaning |
|---|---|
| `address` | The address of the browser, without the port. |
| `err` | The full error text, at most 2,000 characters. |

### `settings.changed`

**info**. Settings were saved.

| Field | Meaning |
|---|---|
| `changes` | Each changed setting as key, from and to. Secret values are [hidden]. |
| `restart_required` | Whether a changed setting needs a restart. |

### `settings.file_missing`

**warn**. The settings file does not exist, so NightAgent started with the defaults and has no prompt sources.

What to do: On a new installation, save the settings once. Otherwise check that the configuration folder is mounted, then restart NightAgent.

| Field | Meaning |
|---|---|
| `path` | Where the settings file should be. |
| `err` | The full error text, at most 2,000 characters. |

### `settings.output_dir`

**warn**. NightAgent started, but harness.output_dir could not be checked: a symbolic link cannot be followed, or the disk did not answer. Until it is repaired, a new session that is told this folder fails, and one that goes on waits up to 15 minutes for a disk that does not answer.

What to do: Mount the disk or repair the link that the error names, or change the output folder in Settings › Harness. No restart is needed.

| Field | Meaning |
|---|---|
| `path` | The output folder. |
| `err` | The full error text, at most 2,000 characters. |

### `settings.assist_asked`

**info**. The Settings assistant proposed changes to the form. Nothing was saved. Never the request, the instructions or the answer.

| Field | Meaning |
|---|---|
| `slot` | The use of the LLM models that was called: settings. |
| `request_chars` | How many characters the request had. |
| `changes` | How many changes were proposed. |
| `rejected` | How many proposals were left out because they were refused, unknown, invalid or no change. |
| `keys` | The settings of the proposed changes, never their values. |
| `duration_ms` | How long the model took. |

### `settings.assist_failed`

**warn**. The Settings assistant could not give changes. Never the request, the instructions or the answer.

What to do: Choose a model for Settings assistant in Settings › LLM models and test it there, or check that the model answers in JSON.

| Field | Meaning |
|---|---|
| `slot` | The use of the LLM models that was called: settings. |
| `request_chars` | How many characters the request had. |
| `kind` | model_error, timeout, bad_answer or too_long. |
| `status` (optional) | The HTTP status of the model server, if it answered. |
| `err` | The full error text, at most 2,000 characters. |

### `settings.url_secret`

**warn**. A model URL contains credentials. It still works, but API answers hide the user information.

What to do: Move the credentials to the token field for that model.

| Field | Meaning |
|---|---|
| `settings` | The URL settings that contain credentials. |
| `err` | The full error text, at most 2,000 characters. |

### `settings.key_removed`

**warn**. A setting or a prompt option of an earlier release, such as chains.repo, was found. It is ignored.

What to do: Remove it from the configuration file, the environment or the prompt. The next save from Settings drops it from the file.

| Field | Meaning |
|---|---|
| `key` | The removed setting, such as chains.repo, or the prompt option, such as repo. |
| `source` | file: the configuration file; environment: an environment variable; prompt: the front matter of a prompt. |
| `name` (optional) | The environment variable or the prompt that sets it. |
| `err` | The full error text, at most 2,000 characters. |

## Runs

### `run.started`

**info**. A run was triggered and its prompts are archived.

| Field | Meaning |
|---|---|
| `trigger` | What started it: schedule, manual, recurring, immediate for one new prompt, or rerun for prompts run again from Runs. |
| `steps` | How many prompts it has. |
| `chains` | How many chains it has. |
| `joins` (optional) | How many steps wait for more than one parent. |
| `stop_at` (optional) | When no new attempt starts any more, if a stop time is set. |
| `cutoff_at` (optional) | When steps that wait for a usage limit give up, if a cutoff is set. |
| `rerun_of` (optional) | For a rerun, the run/step of each prompt it runs again, at most 20. |

### `run.nothing_to_start`

**info**. A start came due or was asked for, and nothing was scheduled.

| Field | Meaning |
|---|---|
| `trigger` | schedule or manual. |
| `waiting` (optional) | Markdown files still waiting while by-name scheduling is off. |

### `run.not_started`

**warn**. A run was triggered and could not start.

What to do:

- when `reason` is `error`: Read the error. Check the free space and the permissions of the share.
- when `reason` is `hours_closed`: Nothing to do. The prompts start when the working hours hold again.
- when `reason` is `invalid_prompt`: Fix the prompt that the error names.
- when `reason` is `run_active`: Wait for the active run or cancel it, then start again.

| Field | Meaning |
|---|---|
| `trigger` | What started it: schedule, manual, recurring, immediate for one new prompt, or rerun for prompts run again from Runs. |
| `reason` | run_active: another run is working; hours_closed: the working hours closed while the chain collected its prompts; invalid_prompt: a prompt has a mistake; error: the inbox or the share failed. |
| `file` (optional) | The prompt with the mistake, for invalid_prompt. |
| `leftover` (optional) | Folders of the failed start that could not be removed. |
| `err` | The full error text, at most 2,000 characters. |

### `run.finished`

**info**. Every step has ended.

| Field | Meaning |
|---|---|
| `done` | Steps that finished. |
| `failed` | Steps that failed. |
| `skipped` | Steps skipped because a step before them was canceled or skipped, or failed while they require success. |
| `canceled` | Steps that the operator canceled. |
| `not_started` | Steps that the stop time kept from starting. |
| `moved` (optional) | Steps that made no attempt before the working hours closed and went on in the chain; records of earlier releases have none. |
| `duration_s` | Seconds from the start of the run. |

### `run.paused`

**info**. The operator paused the run.

### `run.resumed`

**info**. The operator resumed the run.

### `run.recovered`

**warn**. After a restart, work that was going on is queued again.

What to do: Nothing to do. The steps continue their sessions.

| Field | Meaning |
|---|---|
| `steps` (optional) | The steps that were running and are queued again. |
| `reports` (optional) | The steps whose report was being made. |
| `err` | the service stopped during the run. |

### `run.state_failed`

**error**, folds. The state of a run could not be saved. NightAgent starts no more work until it is restarted.

Repeats fold when `run`, `step`, `schedule`, `err` and `file` are the same.

What to do: Free space on the share, then restart NightAgent.

| Field | Meaning |
|---|---|
| `file` | The run.json that could not be written. |
| `err` | The full error text, at most 2,000 characters. |

### `run.overview_failed`

**warn**, folds. The overview page of a run could not be made or written.

Repeats fold when `run`, `step`, `schedule`, `err` and `file` are the same.

What to do: Reports and answers are not affected. Check the share.

| Field | Meaning |
|---|---|
| `file` | The overview page. |
| `err` | The full error text, at most 2,000 characters. |

## Steps

### `step.started`

**info**. An attempt at a prompt began.

| Field | Meaning |
|---|---|
| `chain` | The chain of the step. |
| `attempt` | The number of this attempt, from 1. |
| `harness` | The harness that runs it. |
| `model` (optional) | The model asked for, if one is set. |
| `resuming` | Whether the attempt continues the saved session. |
| `note` (optional) | Why a new session was needed. |
| `project` (optional) | The ID of the project that the prompt names, if it names one. |
| `output_dir` (optional) | The folder for new files that the attempt begins with. It is missing when there is none, and when the start cannot know it: after a restart of NightAgent, for a new session of a step without a folder of its own. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.done`

**info**. The step finished and its answer is saved.

| Field | Meaning |
|---|---|
| `duration_s` | Seconds from the start of the first attempt. |
| `attempts` | How many attempts it took. |
| `waits` | How often it waited for a usage limit. |
| `commits` (optional) | Commits on the chain branch, with a repository. |
| `files_changed` (optional) | Files changed on the chain branch, with a repository. |
| `answer_bytes` | The size of the saved answer. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.waiting`

**warn**. A usage limit was hit. The step waits and tries again.

What to do: Nothing to do. It tries again at the time shown.

| Field | Meaning |
|---|---|
| `exit_code` (optional) | The exit code of the harness, if it ended. |
| `waits` | How often it has waited, this time included. |
| `retry_at` | When it tries again. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.folder_waiting`

**warn**. The step goes on with its session, but its output folder does not answer. It is waiting for the folder and looks again every few seconds.

What to do: Check that the disk or the network share is there. Nothing else to do: the step goes on by itself.

| Field | Meaning |
|---|---|
| `dir` | The output folder. |
| `limit_s` | After how many seconds without an answer the step fails. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.folder_answered`

**info**. The output folder that the step waited for answers again, so the step goes on with its session.

| Field | Meaning |
|---|---|
| `waited_s` | Seconds from the start of the wait, with the time the run was paused. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.retrying`

**warn**. An attempt failed and another one follows.

What to do: Nothing to do. It tries again at the time shown.

| Field | Meaning |
|---|---|
| `phase` | prepare: before the harness ran; run: the harness itself. |
| `git` (optional) | The Git command that failed. |
| `exit_code` (optional) | The exit code of the harness, if it ended. |
| `failures` | Failed attempts so far. |
| `max_retries` | How many retries are allowed. |
| `retry_at` | When it tries again. |
| `last_lines` (optional) | The last lines of the attempt's output, secrets hidden: at most 8 of 300 characters. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.failed`

**error**. The step ended with an error and is not tried again.

What to do:

- when `cause` is `attempt`: Read the last lines, then look at the failed commands of this step.
- when `cause` is `cutoff`: The usage limit did not end before the cutoff. Rerun the step later.
- when `cause` is `result_not_saved`: Free space on the share, then rerun the step.
- when `cause` is `stop_time`: Set a later end under Settings › Working hours, then rerun the step.

| Field | Meaning |
|---|---|
| `cause` | attempt: the last attempt failed; stop_time: the stop time came; cutoff: the cutoff came during a usage limit; result_not_saved: the answer could not be saved. |
| `phase` (optional) | prepare, run or save. Left out when the time ended it. |
| `git` (optional) | The Git command that failed. |
| `exit_code` (optional) | The exit code of the harness, if it ended. |
| `attempts` | How many attempts it had. |
| `waits` | How often it waited for a usage limit. |
| `duration_s` | Seconds from the start of the first attempt. |
| `answer_saved` | Whether an answer was saved. |
| `last_lines` (optional) | The last lines of the attempt's output, secrets hidden: at most 8 of 300 characters. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.skipped`

**info**. A step it waits for was canceled or skipped, or failed while this step requires success.

| Field | Meaning |
|---|---|
| `chain` | The chain of the step. |
| `because` | The first step before it that failed, was canceled or was skipped. For a step that a step of an earlier run holds, that step: the message names its run. |
| `reason` (optional) | parent_failed, parent_canceled or parent_skipped: how the step it waits for ended. Records from before requires_success have none. |
| `requires_success` (optional) | Whether the step runs only if every step it waits for succeeded. Records from before requires_success have none. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.not_started`

**warn**. The stop time came before the first attempt. err is "stop time reached"

What to do: Start earlier, or allow more chains at once.

| Field | Meaning |
|---|---|
| `chain` | The chain of the step. |
| `stop_at` | The stop time of the run. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.moved`

**info**. The step made no attempt before the working hours closed, so it went on in the chain as a prompt of its own and ended in its run.

| Field | Meaning |
|---|---|
| `chain` | The chain of the step. |
| `stop_at` | The stop time of the run. |
| `entry` | The chain entry it goes on as. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.canceled`

**info**. The operator canceled the step.

| Field | Meaning |
|---|---|
| `was` | Its state before. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.answer_not_saved`

**warn**. The operator canceled the step and its answer could not be saved. The step stays canceled.

What to do: Read err: free space on the share, or correct what stands in place of the answer file.

| Field | Meaning |
|---|---|
| `file` | The name of the answer file. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.requeued`

**info**. The operator asked for a retry or a rerun. One record per step that runs again.

| Field | Meaning |
|---|---|
| `action` | retry or rerun. |
| `leftover` (optional) | Old files of the step that could not be removed. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |

### `step.interrupted`

**warn**. NightAgent was stopped while the step ran. It runs again after the start.

What to do: Nothing to do. The step continues after the start.

| Field | Meaning |
|---|---|
| `attempt` | The attempt that was stopped. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.session_lost`

**warn**. The saved session is gone, or it worked in another folder than the project has now, so the step starts over.

What to do: Usually nothing to do. What the earlier session had in mind is gone, its files are still there. If the folder of the project was replaced, check that it is the right one: those files are in the old folder.

| Field | Meaning |
|---|---|
| `harness` | The harness that lost the session, or that gets a new one because the folder is another one. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.diff_failed`

**warn**, retired: no longer written, kept so that older files can be read. The commits or the diff could not be read or saved. The answer is not affected.

What to do: Look at the branch with Git.

| Field | Meaning |
|---|---|
| `command` | The Git command that failed, or save for the patch file. |
| `err` | The full error text, at most 2,000 characters. |

### `step.log_failed`

**warn**. Output lines could not be written. Once per attempt, at its end.

What to do: Check the share. The session on the step page is incomplete.

| Field | Meaning |
|---|---|
| `file` | The step log. |
| `lost_lines` | Lines that could not be written. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `step.log_full`

**warn**. The step's log reached its limit for this attempt. err is "limit of 200 MB reached"

What to do: Raise the limit in Settings › Activity if you need the rest.

| Field | Meaning |
|---|---|
| `limit_mb` | The limit for one attempt, in MB. |
| `source` (optional) | The source the prompt came from. Left out for NightAgent's own inbox. |
| `err` | The full error text, at most 2,000 characters. |

## Worktrees and Git

### `worktree.created`

**info**, retired: no longer written, kept so that older files can be read. A chain got its own worktree and branch.

| Field | Meaning |
|---|---|
| `chain` | The chain. |
| `repo` | The repository. |
| `branch` | The new branch. |
| `path` | The new worktree. |

### `worktree.cleaned`

**info**, retired: no longer written, kept so that older files can be read. Old worktrees were removed, one record per clean-up.

| Field | Meaning |
|---|---|
| `removed` | How many worktrees were removed. |

### `worktree.kept`

**warn**, retired: no longer written, kept so that older files can be read. Old worktrees could not be removed, one record per clean-up. err is the first error.

What to do: They usually hold uncommitted changes. Look at them, then remove them with Git.

| Field | Meaning |
|---|---|
| `count` | How many worktrees could not be removed. |
| `kept` | Each of them as path, git and err, at most 20. |
| `err` | The full error text, at most 2,000 characters. |

### `git.command`

**debug**, retired: no longer written, kept so that older files can be read. A Git command ran.

| Field | Meaning |
|---|---|
| `command` | The first word of the command, such as worktree. |
| `duration_ms` | How long it took. |
| `ok` | Whether it succeeded. |

## Prompts

### `prompt.files_refused`

**warn**. A prompt's files were refused, so the prompt stayed waiting.

What to do: Remove the link or the extra files, or raise files.max_mb or files.max_count.

| Field | Meaning |
|---|---|
| `file` | The prompt whose files were refused. |
| `why` | too_large, too_many, too_deep, bad_name, link, special, or unreadable. |
| `path` (optional) | The path inside the prompt's files. |
| `limit` (optional) | The limit that was crossed. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `prompt.context_unavailable`

**warn**. The shared context folder, or the one of a project, is unavailable, so prompts start without it.

What to do: Check folders.context, or the context folder of the project, and its permissions.

| Field | Meaning |
|---|---|
| `file` | The configured context folder. |
| `project` (optional) | The ID of the project whose folder it is; absent for folders.context. |
| `why` (optional) | Why the folder of a project is not given: missing, not_folder, denied, no_answer, moved, outside, own_folder, or bad_path. |
| `err` | The full error text, at most 2,000 characters. |

### `prompt.saved`

**info**. A prompt was created, changed or renamed in the app.

| Field | Meaning |
|---|---|
| `file` | The name of the prompt. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |
| `was` (optional) | Its old name, after a rename. |
| `created` | Whether the prompt is new. |
| `bytes` | Its size. |

### `prompt.deleted`

**info**. A prompt was deleted in the app; or, with a run, a start removed the original of a prompt whose copy that earlier run had, and did not run it again.

| Field | Meaning |
|---|---|
| `file` | The name of the prompt. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |

### `prompt.reordered`

**info**. Two prompts changed places.

| Field | Meaning |
|---|---|
| `first` | The first prompt, by its name before. |
| `second` | The second prompt, by its name before. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |

### `prompt.save_failed`

**error**. A prompt or its files could not be written, renamed or removed.

What to do: Check the permissions and free space of the inbox folder.

| Field | Meaning |
|---|---|
| `file` | The name of the prompt. |
| `action` | save, rename, delete, reorder or files. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `prompt.kept`

**warn**. A taken prompt stayed in its source; a changed prompt runs next time, while another exact object is held and its removal is retried.

What to do: For a changed prompt, check whether the edit should run. For set_aside, look at the file in the folder that err names. For another cause, check source access: a prompt that ran does not run again, and one that did not run goes back to its source and can run. For being_written, do nothing: the next start takes the prompt.

| Field | Meaning |
|---|---|
| `file` | The name of the prompt. |
| `why` | changed: it or its files changed after the run took them; unreadable: it could not be read again; not_removed: it could not be removed; unreachable: its source could not be reached; claim_kept: its claim could not be released; claim_unknown: the connection was lost while it was claimed, so it may still be claimed; set_aside: the next start moved the claimed file of an earlier one to .nightagent/replaced, because it may have changed after its run or a new prompt has its name; being_written: the start did not take it, because it or a prompt of its chain was written to just before, and it changed again or could not be watched and claimed in time; read_refused: the start did not take it, because the server did not let it read this prompt or one of its chain after the claim, so it is in its source again. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `prompt.output_note_failed`

**warn**. The file of harness.output_note cannot be used, so the built-in output note is used.

What to do: Check the file and its permissions. The built-in text is used until then.

| Field | Meaning |
|---|---|
| `file` | The path of the file. |
| `err` | The full error text, at most 2,000 characters. |

### `prompt.enqueued`

**info**. A past prompt was put back as a waiting file in its source.

| Field | Meaning |
|---|---|
| `file` | The name of the waiting file. |
| `source` (optional) | The source that now holds the waiting file; absent for folders.inbox. |
| `renamed` | Whether conflict handling changed the file name. |
| `edited` | Whether the operator changed the prompt text. |

### `prompt.enqueue_failed`

**error**. A past prompt could not be put back as a waiting file.

What to do: Check the permissions and free space of the inbox folder.

| Field | Meaning |
|---|---|
| `file` | The file name NightAgent tried. |
| `source` (optional) | The source that was meant to hold the waiting file; absent for folders.inbox. |
| `err` | The full error text, at most 2,000 characters. |

### `prompt.enqueue_refused`

**info**. A past prompt was not put back, because its name or step number is taken or cannot be used.

What to do: Choose another name, or a step number that is free.

| Field | Meaning |
|---|---|
| `file` | The file name NightAgent tried. |
| `source` (optional) | The source that was meant to hold the waiting file; absent for folders.inbox. |
| `why` | name_taken, position_taken, no_free_name or invalid_name. |

### `prompt.files_changed`

**info**. A file beside a waiting prompt was saved or deleted.

| Field | Meaning |
|---|---|
| `file` | The waiting prompt. |
| `path` (optional) | The path inside its files folder. |
| `action` | saved or deleted. |
| `bytes` (optional) | The size of a saved file. |

## Queue

### `queue.added`

**info**. A prompt was added to the chain.

| Field | Meaning |
|---|---|
| `entry` | The stable chain entry ID. |
| `file` | The prompt name in the chain. |
| `chain` | The letter of its line in the chain. |
| `after` (optional) | The labels of the entries it waits for. |
| `after_steps` (optional) | The steps of runs it waits for, each as run/step. |
| `from` | upload, source, history, import, upgrade, or run for a step that went on in the chain. |
| `source` (optional) | The waiting-file source; absent for folders.inbox. |
| `join` | Whether the entry waits for several parents. |
| `requires_success` | Whether it runs only if every step it waits for succeeded. |
| `project_use` (optional) | none or project, when that was chosen beside the text; absent when the front matter decides. |
| `project` (optional) | The ID of the project chosen beside the text. |

### `queue.changed`

**info**. The name or copied text of a prompt in the chain changed, or the steps of runs it waits for, or whether it requires their success, or the project chosen beside its text.

| Field | Meaning |
|---|---|
| `entry` | The chain entry ID. |
| `file` | The current prompt name. |
| `bytes` | The current prompt size. |
| `was` (optional) | The earlier name, when it changed. |
| `after_steps` (optional) | How many steps of runs it waits for now, when that changed. |
| `requires_success` (optional) | Whether it runs only if every step it waits for succeeded, when that changed. |
| `project_use` (optional) | none, project, or prompt when the front matter decides now, when that changed. |
| `project` (optional) | The ID of the project chosen beside the text, when that changed. |

### `queue.removed`

**info**. A prompt was removed from the chain and its successors were spliced to its parents.

| Field | Meaning |
|---|---|
| `entry` | The removed chain entry ID. |
| `file` | The removed prompt name. |
| `spliced` | How many parent links it had to hand on to its successors. |

### `queue.imported`

**info**. Waiting files were added to the chain by an upgrade or an explicit import.

| Field | Meaning |
|---|---|
| `why` | upgrade or api. |
| `entries` | How many entries were added. |
| `chains` | How many chains were added. |
| `left` (optional) | Up to 20 waiting files that stayed waiting, because their chain has an issue or the queue could not take them all. |

### `queue.held`

**warn**. A start left a prompt in the chain, because it cannot run. The prompts that wait for it stay too, and the others started. It is tried again when the chain or the settings change.

What to do: Open the prompt on the Prompts page and correct or remove it.

| Field | Meaning |
|---|---|
| `entry` | The chain entry ID. |
| `file` | The prompt name in the chain. |
| `behind` | How many prompts stay in the chain because they wait for one that cannot run. |
| `err` | The full error text, at most 2,000 characters. |

### `queue.save_failed`

**error**. A change of the chain could not be saved.

What to do: Check the permissions and free space of the results folder.

| Field | Meaning |
|---|---|
| `file` | The queue.json file. |
| `action` | add, change, remove, take, or import. |
| `err` | The full error text, at most 2,000 characters. |

### `queue.state_failed`

**error**. The saved chain could not be loaded or was invalid, so no run starts.

What to do: Fix or remove the file and restart NightAgent; until then nothing starts.

| Field | Meaning |
|---|---|
| `file` | The queue.json file. |
| `err` | The full error text, at most 2,000 characters. |

## Projects

### `project.created`

**info**. A project was added and saved.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `name` | The name of the project. |
| `kind` | Where its folder came from: folder, empty or clone. |
| `managed` | Whether NightAgent made the folder. |
| `temporary_days` (optional) | How many days without activity a temporary project has. |
| `duration_ms` | How long the add took. |

### `project.create_failed`

**warn**. NightAgent could not make the folder of a new project, or stopped before it was finished. The project is in the list as failed, and no prompt can use it.

What to do: Read err and correct the projects folder. Then press Try again, or remove the project.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `kind` | Where its folder was to come from: empty. |
| `stage` | Where it failed: root (the projects folder cannot be used), no_answer (the disk did not answer in time), staging, token, work, context, rename or sync (the parts of the folder, in this order), check (the finished folder is not the right one) or start (NightAgent stopped during the create, and the next start could not finish it). |
| `err` | The full error text, at most 2,000 characters. |

### `project.changed`

**info**. A project was changed and saved. The fields name what changed, without the values; only the message has the name of the project.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `changes` | The properties that changed: name, path, description, context, decisions, defaults, one_at_a_time or temporary. |

### `project.removed`

**info**. A project was removed from the list. Its ID is not used again.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `name` | The name of the project. |
| `files_kept` | Whether its folder was left as it is. |

### `project.expiring`

**info**. A warning of a temporary project began, because nobody worked in it for a while. It is written once for each warning. After the end and a whole warning the folder goes to the trash. It can be restored from there until its days in the trash are over, and then it is deleted for good.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `expires_at` | When its days without activity end. |
| `trash_at` | The earliest time at which its folder goes to the trash. |
| `bytes` | The size of the files in its folders. |
| `files` | How many files they have. |

### `project.measure_failed`

**warn**. The files of a temporary project could not be measured, so no new warning begins and the last size stays. It is written once for each try, which comes once a day. When the time of the project is over the service looks each hour, and project.held has the reason.

What to do: Read why. time: check that the disk answers, or move files out of the project. replaced: bring back the folder that NightAgent made. unreadable: read err and correct the permissions or the disk.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `why` | time (it took more than 60 seconds, or an earlier look at the folder still hangs), replaced (the folder is gone, or is not the one that NightAgent made for the project) or unreadable (anything else, see err). |
| `err` | The full error text, at most 2,000 characters. |

### `project.held`

**info**. The time of a temporary project is over, a whole warning has passed, and something keeps the project. The service looks once an hour. It writes one event for each reason when it finds it, and another one when the reason went away and came back, or when the time of the project is over anew. Without a reason the folder goes to the trash. It is also written when the service ends a move that the user began and the folder could not go, and when the days in the trash are over and something keeps the folder there. Without a reason that folder is deleted for good.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `why` | mark (the projects folder cannot be used, or its mark is not the one of the list), replaced (the folder is gone, is not the one that NightAgent made for the project, or is not in the projects folder of the settings), unreadable (something in the folder, or the list of mounted disks, could not be read), time (the look at the folder took more than 60 seconds, or an earlier one still hangs), mounted (another disk or folder is mounted in the folder), git (there is a git repository in it, which NightAgent does not check yet), in_use (an unfinished run, a prompt of the chain or a schedule uses it, also a schedule that is off), unknown (NightAgent cannot know whether something uses it), busy (a download, a push or a clone works in it), changed (the folder was not the same after its move to the trash, so it went back), not_moved (the folder could not be moved), name_taken (the folder was not the same after its move, and it stays in the trash because something else has its old name), touched (something in the folder changed while it was in the trash, so it is not deleted by itself), or not_managed, not_temporary or machine (the list of projects does not say any more that NightAgent made the folder in the trash on this machine and may delete it). |
| `problem` (optional) | What could not be read or was not as it must be: for mark, replaced, unreadable, time, unknown, changed, not_moved and name_taken. |

### `project.trashed`

**info**. The folder of a project was moved to the folder .trash in the projects folder, and checked there again. No prompt can use the project until it is restored. After its days in the trash the folder is deleted for good.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `bytes` | The size of its files. |
| `files` | How many files it has. |
| `why` | expired (the time of a temporary project was over) or user (the user moved it there). |
| `delete_at` | The earliest time at which it is deleted for good. Time in which NightAgent was off moves it. |

### `project.restored`

**info**. The folder of a project came back from the trash. The days of a temporary project start again.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |

### `project.deleted`

**info**. The folder of a project was deleted for good after its days in the trash. The project is removed from the list, and its history, answers and reports stay.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `name` | The name of the project. |
| `bytes` | The size that its files had. |
| `files` | How many files it had. |
| `why` | grace_over (the days in the trash were over). |
| `last_activity` | When somebody or something last worked in the project. |

### `project.kept`

**info**. A temporary project became one that stays.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `was_expiring` | Whether a warning stood. |

### `project.delete_failed`

**warn**. The folder of a project could not be moved to the trash, or a move to or from the trash, or the deletion from the trash, began and could not be ended. After a deletion began a part of the files may be gone. The message says whether the service tries again within the hour: it does not for a move that the user asked for and that did not begin. A reason that stops a deletion is written once.

What to do: Check the permissions of the projects folder and of the folder in path, and read err.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `path` | The folder of the project outside the trash, or its folder in the trash for a deletion. |
| `stage` | Where it stopped: move (the folder did not go), root (the projects folder cannot be used), look (it is not known where the folder is, or whether it is still the same), back (the folder could not go back), delete (something in the folder could not be deleted), sync (the disk did not confirm the move or the deletion) or save (the list of projects could not be saved). |
| `err` | The full error text, at most 2,000 characters. |

### `project.unavailable`

**warn**. A prompt names a project that cannot be used, so its attempt ended before the harness started and is not tried again. It never works in another folder.

What to do: Bring the folder back or change the project, then press Retry.

| Field | Meaning |
|---|---|
| `project` | The ID of the project. |
| `why` | list_unreadable, unknown, removed, trashed, not_ready, machine (its folder is on another machine), ssh (the harness runs on another machine through nightagent-ssh), no_answer, missing, not_folder, denied (NightAgent may not open the folder, or could not check that it is the one that it made), moved (the path leads to another folder now), own_folder (NightAgent uses the folder itself), replaced (the folder is not the one that NightAgent made for the project) or outside (the workdir leads out of the project). |
| `path` (optional) | The folder of the project, or the workdir in it. |
| `err` | The full error text, at most 2,000 characters. |

### `project.save_failed`

**error**. A change of the projects could not be saved, so no project changes until NightAgent is restarted.

What to do: Check the free space and permissions of the results folder, then restart NightAgent.

| Field | Meaning |
|---|---|
| `file` | The projects.json file. |
| `action` | add, change, remove, retry, trash, restore, keep, delete, start when a start finished what the last stop cut short, sweep when the hourly look at the temporary projects and the trash was to be saved, or run when the time of the last run of a project was to be saved. |
| `err` | The full error text, at most 2,000 characters. |

### `project.state_failed`

**error**. The saved projects could not be loaded or were invalid, so no project changes.

What to do: Fix the file and restart. Until then no project changes and nothing is deleted.

| Field | Meaning |
|---|---|
| `file` | The projects.json file. |
| `err` | The full error text, at most 2,000 characters. |

## History

### `history.copied`

**info**. folders.archive changed, and the prompt copies of earlier runs were copied to the new folder. The old folder is as it was.

| Field | Meaning |
|---|---|
| `from` | The folder before. |
| `to` | The folder now. |
| `runs` | The runs copied. |

### `history.copy_failed`

**warn**. folders.archive changed, but not all prompt copies of earlier runs could be copied to the new folder. The next start tries again.

What to do: The copies are safe in the old folder. Check that its disk is mounted, that both folders can be read and written and that there is free space, then restart NightAgent.

| Field | Meaning |
|---|---|
| `from` | The folder before. |
| `to` | The folder now. |
| `runs` | The runs copied before the problem. |
| `err` | The full error text, at most 2,000 characters. |

### `history.removed`

**info**. The prompt copies of old runs were removed, one record per retention round.

| Field | Meaning |
|---|---|
| `runs` | How many runs lost their prompt copies. |
| `files` | How many prompt files were removed. |
| `bytes` | Their size together. |
| `keep_days` | The history.keep_days value for this round. |

### `history.remove_failed`

**warn**. Prompt copies or retention leftovers could not be removed. err is the first error.

What to do: Check the permissions and free space of the archive folder.

| Field | Meaning |
|---|---|
| `runs` | How many runs had a removal failure. |
| `paths` | At most 5 paths that could not be read, marked, moved or removed. |
| `err` | The full error text, at most 2,000 characters. |

## Reports, the model and the tests

### `report.ready`

**info**. A report was written.

| Field | Meaning |
|---|---|
| `duration_s` | Seconds the report took. |
| `calls` | Calls to the model server. |
| `prompt_tokens` (optional) | Tokens sent, as the server counted them. |
| `completion_tokens` (optional) | Tokens of the answers, as the server counted them. |
| `model` | The model used for Report generation. |
| `estimated_tokens` | Whether lengths were estimated, because the server has no /tokenize. |

### `report.failed`

**warn**, folds. A report failed and is tried again later.

Repeats fold when `run`, `step`, `schedule`, `err` and `status` are the same.

What to do: Test the Report generation connection in Settings › LLM models.

| Field | Meaning |
|---|---|
| `retry_at` | When it is tried again. |
| `calls` | Calls to the model server. |
| `status` (optional) | The HTTP status of the model server, if it answered. |
| `err` | The full error text, at most 2,000 characters. |

### `report.incomplete`

**warn**. A report was written, but not from everything. err says what is missing. Comes together with report.ready.

What to do: Open the answer on the step page. Regenerate the report if the cause is gone.

| Field | Meaning |
|---|---|
| `missing` | What the report lacks: answer, session, session_cut, session_removed or summary. |
| `err` | The full error text, at most 2,000 characters. |

### `report.requeued`

**info**. The operator asked for a new report.

### `model.called`

**debug**. One call to the model server.

| Field | Meaning |
|---|---|
| `endpoint` | The path that was called, such as /v1/chat/completions. |
| `status` (optional) | The HTTP status, if the server answered. |
| `duration_ms` | How long the call took. |
| `prompt_tokens` (optional) | Tokens sent, as the server counted them. |
| `completion_tokens` (optional) | Tokens of the answer, as the server counted them. |
| `purpose` | report, chat, settings, mcp or test. |

### `model.test_passed`

**info**. The connection test of the model worked.

| Field | Meaning |
|---|---|
| `model` | The model that was tested. |
| `duration_ms` | How long the test took. |

### `model.test_failed`

**warn**. The connection test of the model failed.

What to do: Test the connection in Settings › LLM models after checking its URL, token and model ID.

| Field | Meaning |
|---|---|
| `model` | The model that was tested. |
| `status` (optional) | The HTTP status, if the server answered. |
| `duration_ms` | How long the test took. |
| `err` | The full error text, at most 2,000 characters. |

### `harness.test_passed`

**info**. The test of the harness worked.

| Field | Meaning |
|---|---|
| `harness` | The harness. |
| `duration_ms` | How long the test took. |

### `harness.test_failed`

**warn**. The test of the harness failed.

What to do: Run the command as the service account on the VM.

| Field | Meaning |
|---|---|
| `harness` | The harness. |
| `exit_code` (optional) | Its exit code, if it ended. |
| `last_lines` (optional) | The last lines of its output, secrets hidden: at most 8 of 300 characters. |
| `duration_ms` | How long the test took. |
| `err` | The full error text, at most 2,000 characters. |

## The chat of the Activity page

### `chat.answered`

**info**. A question about the logs was answered. Never the question itself.

| Field | Meaning |
|---|---|
| `calls` | Calls to the model server for the question, the answer included. |
| `prompt_tokens` | Tokens sent for the question, as the server counted them or as estimated. |
| `completion_tokens` | Tokens of the replies, as the server counted them or as estimated. |
| `duration_ms` | How long the calls of the question took together. |

### `chat.failed`

**warn**. A model call of the chat failed.

What to do: Test the Activity inquiry connection in Settings › LLM models.

| Field | Meaning |
|---|---|
| `status` (optional) | The HTTP status of the model server, if it answered. |
| `kind` | The kind of the call: action, notes or answer. |
| `err` | The full error text, at most 2,000 characters. |

## Schedules

### `schedule.triggered`

**info**. A start comes due: of the chain, inside the working hours, or of a schedule. Written before the run is made, so it has no run. One of run.started, run.nothing_to_start or run.not_started follows. A start of the chain that failed is tried again without this record.

| Field | Meaning |
|---|---|
| `kind` | nightly for the chain, or recurring. |
| `due_at` | When it was due: for the first start of the working hours, their opening. |
| `late_s` | Seconds between the due time and the start. |
| `revision` (optional) | The version of the schedule. |

### `schedule.waiting`

**info**. A schedule came due, but another run is working. It starts after that. One record per date.

| Field | Meaning |
|---|---|
| `due_at` | When it was due. |
| `active_run` | The run it waits for. |

### `schedule.missed`

**warn**. NightAgent was not running in any part of the last working hours, so nothing started in them. What waits starts in the next ones. err is "NightAgent was not running from 17:00 to 07:30"

What to do: Use Run now if the work cannot wait for the next working hours. Then look why NightAgent was off: the records before this one say how it stopped.

| Field | Meaning |
|---|---|
| `due_at` | When the working hours that were missed opened, the newest ones if several were. |
| `last_record_at` | The time of the last record before this start. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.skipped`

**info**. A date passed while the previous run of the same schedule was still working.

| Field | Meaning |
|---|---|
| `due_at` | The date that was left out. |
| `previous_run` | The run that was still working. |

### `schedule.evaluated`

**info**. An eval happened: the script of a schedule ran and gave its next date.

| Field | Meaning |
|---|---|
| `for` | next_run: its next date; save: a change that is being saved. |
| `next_at` | The date that the script gave. |
| `duration_ms` | How long the script ran. |
| `revision` | The version of the schedule. |
| `used` | false: the schedule was changed meanwhile, so the date is not used. |

### `schedule.eval_failed`

**error**. The next date could not be worked out.

What to do:

- when `code` is `calculation_failed`: Calculate the schedule again on the Schedules page.
- when `code` is `no_occurrence`: The rule never matches a date. Change it on the Schedules page.
- when `code` is `runtime_unavailable`: Node.js could not start. Check that the service account can run it (the installer adds one when the host has none), then restart NightAgent.
- when `code` is `script_error`: The script threw an error. Fix it on the Schedules page, then save it again.
- when `code` is `script_limit`: The script used more memory than it may. Make it simpler, then save it again.
- when `code` is `script_output`: The last line the script prints must be one date and time with an offset after AFTER, such as 2026-12-18T08:00:00Z.
- when `code` is `script_syntax`: The script has a syntax error. Fix the line that the error names.
- when `code` is `script_timeout`: The script did not finish in time. Make it simpler, then save it again.

| Field | Meaning |
|---|---|
| `for` | next_run: its next date; save: a change that is being saved. |
| `effect` | blocked: the schedule does not run until it is changed or calculated again; save_refused: the old version stays in use. |
| `code` | script_timeout, script_limit, script_error, script_syntax, script_output, no_occurrence, runtime_unavailable or calculation_failed. |
| `type` | The type of the schedule, such as script or cron. |
| `revision` | The version of the schedule. |
| `duration_ms` (optional) | How long the script ran, if it ran. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.changed`

**info**. A new version of a schedule is in use, from the app or the folder, or it is calculated again.

| Field | Meaning |
|---|---|
| `change` | added, edited, enabled, disabled, removed or recalculated. |
| `revision` | The version now in use. |
| `type` | The type of the schedule. |

### `schedule.invalid`

**warn**. A schedule in the folder cannot be used.

What to do: Open the schedule and fix what the message names.

| Field | Meaning |
|---|---|
| `code` | What is wrong, as the Schedules page names it. |
| `file` (optional) | The file with the problem. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.save_failed`

**error**. A schedule could not be saved.

What to do: Check the free space and permissions of the scheduled folder, then load the schedule again.

| Field | Meaning |
|---|---|
| `err` | The full error text, at most 2,000 characters. |

### `schedule.save_unfinished`

**warn**. An interrupted save could not be finished or cleaned up.

What to do: Keep what you need from the folder it names, then remove that folder.

| Field | Meaning |
|---|---|
| `folder` | The folder of the interrupted save. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.state_repaired`

**warn**. After a crash, the saved state of a schedule did not know its last run and was corrected. err is "the state was older than the last run"

What to do: Nothing to do. The run is not repeated.

| Field | Meaning |
|---|---|
| `last_run` | The run that the state did not know. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.state_damaged`

**error**. The saved state of a schedule cannot be read, so it does not run.

What to do: Restore or remove the file, then restart NightAgent.

| Field | Meaning |
|---|---|
| `file` | The state file. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.state_failed`

**error**, folds. NightAgent could not read or write when the working hours last started.

Repeats fold when `run`, `step`, `schedule`, `err` and `file` are the same.

What to do: Check the free space and permissions of the results folder. Starts are not affected while NightAgent keeps running.

| Field | Meaning |
|---|---|
| `file` | The file that remembers the first start of the working hours. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.suspended`

**error**. No schedule starts until the folder or its state works again.

What to do: Check that the scheduled folder is mounted and can be read and written. It goes on by itself. If it does not, restart NightAgent.

| Field | Meaning |
|---|---|
| `reason` | folder: it cannot be read, or another folder is in its place; state: a state cannot be saved; run: a run could not be made. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.resumed`

**info**. Schedules start again.

| Field | Meaning |
|---|---|
| `suspended_s` | Seconds they were suspended. |

### `schedule.missing`

**error**. A start found none of the schedules that NightAgent knew, as when a share is not mounted. They are kept and do not run.

What to do: Check that the folder of the schedules is mounted. They go on when it is there. If you removed all schedules yourself, add one, then restart NightAgent.

| Field | Meaning |
|---|---|
| `schedules` | How many known schedules are missing. 0 when only the mark of an earlier start says so. |
| `err` | The full error text, at most 2,000 characters. |

### `schedule.unavailable`

**error**. Schedules are off for this start of the service. The inbox works.

What to do: Read the error, then restart NightAgent.

| Field | Meaning |
|---|---|
| `err` | The full error text, at most 2,000 characters. |

## MCP and hooks

### `mcp.confirmed`

**info**. A session confirmed a plan over MCP, and the change was made. The records of the change itself follow it or came just before.

| Field | Meaning |
|---|---|
| `action` | add, remove, start, rerun, pause, resume or cancel. |
| `entry` (optional) | The entry of the chain that was added or removed. |

### `mcp.asked`

**info**. The MCP assistant answered a session or prepared a plan for it. It changed nothing. Never the request or the answer.

| Field | Meaning |
|---|---|
| `request_chars` | How many characters the request had. |
| `calls` | How many calls of the model it took. |
| `actions` | What the model did, such as look run or plan add. |
| `outcome` | answer or plan. |
| `duration_ms` | How long it took. |

### `mcp.ask_failed`

**warn**. The MCP assistant could not answer a session. Never the request or the answer.

What to do: Test the model of the use MCP assistant in Settings › LLM models, or choose another. Without one, sessions use the other tools.

| Field | Meaning |
|---|---|
| `request_chars` | How many characters the request had. |
| `calls` | How many calls of the model it took. |
| `actions` | What the model did, such as look run or bad reply. |
| `kind` | model_error, timeout, bad_answer, gave_up or internal_error. |
| `status` (optional) | The HTTP status of the model server, if it answered with an error. |
| `duration_ms` | How long it took. |
| `err` | The full error text, at most 2,000 characters. |

### `hook.delivered`

**info**. A hook of Settings › Connect an AI was told of an event: its command ended well, or its address answered with a 2xx status.

| Field | Meaning |
|---|---|
| `hook` | The ID of the hook. |
| `type` | command or webhook. |
| `for` | The event, by its MCP name such as step_finished. |
| `test` (optional) | true for a test from the page. |
| `status` (optional) | The HTTP status of the address. |
| `duration_ms` | How long it took. |

### `hook.failed`

**warn**. A hook could not be told of an event. There is no second try. Never the command or the address.

What to do: Use Test on Settings › Connect an AI. A command needs its full path and mcp.hook_commands.

| Field | Meaning |
|---|---|
| `hook` | The ID of the hook. |
| `type` | command or webhook. |
| `for` | The event, by its MCP name such as step_finished. |
| `test` (optional) | true for a test from the page. |
| `kind` | timeout, unreachable, http_status, exit_status, not_started, commands_off, bad_argument, rate_limit or too_many. |
| `status` (optional) | The HTTP status of the address. |
| `duration_ms` | How long it took. |
| `err` | The full error text, at most 2,000 characters. |

## The log itself

### `log.removed`

**info**. Old log files or step logs were removed, one record per round and kind.

| Field | Meaning |
|---|---|
| `kind` | records: NightAgent's own files; sessions: the output of steps. |
| `files` | How many files were removed. |
| `bytes` | Their size together. |
| `because` | age or size, or "age, size" when a round removed files for both. |

### `log.remove_failed`

**warn**. Old files could not be removed, one record per round and kind. err is the first error.

What to do: Check the free space and permissions of the log folder.

| Field | Meaning |
|---|---|
| `kind` | records or sessions. |
| `files` | How many files could not be removed. |
| `paths` | At most 5 of them. |
| `err` | The full error text, at most 2,000 characters. |

### `log.write_failed`

**error**. The log cannot be written. Only in the journal and on the Activity page.

What to do: Check the free space and permissions of the log folder.

| Field | Meaning |
|---|---|
| `file` | The log file. |
| `err` | The full error text, at most 2,000 characters. |

### `log.write_resumed`

**warn**. The log can be written again. err is the earlier error. Written at every level, like service.*, because it marks a gap in the files.

What to do: The missing records are in the system journal.

| Field | Meaning |
|---|---|
| `missed` | Records that went to the journal only. |
| `since_at` | When writing began to fail. |
| `err` | The full error text, at most 2,000 characters. |

## source

### `source.collected`

**info**. A by-name source was read and its runnable prompts were taken for this start.

| Field | Meaning |
|---|---|
| `source` | The source ID. |
| `taken` | The runnable prompts taken. |
| `held` | The prompts held by another NightAgent. |
| `duration_ms` | Milliseconds spent collecting the source. |

### `source.skipped`

**warn**. A by-name source was skipped, while the start continued with other sources.

What to do: Check the source status and its waiting prompt, then start another run.

| Field | Meaning |
|---|---|
| `source` | The source ID. |
| `reason` | unavailable, timeout, invalid_prompt, too_many, or name_clash. |
| `file` (optional) | The invalid prompt, when one caused the skip. |
| `duration_ms` | Milliseconds spent before the source was skipped. |
| `err` | The full error text, at most 2,000 characters. |

### `source.publish_failed`

**warn**, folds. A step's outputs could not be copied to its source and are queued for another try.

Repeats fold when `run`, `step`, `schedule`, `err` and `source` are the same.

What to do: Check the source's output access and free space; NightAgent retries, and gives up after 100 failed tries or 4 days of trying.

| Field | Meaning |
|---|---|
| `source` | The source ID. |
| `retry_at` | When the next copy is due. |
| `tries` | Failed copy attempts. |
| `duration_ms` | Milliseconds spent copying outputs. |
| `err` | The full error text, at most 2,000 characters. |

### `source.gave_up`

**error**, folds. A step's outputs could not be copied to its source after too many tries or too long, and NightAgent stopped trying.

Repeats fold when `run`, `step`, `schedule`, `err` and `source` are the same.

What to do: Fix the source's output access, space or network, then switch the source on if it is off and use Copy now on the step; a changed connection of the source or a restart also tries again.

| Field | Meaning |
|---|---|
| `source` | The source ID. |
| `tries` | Failed copy attempts. |
| `first_failed_at` | The first of these failures, moved on by the time in which nothing was tried. |
| `duration_ms` | Milliseconds spent on the last try. |
| `err` | The full error text, at most 2,000 characters. |

### `source.published`

**debug**. A step's outputs were copied to its source.

| Field | Meaning |
|---|---|
| `source` | The source ID. |
| `files` | Regular files copied. |
| `duration_ms` | Milliseconds spent copying outputs. |

## ui

### `ui.error`

**error**, folds. The page had an uncaught error or unhandled promise rejection; the record has its kind and source place, not its free text.

Repeats fold when `run`, `step`, `schedule`, `err` and `page` are the same.

What to do: Reload the page. If it happens again, download this range and report it.

| Field | Meaning |
|---|---|
| `page` | The hash route where the error happened. |
| `detail` (optional) | More information supplied by the page, cut. |
| `err` | The full error text, at most 2,000 characters. |

### `ui.request_failed`

**warn**, folds. The page asked the server for something and was refused.

Repeats fold when `run`, `step`, `schedule`, `err`, `method`, `path`, `status` and `page` are the same.

What to do: Try the action again. If it keeps failing, check nearby records for the cause.

| Field | Meaning |
|---|---|
| `method` | The HTTP method. |
| `path` | The path of the request, without its query. |
| `status` | The HTTP status, or 0 when no answer arrived. |
| `page` | The hash route where the call failed. |
| `err` | The full error text, at most 2,000 characters. |

### `ui.notice`

**warn**, folds. The page showed an error notice; its fixed visible text is recorded without the notice detail.

Repeats fold when `run`, `step`, `schedule`, `err` and `page` are the same.

What to do: Follow the notice. Check nearby records when it does not explain the cause.

| Field | Meaning |
|---|---|
| `page` | The hash route where the notice appeared. |
| `detail` (optional) | More information supplied by the notice, cut. |
| `err` | The full error text, at most 2,000 characters. |

## Rows of a step's session

The Activity page makes these rows from the lines of a step's session. They are never written to the log files, so they have no `err` and no hint.

### `session.attempt`

**info**. NightAgent began an attempt.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.note`

**info**. Another line of NightAgent in the step log.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.started`

**info**. The harness opened or continued a session.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |
| `model` (optional) | The model of the session. |

### `session.said`

**info**. Text of the agent.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.tool_called`

**info**. The agent used a tool.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |
| `call` (optional) | The call id of the tool, which joins a call to its result. |
| `tool` (optional) | The name of the tool, such as Bash. |
| `input` (optional) | The command, file or first argument of the call, cut. |

### `session.tool_failed`

**warn**. A tool gave an error. The message names the command it belongs to.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |
| `call` (optional) | The call id of the tool, which joins a call to its result. |
| `tool` (optional) | The name of the tool, such as Bash. |
| `input` (optional) | The command, file or first argument of the call, cut. |
| `output` (optional) | The end of the result of the tool, cut. |
| `exit_code` (optional) | The exit code of a command. |
| `duration_ms` (optional) | How long it took. |

### `session.tool_result`

**debug**. A tool gave a result.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |
| `call` (optional) | The call id of the tool, which joins a call to its result. |
| `tool` (optional) | The name of the tool, such as Bash. |
| `output` (optional) | The end of the result of the tool, cut. |
| `exit_code` (optional) | The exit code of a command. |
| `duration_ms` (optional) | How long it took. |

### `session.thought`

**debug**. Reasoning text of the model.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.compacted`

**info**. The harness shortened its context.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.problem`

**warn**. The harness reported a problem and went on.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.finished`

**info**. The harness ended its turn.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |
| `turns` (optional) | The turns of the session. |
| `duration_ms` (optional) | How long it took. |
| `prompt_tokens` (optional) | Tokens that the harness sent. |
| `completion_tokens` (optional) | Tokens that the model wrote. |
| `cost_usd` (optional) | What the harness says the session cost, in US dollars. |
| `model` (optional) | The model of the session. |

### `session.failed`

**error**. The harness ended its turn with an error. The reason is the one NightAgent itself gave the attempt.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |
| `exit_code` (optional) | The exit code of a command. |
| `turns` (optional) | The turns of the session. |
| `duration_ms` (optional) | How long it took. |
| `prompt_tokens` (optional) | Tokens that the harness sent. |
| `completion_tokens` (optional) | Tokens that the model wrote. |
| `cost_usd` (optional) | What the harness says the session cost, in US dollars. |
| `model` (optional) | The model of the session. |

### `session.stderr`

**warn**. A line on standard error.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.output`

**info**. Plain text of a harness that writes no JSON.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

### `session.other`

**debug**. Any other line. The message gives its type and subtype.

| Field | Meaning |
|---|---|
| `attempt` | The attempt of the step, counted by the lines [NightAgent] attempt at. |

## Adding an event

A feature that logs adds its events to `events.go` and follows these rules. The tests check what they can.

1. The word before the dot is an area of the product, from `eventAreas`. The word after it says what happened, in the past: `started`, `done`, `failed`, `skipped`, `changed`.
2. One event has one level and one meaning. Something that can pass or fail is two events.
3. Every `warn` and `error` has `err` and a hint that a person can act on, or that says there is nothing to do.
4. A feature that runs by itself has at least: triggered, finished with counts and duration, each way to fail, and skipped with the reason. Then "why did nothing happen?" has an answer.
5. Something that is normal for some operators is `info`. At most a few `info` records per run, step or schedule date; more is `debug`.
6. Never rename an event or change its meaning, because queries use the names. Add a new one and mark the old one `Retired`.
7. A test causes it with `addEventCases`, the code writes it with `events.emit`, and `make event-docs` writes this page again. `make test` fails until all three are there.
