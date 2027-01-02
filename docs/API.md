# HTTP API

Prepend `server.base_path` to API, UI and file routes. `GET /healthz` is also available at the listener root. If configured, include HTTP Basic Auth on app and API requests. JSON mutations require `Content-Type: application/json`; prompt-file uploads instead require `application/octet-stream`.

| Method and path | Request and response |
| --- | --- |
| GET /healthz | Returns `{"status":"ok"}` or HTTP 503 if state could not be persisted. |
| GET /api/status | Returns `runs`, `timezone`, `pattern`, `healthy`, `data_at_risk` (only `true`, while the Data folder is outside the container's volume), a `queue` summary of the chain, a `recurring` summary, `start` (`{"ok":true}` or `{"ok":false,"code":"…"}` where `code` is `nothing_scheduled`, `run_active` or `fault`), and [`hours` and `nightly`](#working-hours). `next` is when the working hours open next, and is left out when `nightly.ok` is false. Timestamps use RFC 3339. Add `?limit=N` for the newest N runs plus any unfinished one. A step has `after` when it waits for named parents, `after_steps` (`run`, `step`) when it waited in the chain for steps of earlier runs, `entry` when it came from the chain, `page: true` when its answer holds an HTML page, and `report_at` when its report was last written. A step with `status: "queued"` has `waits_for: "lane"` while it is ready and only [a free lane](#several-prompts-behind-one-step) is missing, and `waits_for: "project"` while another step works in its folder and [one at a time](PROJECTS.md#one-at-a-time) holds it back. With `"project"` there is `behind`: `{"run", "step", "label", "project"}`, the step that has the folder, its number with the letter of its chain (such as `1a`, or its file name without `.md` when the prompt runs by its file name) and the name of its project. A step with `status: "running"` has `waits_for: "folder"` while it waits to go on with its session, because [its output folder does not answer](CONFIG.md#the-output-folder-check). A step has `output` when its log was cut at `logs.step_max_mb` (`state` `cut`, with `limit_mb`) or removed after `logs.step_keep_days` (`state` `removed`, with `keep_days`), and `at` says when. Send the `ETag` back in `If-None-Match` to get HTTP 304 while nothing changed. |
| GET /api/runs | Returns `items` and `next_cursor`, newest first. Accepts `limit` (1 to 200, default 50) and `cursor`. |
| GET /api/runs/{run} | Returns one run. A step from a [source](#sources) other than the default has `source`, and `publish` when its answers are copied there, see [Copies of answers](#copies-of-answers). A step of a run that took its prompts from the sources, the default one too, has `source_digest`, the SHA-256 in hex of the prompt text that the run has; for a prompt that was edited in the chain, that is the edited text. Steps of earlier releases can lack it. A step that runs a copy whose original stayed in its source has `original_left` (left out otherwise), a SHA-256 in hex that stands for the folder where it stayed: the start did not take the original. A later start that finds a file with that name and text in the same folder, and an older time than the run, removes it and does not run it. The mark is cleared when the original is gone, or when it is a new prompt because its text, its time or its files changed. It counts only while the source gives its prompts away (`snapshot` `move`, not read only); see [Prompt sources](SOURCES.md). Runs started by a schedule have an `origin`. A step that works in a project, named by its text or [chosen beside it](#choose-a-project-for-a-queued-prompt), has `project`: `id`, `name`, `machine`, `path` (`""` when the project was not known), `inode`, `workdir` and `problem`, as the step recorded them, see [What a step records](PROJECTS.md#what-a-step-records). `problem` is left out while the project can be used, `inode` and `workdir` until the folder was looked at. `workdir` is also left out when the prompt works in the folder of the project itself. A choice that was made beside the text is on the step as `project_choice` (`use`, and `id` with `"project"`). A run has `trigger` (`schedule` for a start of the chain inside the working hours, `manual`, `recurring`, `immediate` or `rerun`; runs of earlier releases have none) and, once `history.keep_days` removed its prompt copies, `archive` (`state` `removed`, with `at` and `keep_days`). A step made from a kept copy of [History](#history) has `rerun_of` (`run`, `step` and `edited`). A step with prompt files has `files` (`count`, `bytes`, and SHA-256 `digest`). A step that got a [folder of its own](CONFIG.md#the-output-folder-check) has `output_id`, the 16 characters of the folder name, and, after its last attempt, `output_files`: `count`, the files that were counted, and `more`, which is `true` when there were more or the count stopped early. `told_output` holds the folder the session was told, and `machine` when the harness works on another machine (the value of `NIGHTAGENT_SSH_TARGET`, or "the other machine"). A step that has ended and has a folder has `output_line`, one sentence written by NightAgent, such as `New files: 3 in /tmp/k7m2x4q5w3hn6tbd. The system may clean this folder.`, see [New files in the answer and the report](CONFIG.md#new-files-in-the-answer-and-the-report). It is left out when there is nothing to say, and `GET /api/runs`, `GET /api/runs/{run}` and `GET /api/status` all have it. It is not saved in `run.json`. |
| POST /api/runs | Send `{}` or an empty body to start the whole chain now, also outside the working hours: one run takes every prompt of the chain and the inbox files that run by name. Send `{"name":"work.md","content":"…"}` for new text, or `{"source":"team","file":"waiting.md","name":"work.md"}` for a waiting file; `source` may be empty for the Inbox and `name` is optional for a waiting file. These make an `immediate` run. Send `{"history":{"run":"…","step":"…","content":"…"}}` or `{"history_steps":{"run":"…","steps":["…"]}}` to make a `rerun` from kept copies; `content` is optional. Every selection is built like the same add to an empty chain, including its names, chains, links, prompt files, source and `rerun_of`, but the chain and waiting files stay unchanged. The new run has no stop time or cutoff. HTTP 201 returns the run and adds `behind` with the older unfinished run ID when it must wait. Errors use `{"error","code","fields"?,"retryable"}`: `nothing_scheduled`, `run_active`, retryable `start_busy`, `invalid_prompt`, or `start_failed`; selection errors match `POST /api/queue`. `project` beside a selection is the [choice of a project](#choose-a-project-for-a-queued-prompt) as in `POST /api/queue`; without it a history selection keeps the choice of its step. By itself, without a selection, `project` is 400 `invalid_request`. A project that does not exist is not refused here: the step fails. Answers 409 `not_ready` with nothing saved, if the project was there when the request began and has just gone. |
| POST /api/runs/{run}/{pause\|resume} | Send `{}`. Controls dispatch for the run. |
| POST /api/runs/{run}/{prompt}/{cancel\|retry\|rerun\|report} | Send `{}`. Cancels or requeues a step, requeues a chain suffix, or generates a report. Retry and rerun answer HTTP 409 when the run's prompt copies were removed, or a step's copy is missing from the archive, is not a file or cannot be read; nothing of the step is removed then. A step with status `moved` [went on in the chain](#what-the-closing-hours-leave): retry and rerun of it answer HTTP 409, and a rerun of an earlier step leaves it as it is. A rerun also leaves a `done` or `failed` step as it is, with its answer, error, patch and report, when it could not run again ([Run after a failure](#run-after-a-failure)). |
| POST /api/runs/{run}/{prompt}/copy | Send `{}`. Tries a waiting copy of a step's answers to its source at once. Answers HTTP 202, see [Copies of answers](#copies-of-answers). |
| GET /api/log/{run}/{prompt}/stream | SSE with byte-offset event IDs and JSON-encoded log chunks. Reconnection accepts `Last-Event-ID`. `?tail=BYTES` starts at the last lines of a long log. |
| GET /api/prompts | Returns filename, chain, numeric order, validation and metadata. `has_files` is true when the prompt has a sibling `<stem>.files` directory; listing does not walk it. |
| GET /api/prompts/{name} | Returns `name` and `content`. |
| PUT /api/prompts/{name} | Send `{"content":"...","original":"..."}`. Use an empty original for creation; set the old name for an edit or rename. Answers `{"ok":true,"name":"…"}`. For a new prompt, `"draft":true` saves it as a [draft](#drafts), and `name` in the answer is its draft name. A `timeout` that is not a positive duration or a negative `max_retries` returns 422 `invalid_prompt` before the prompt is written, with `fields.timeout` or `fields.max_retries`. Any other problem is saved and shown in the prompt's validation. Creation requires hard links. If two requests try to create the same name, only one succeeds. The other answers 409 `name_taken` with the name in `error` and `fields.name`. With `draft`, 422 `invalid_name` means that a start would take every draft name of this prompt. Renaming carries its `<stem>.files` folder and returns 409 if the target already has one, or if another waiting file already has the new stem. A folder that another waiting file maps to as well stays where it is. |
| DELETE /api/prompts/{name} | Send `{}` to remove a prompt and its `<stem>.files` folder. A folder that another waiting file maps to as well, such as `report.files` for `report.md` and `report.txt`, stays with that file. The folder is renamed aside before the prompt goes and back if the prompt cannot be removed, so a failed delete changes nothing. Once the prompt is gone the folder never comes back: files that cannot all be deleted, such as in a read-only subfolder, stay under a hidden `.nightagent-removed-*` name that the next start or hourly sweep deletes, `prompt.save_failed` says why, and the answer is still 200. A delete cut off by a stop is finished at the next start, and the folder goes back to a prompt that still waits. |
| POST /api/prompts/reorder | Send `{"first":"1a-one.md","second":"2a-two.md"}` to swap order numbers and their files folders. A folder shared with a third waiting file stays where it is, and a folder never moves onto a stem that a third waiting file has (409). |
| GET /api/prompts/{name}/files | Lists the waiting prompt's files as `{items:[{path,bytes}],count,bytes,issue}`. A refused tree has `issue`; an absent folder is an empty list. |
| GET /api/prompts/{name}/files/{path...} | Downloads one file as `application/octet-stream` with `Content-Disposition: attachment` and `X-Content-Type-Options: nosniff`. Links and invalid paths are refused. |
| PUT /api/prompts/{name}/files/{path...} | Send the file bytes as `application/octet-stream`. The body is staged before the waiting prompt and path are rechecked. Replaces one file, creates real parent folders, answers 413 above `files.max_mb`, and answers 422 `invalid_files` when the resulting folder exceeds a files limit. It answers 200 only once the file and every folder made for it are synced to disk; a folder that cannot be synced answers 500. |
| DELETE /api/prompts/{name}/files/{path...} | Send `{}` to remove one file. Omit the path to remove the whole files folder. The tree is validated first and links are never followed. PUT and DELETE answer 409 `files_shared` while another waiting file has the same stem; reading still works. |
| GET /api/sources | Returns the source kinds and the effective source settings, including health, status and environment locks, and `saved_in`, the path of the settings file. Secrets are masked. |
| POST /api/sources | Adds a source. Send the source object described under [Sources](#sources), with the `test_id` of a successful test, and the current sources `ETag` in `If-Match`. |
| PUT /api/sources/{id} | Replaces one source's settings. Its ID and kind cannot change. Send `If-Match`, and a `test_id` when the connection changes. |
| DELETE /api/sources/{id} | Send `{}` with `If-Match`, or say what happens to its prompts in the chain, see [Remove a source](#remove-a-source). The built-in `default` source cannot be removed. Prompts, outputs and claims in a removed source stay there. |
| POST /api/sources/reorder | Send `{"ids":["team","lab"]}` with `If-Match` to set the display order. |
| POST /api/sources/test | Tests a draft source and returns its checks, and a `test_id` for saving it when all pass. This does not save the draft or block status requests. |
| POST /api/sources/host-key | Asks an SSH server for its host key, for a source of kind `sftp`. It signs in nowhere and saves nothing, see [Fetch a host key](#fetch-a-host-key). |
| GET, PUT, DELETE /api/sources/{id}/prompts/{name} | Reads, saves, renames or removes one prompt in a source. The collection route lists that source's prompts. |
| POST /api/sources/{id}/prompts/reorder | Send two names as for `/api/prompts/reorder`. Only folder sources support reordering. Answers 409 `prompt_held` while a start or another NightAgent has one of the prompts, `prompt_changed` when one was replaced meanwhile, and `name_taken` when a new name is in use. |
| GET /api/settings/assist | Whether the Settings assistant can be used, and the instructions that ship with NightAgent. `{ready, code?, reason?, model?, host?, default_prompt, request_chars, prompt_chars, reply, timeout?}`. |
| POST /api/settings/assist | Turns a sentence into proposed values for the Settings form, see [Settings assistant](#settings-assistant). It saves nothing. |
| GET /api/themes | The [themes](THEMES.md) that Settings › Appearance offers: `{folder, themes: [{name, title, colors: {ground, panel, text, accent}, radius}]}`, by name. `folder` is the full path of the themes folder, `title` the first comment of the file or else its name, and the colours and the corner are what the file gives `--color-ink-900`, `--color-ink-800`, `--color-fg`, `--color-accent` and `--radius-ctl`, or `""` where it gives none in the form `#rrggbb` or pixels. Only files that `theme.css` would serve are listed. The built-in look is not in the list; its name is `""`. |
| GET /theme.css | The style sheet of the theme that `ui.theme` names, which the page links. `?name=cyber` answers that theme instead, and `?name=` the built-in look, which is how Settings shows a theme before it is saved. The built-in look, a file that is missing, larger than 256 KB or a link, and a name that is not small letters, digits and hyphens of at most 40 characters all answer 200 with an empty style sheet, so the page is never without a look. Sent with `Cache-Control: no-cache` and an `ETag`. Save a theme with `PUT /api/settings` and `{"ui":{"theme":"cyber"}}`. |
| GET /api/connect | What Settings › Connect an AI shows, see [Connect an AI](#connect-an-ai). |
| POST /api/connect/{token\|revoke\|hook} | Makes or takes back an access token, or tests a hook. |
| POST /mcp | The MCP endpoint, with its own access tokens instead of HTTP Basic Auth. See [Connect an AI session](MCP.md). |
| GET /api/models | Returns model kinds, uses, effective items, environment locks, `saved_in`, and an `ETag`. Tokens and user information in legacy URLs are masked. |
| POST /api/models | Adds a model. Send its successful `test_id` and the current models `ETag` in `If-Match`. |
| PUT /api/models/{id} | Replaces a model. Its ID and kind cannot change. A changed URL, model ID or token needs a matching `test_id`. |
| DELETE /api/models/{id} | Send `{}` with `If-Match`. Deleting `default` clears `report.url`, `report.model` and `report.token`. |
| POST /api/models/test | Tests a draft model and returns `{ok,message,latency_ms,test_id?}`. It does not save the draft. |
| GET /api/settings | Effective saved values, environment override names, restart state, and `harness_presets`. Secrets are masked. The `logs` section and `folders.logs` are the settings of the [log](LOGS.md#settings). `values.schedule.windows` is always a list, `[]` without rows, and each row is in the [exact form](CONFIG.md#different-hours-on-different-days). When a variable decides the hours, `environment["schedule.windows"]` names it: `NIGHTAGENT_SCHEDULE_WINDOWS`, or else the one that sets the days, the start or the stop time. With one of those three the rows of the file are not used and `windows` is `[]`. `warnings` is always a list of problems of the saved settings that did not stop the start, each as `{"setting":"harness.output_dir","text":"harness.output_dir must not be or pass through a symbolic link …"}`. The output folder is the only setting with one now. Each request looks at that folder again, for at most 2 seconds, so a repair clears the warning without a restart. When the saved settings are fine but those in use until the restart are not, the text says so. See [The output folder check](CONFIG.md#the-output-folder-check). Answers an `ETag`, also as `etag`, for the settings of the Settings page; sources and models have their own. |
| PUT /api/settings | Accepts a partial set of section and key values; returns saved values, `restart_required` and `warnings`, with what the check of this save found, as `GET` has them. An output folder that cannot be checked refuses the save with 400 only when the save changes `harness.output_dir`, or brings the problem with a new `folders.*` path or template file. Changed folders are checked first, and missing ones are created. Changing to a non-empty `report.url` requires `report.token` again or an explicit empty token; clearing the URL keeps the saved token. Older `claude.*` names are stored under `harness`; sending both names of one setting is an error. Send that `ETag` in `If-Match` to save only if nothing changed since: an old one answers 412 `settings_changed` and saves nothing. `{"schedule":{"windows":["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]}}` sets the rows of the working hours, and `[]` goes back to `schedule.days`, `schedule.start` and `schedule.stop_after`. A row may be written loosely and is saved in the exact form; a wrong row answers 400 with its number, such as `{"error":"schedule.windows: row 2: pick at least one day"}`, a row that is not text, such as `null` or a number, does too, and more than 14 rows answer `schedule.windows: at most 14 rows`. With `If-Match`, a save that leaves no working hours where there were some, while prompts are in the chain, answers 409 `queue_waiting` and saves nothing: removing the last weekday, or going from rows to no weekday. Without `If-Match` it saves as before. The answer has the new `ETag`. |
| GET /api/folders | The folders of the settings, as the Folders & history page shows them: `folders` with the `path`, `state` (`ready`, `missing`, `read_only`, `not_folder`, `denied`, `no_answer`, `off_volume` in a container, or `off`), `entries`, `free_bytes`, `network` and `issues` of each; the `account` that NightAgent runs as; and `container` with its volumes, or null. `in_use` is the path until the next restart when it differs. |
| POST /api/folders/check | Send `{"folders":{"inbox":"todo"}}`. The same answer for these folders, without saving or creating anything. `changes` lists what a save would do: `from`, `to`, whether it `creates` the folder and how many entries stay behind (`stays`). An issue with the level `error` on a changed folder makes `PUT /api/settings` answer 400. |
| GET /api/output-note | The note that tells a prompt without a project where to put new files, as Settings > Harness shows it: `text` (the text that is used now, the file or the built-in text), `default_text`, `is_default`, `path` (the file of `harness.output_note`, or `""` when it is empty), `editable`, `problem` (one sentence on why the file is not editable or not used, else `""`) and `output_dir` (the saved `harness.output_dir` as a full path, or `""` when it is not set: then only a prompt with an `output_dir` of its own gets the note). The `ETag` header is a hash of the path, of whether the file is there, and of its bytes. |
| PUT /api/output-note | Send `{"text":"..."}` with `If-Match`. Saves the file, making the folders above it when they are missing, and answers as `GET` does with the new `ETag`. The text is stored as sent. It may be at most 4 KiB (bytes), without a NUL byte, and must contain `{output_dir}`: otherwise 422 `invalid_output_note` with `fields.text`. A body that is not UTF-8 is a bad body (400). A file that is there keeps its mode; a new one gets 0640. |
| DELETE /api/output-note | Send `{}` with `If-Match`. Removes the file, so that the built-in text is used, and answers as `GET` does with the new `ETag`. A file that is not there is no error. Both changes: 428 `precondition_required` without `If-Match`, 400 `invalid_request` for a malformed one or a bad body, 412 `revision_changed` when the file or the setting changed since, 409 `not_editable` when `editable` is false (the setting is empty; the file is a symbolic link, cannot be used as a note, or cannot be written; or it is missing and its folder cannot be made), 503 `no_answer` when the disk does not answer or another change of the note does not end. NightAgent overwrites or removes only a file that is a valid note. |
| GET /api/fs/dirs | The folders inside `path`, for the folder picker: `folders`, `places` (where it can start), `writable`, and `more` when there are over 500. Without `path` it is the Data folder; a path that does not exist gives its nearest folder. Never lists files, links or hidden folders. Answers 403 `place_refused` outside the places. |
| POST /api/fs/dirs | Send `{"path":"/mnt/nightagent/inbox"}`. Creates the folder and those above it inside one of the places, and answers 201. |
| GET /api/projects | The [projects](#projects): `items` in the order they were added, each with its stored fields (`id`, `name`, `path` and the others) and `status.folder`, plus `machines`, `managed_root`, `disk` and `issue`. The list's tag is in the `ETag` header. Projects that are neither trashed, deleting nor removed are listed; `?state=removed` lists the removed ones and `?state=trashed` the trashed and deleting ones. |
| GET /api/projects/{id} | One project with its stored fields and `status`, also a removed one. One whose files NightAgent deleted has `deleted`, see [The trash](#projects). The project's own tag is in the `ETag` header. `status.in_use` says [what uses the project](#what-uses-a-project). |
| POST /api/projects | Send `{"name":"Shop site","from":{"kind":"folder","path":"/srv/shop"}}`, without `If-Match`. Adds a project for a folder that exists and answers 201 with the item, its `ETag` and `warnings`. `id`, `description`, `context`, `decisions`, `defaults`, `one_at_a_time` and `dry_run` are optional. |
| PUT /api/projects/{id} | Send the name, the path and the other properties that can be edited, with the project's `If-Match`. It replaces them and answers 200 with the item, its new `ETag` and `warnings`. See [Projects](#projects). |
| DELETE /api/projects/{id} | Send `{}` with the project's `If-Match`. Marks the project `removed` and answers with the list. The folder and its files are not touched. Answers 409 `project_in_use` while anything uses the project, see [What uses a project](#what-uses-a-project). |
| GET /api/projects/{id}/runs | The steps that recorded this project, also after it was removed. Accepts `limit` (1 to 200, default 50) and `cursor`. Returns `items` and `next_cursor`. See [the runs of a project](#the-runs-of-a-project). |
| GET /api/projects/{id}/brief | What the grill step reads about a project: its description, a part of its context folder, the names in its folder, its README, its latest steps and its past answers. Secrets are hidden. See [the brief of a project](#the-brief-of-a-project). |
| POST /api/test/harness | Send `{}`. Runs a tiny prompt with the saved settings. Returns the harness name, its answer and latency. `/api/test/claude` still works. |
| POST /api/test/vllm | Send `{}`. Returns model name, connection result, and latency. |
| GET /results/{run}/{file}.md | Serves the harness's final output as plain text. The same route also serves the `.diff` files that runs of earlier releases saved. |
| GET /responses | Redirects to **Runs** (`#runs`), where every run, answer and report is found. |
| GET /responses/{run}/ | Serves the night overview. `/responses/{run}/index.html` is the same page. |
| GET /responses/{run}/{file}.html | Serves a report. |
| GET /pages/{run}/{file}.html | Serves the HTML page in the answer: the whole answer, or its first complete document in an `html` code block. HTTP 404 if there is none. |

A page from `/pages` runs in a sandbox with its own origin. Its inline scripts and styles work. It cannot call this API, read the app, or load anything from the network. NightAgent adds a short script that opens links to other sites in a new tab.

Encode each filename or run ID separately in URL paths. API errors return JSON with an `error` string. A failure of NightAgent or the share, such as a status 500, also writes a `request.failed` record to the [log](LOGS.md); a wrong name or password writes `login.refused`, without the name that was typed.

## Sources

`GET /api/sources` returns an `ETag` header and the same quoted value in `etag`. It also returns `kinds`, whose field descriptions let a client render each kind, and `items`. The built-in `default` item is always first; other items are ordered by descending priority and then ID. A source item has this shape:

```json
{
  "id": "team",
  "kind": "folder",
  "name": "Team share",
  "enabled": true,
  "priority": 70,
  "schedule_by_name": false,
  "snapshot": "move",
  "read_only": false,
  "timeout": "30s",
  "fields": {"path":"/mnt/team","inbox":"inbox","outputs":"outputs"},
  "builtin": false,
  "environment": {"path":"NIGHTAGENT_SOURCE_TEAM_PATH"},
  "status": {
    "health": "ok",
    "last_read_at": "2026-12-23T16:00:00Z",
    "last_read_ms": 41,
    "waiting": 3,
    "listed_at": "2026-12-23T16:00:00Z",
    "publishing": 0,
    "copies_waiting": 1,
    "copies_failed": 0
  }
}
```

`status` leaves out what is not known:

| Field | Meaning |
| --- | --- |
| `health` | `off`, `unknown`, `ok`, `slow` or `down`, see [Health](SOURCES.md#health). |
| `last_read_at`, `last_read_ms` | The last successful read and how long it took. |
| `last_error_at`, `last_error` | The last failed read, in a plain sentence. |
| `last_start` | What the last start took from this source: `at`, `trigger`, `taken`, `held`, `held_by` (who holds them), and `skipped` or `error`. |
| `waiting`, `listed_at` | The number of waiting prompts, and when they were listed. |
| `publishing`, `copies_waiting`, `copies_failed` | Steps whose answers are being copied now, steps whose copy waits, and steps whose copy gave up (`failed`). Removing the source skips all of them for good, so wait for 0 in all three first. |
| `publish_error`, `publish_error_at` | The last failed copy. |

Send the same object without `builtin`, `environment` or `status` to create or replace a source. The fields specific to its kind stay inside `fields`. Every create, replace, delete and reorder requires the current quoted `etag` in `If-Match`: a missing header answers 428 `precondition_required`, and an old one answers 412 `revision_changed`. The `etag` also changes when NightAgent restarts. A successful mutation returns the new `etag` and an `ETag` header. Source changes apply without restarting NightAgent and are recorded as `settings.changed`.

Secret fields are returned as `"••••••••"`. Sending that mask back keeps the stored value; sending an empty string clears it. Values named in `environment` are read-only: a mutation ignores their submitted values and preserves the configuration file. Neither source errors nor `settings.changed` include a secret value.

### Test, then save

`POST /api/sources/test` accepts a draft item without `If-Match`. For an existing ID, a masked secret is filled from its saved setting. The result is `{ok,checks,warnings,test_id}`; a source with a failed check still answers HTTP 200, with `ok: false` and no `test_id`. An invalid draft answers 400. The check has the draft's timeout and runs without the engine lock, so run status and completions continue while a remote store is slow.

Each check has `name`, `ok`, `latency_ms` and, when it failed, `detail`. The names are `reach`, `sign_in` (not for folders), `list`, `write` (not when read-only) and `outputs` (not when outputs are off, nor when read-only). A check that cannot run because an earlier one failed is left out. Warnings do not stop a save.

Send `test_id` beside the other keys of the object in the POST or PUT that saves it. It is valid for 10 minutes and one successful save, is lost at a restart, and fits only the tested values: ID, kind, every field of the kind after defaults and environment, `read_only` and `timeout`. A new source, or a PUT that changes one of these, answers 409 `source_test_required` without a matching `test_id`. A PUT that changes only `name`, `enabled`, `priority`, `schedule_by_name` or `snapshot` needs none, nor does `default`.

Testing and saving answer 409 `credentials_required` when a masked secret would go to a changed `endpoint` or `ca_file`. Send the secret itself then. A secret from the environment may go only to an endpoint that is empty (AWS), unchanged, or also set by the environment.

For a source of kind `sftp`, the same 409 `credentials_required` answers when a masked `password` would go to a changed `host`, `port` or `host_key`. Send the password itself then.

### Fetch a host key

`POST /api/sources/host-key` takes `{"host":"sftp.example.com","port":22}`; `port` may be left out and is then 22. NightAgent connects, reads the key that the server shows, and ends the connection before any sign-in. Nothing is saved, no setting changes, and no key or password is read. Only one fetch runs at a time, and it has 10 seconds.

```json
{
  "host": "sftp.example.com",
  "port": 22,
  "type": "ssh-ed25519",
  "fingerprint": "SHA256:…",
  "host_key": "ssh-ed25519 AAAA…"
}
```

The answer proves nothing about who answered. Compare `fingerprint` with the one the server's administrator gives before you save `host_key` in a source.

| Code | Meaning |
| --- | --- |
| 400 | `host` is not the name or address of a server, or `port` is not from 1 to 65535. |
| 429 `host_key_busy` | Another host key is being fetched. Try again in a moment. |
| 502 `host_key_unavailable` | The server cannot be reached, is not an SSH server, or showed no key. |
| 504 `host_key_timeout` | The server did not answer within 10 seconds. |

### Connections of an SFTP source

The fields of kind `sftp` are `host`, `port`, `user`, `path`, `host_key`, `auth`, `key_file`, `key_env`, `password` (secret, masked), `outputs`, `claim_mode` (a choice of `auto` and `atomic`), `read_connections`, `write_connections` and `refresh_interval`, see [CONFIG.md](CONFIG.md). The kind may write: send `read_only: false` to let it, and `outputs` with a full path on the server for the answers. A `read_only: true` source must have an empty `outputs`, and `outputs` must be apart from `path`; a POST, PUT or test with either mistake answers 400 `invalid_request` with the text `sources.<id>.outputs must be empty while read_only is true: …` or `sources.<id>.outputs must be separate from sources.<id>.path`. An unknown `claim_mode` answers 400 with `sources.<id>.claim_mode must be auto or atomic`. Nothing here adds a route or changes a shape.

The test of a source that may write adds the check `write` and, with an answers folder, `outputs`. They create a small temporary file in `.nightagent/tmp` below the folder, set its mode, rename it inside that folder and delete it, and never use the health connection. They do not prove a rename out of `.nightagent/tmp` to a prompt or answer name or into the claims folder; a refusal there shows at the first real write or claim. A server that refuses the file mode for another reason than that it cannot set modes fails the check `write` with the text `the mode of … cannot be set`. With `claim_mode: auto` and a server without `posix-rename@openssh.com`, the test passes with the warning `This server has no atomic rename (posix-rename@openssh.com), so use this folder with one NightAgent only.` With `claim_mode: atomic` the same server fails the check `write`. See [Claims on an SFTP server](SOURCES.md#claims-on-an-sftp-server).

An SFTP source keeps no files beside its prompts (`has_files` stays false). A request to add, change or remove the files of one of its prompts, or to add a prompt with files, answers 400 `invalid_request` with `an SFTP source keeps no files beside its prompts`. A prompt of an SFTP source is `held` while another start or another NightAgent has claimed it.

An item of kind `sftp` in `GET /api/sources` has `status.pool`, the state of its connections. Other kinds do not have it. Reading it asks the server nothing.

```json
{
  "state": "limited",
  "read": {"size": 3, "in_use": 1, "idle": 1, "reconnecting": 0, "waiting": 0, "limited_to": 2, "last_error": "the server allows no further connection or session", "last_error_at": "2027-01-01T03:00:00Z", "retry_at": "2027-01-01T03:01:00Z"},
  "write": {"size": 2, "in_use": 0, "idle": 0, "reconnecting": 0, "waiting": 0},
  "health": {"size": 1, "in_use": 0, "idle": 1, "reconnecting": 0, "waiting": 0}
}
```

`write.size` is `write_connections`, and a read-only source opens no write connection: the numbers of `write` stay 0 and Settings shows "Write not used (read only)". `state` is `idle` (nothing open yet), `ok`, `limited` (the server allows fewer connections than `size`) or `down` (the last connect failed; `retry_at` is when the next one is tried). `last_error` is at most 300 bytes and holds no secret. `limited_to` is there only for a kind of connection that the server limits, and says how many of them it allows now; `0` means none. `limited_to`, `last_error`, `last_error_at` and `retry_at` are left out when they do not apply.

### Order the sources

`POST /api/sources/reorder` takes `ids` with every source except `default` exactly once, first to last. It saves descending priorities in one step and answers `{etag,items}`. The order of the YAML list, which starts follow, does not change. A POST to `/api/sources` without `priority` puts the new source last.

| Code | Meaning |
| --- | --- |
| 400 `invalid_order` | An ID is missing, unknown, repeated, or `default`. |
| 400 `too_many_sources` | More than 100 sources besides `default`. |
| 409 `order_locked` | The environment sets a priority that would have to change. |

### Remove a source

`DELETE /api/sources/{id}` takes `{}` when none of its prompts are in the [chain](#the-chain). A prompt of the chain belongs to the source when the entry's `source` is its ID. If there are some, `{}` answers 409 `queued_prompts`. Send your choice with the current revision of the chain:

```json
{"queued":"keep","queue_revision":"REVISION"}
```

`keep` lets the entries run. They, and the steps of unfinished runs, get `detached: true`: their answers stay local, even if the ID is used again. `drop` removes the entries, never the waiting originals. An old revision answers 412 `queue_changed`. If saving fails, neither the chain nor the sources change. Copies that were still waiting become `skipped`.

### Copies of answers

A step's `publish` is `{state,next,tries,error,at,first_failed}`:

| `state` | Meaning |
| --- | --- |
| `queued` | Waits until `next`. `tries` counts the failed attempts, and `error` is the last one. While the source is off, the copy stays `queued` and is held. |
| `publishing` | The copy is under way. |
| `failed` | NightAgent gave up after 100 failed tries or 4 days of trying: `next` is the zero time (`0001-01-01T00:00:00Z`), and `tries` and `error` keep the last state. `first_failed` is the first failure of the row, moved on by the time in which nothing was tried (source off, service stopped). Nothing is tried until **Copy now**, a change to the source's connection, or a restart, which gives it one more try (one more failure ends it again). |
| `done` | The answers are in the source. |
| `skipped` | There will be no copy, for example because the source was removed. |

A change to the connection starts a fresh row (`tries` 0, no `first_failed`) for every waiting copy and every failed one. `POST /api/runs/{run}/{prompt}/copy` sets `next` to now, keeps `tries`, and answers 202 with `{publish}`. On a `failed` copy it makes a new row instead: `queued`, due now, `tries` 0 and no `first_failed`, with the last `error` kept until the next end. Sending it twice makes one copy. It answers 404 `not_found` for an unknown run or step, 500 when the change cannot be saved, and 409 otherwise: `source_gone` (removed), `source_off`, `copy_running` or `copy_not_pending` (nothing is waiting or failed).

### Prompts of a source

`GET /api/sources/{id}/prompts` has the same prompt fields as `/api/prompts` plus `held`, which says another committed claim still owns the prompt. A prompt with attachments has `has_files: true`. Remote listings use the source's `refresh_interval`; `?refresh=1` asks for a fresh listing, limited to one source list every five seconds. Saves invalidate the cached listing. `default` uses the original `/api/prompts` handlers and behavior.

For a source prompt, PUT accepts `{"content":"...","original":"..."}` as the default prompt API does, including its 422 `invalid_prompt` response for a wrong `timeout` or `max_retries`. A rename shows the new name only once its prompt files are there. DELETE accepts `{}` and removes its prompt files. Both answer 409 `prompt_changed` when the prompt was replaced meanwhile, and a rename answers 409 `prompt_held` while a start or another NightAgent has the prompt. A read-only source answers 409 `read_only`; a duplicate name answers 409 `name_taken`; an unavailable source answers retryable 503 `source_unavailable`. Reordering is available only for folder sources. On an SFTP source, DELETE and a rename check the prompt first; a new version that another program writes in the very instant between that check and the change can be lost or moved, so upload new versions under another name and rename them.

## Settings assistant

`POST /api/settings/assist` turns a sentence of the owner into proposed values for the Settings form. It calls the model of the **Settings assistant** use of [LLM models](CONFIG.md#llm-models) and saves nothing: the browser puts the values into the form, and the owner saves them with `PUT /api/settings` as for any other edit. The route takes no `If-Match`, because it writes nothing.

```json
{"request":"Run every weekday from 10pm to 6am and retry 3 times","section":"schedule","describe":{"schedule.start":"Start. When working hours begin, on a 24-hour clock."}}
```

`request` is required and has at most 2,000 characters. `section` is the tab that is open, only a hint. `describe` may give a short text for a setting, which the form already shows; it is used only for settings the assistant may change. Any other field is refused, and the body is at most 64 KiB.

```json
{
  "changes": [{"key": "schedule.days", "value": ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday"], "reason": "Every weekday."}],
  "rejected": [{"key": "server.port", "kind": "refused", "reason": "The listener, login and base path need a restart, and a wrong value can lock you out. Change them by hand."}],
  "note": "Which time zone do you mean?",
  "model": "qwen/qwen3",
  "use": "settings"
}
```

A request with different hours for different days, such as `"on sunday-thursday 18:30-07:30 but on friday-saturday 00:00-23:00"`, comes back as one change of `schedule.windows`, in the exact form of its rows:

```json
{"changes": [{"key": "schedule.windows", "value": ["Sun-Thu 18:30-07:30", "Fri-Sat 00:00-23:00"], "reason": "Different hours on weekdays and on the weekend."}]}
```

`changes` holds values as Save would store them. Each passed the check that Save uses, on top of the changes before it, so two values that are right alone and wrong together do not both come back. `rejected` lists what was left out, with a `kind` of `unknown` (not a setting), `refused` (secrets, listener, login and folder paths, commands, patterns, file names, settings that an environment variable holds, the model connection, the assistant's own instructions, and `schedule.days`, `schedule.start` or `schedule.stop_after` while rows of `schedule.windows` are the working hours), `invalid` (the wrong type, or Save would refuse it), `unchanged` or `repeated`. The values of a refused proposal are never returned. `note` is the model's remark or question.

The model gets the instructions (`assistant.prompt`, or else the file `assistant.template`), the request, and a schema of the settings it may change: key, type and what is accepted, with their current values. It never gets a secret, a setting that an environment variable holds, or any setting that is not in that list. A call asks for at most `min(reserved_output, 4096)` tokens and gives up after the model's `request_timeout`. Only one call runs at a time.

`GET /api/settings/assist` returns `ready`, and when it is false a `code` and a `reason`; `model` and `host` of the model that would be asked; `default_prompt`, the text of the file `assistant.template` or, when that is the default file and it is missing, the built-in text, which **Reset to default** on the Settings assistant tab brings back; and the limits `request_chars`, `prompt_chars` and `reply`.

| HTTP | When |
| --- | --- |
| 400 | `request_empty`, `request_too_long` or `bad_request`: no request, a request that is too long, or a body that is not what is described above. |
| 409 | `busy`: another call is being answered. |
| 413 | `too_large` (the body) or `too_long`: the instructions and the request need more tokens than the model can take. |
| 502 | `model_error`, `timeout` or `bad_answer`: the model server failed (the message has its words), did not answer in time, or did not answer with the JSON that the instructions ask for. |
| 503 | `no_model`: no model is assigned to **Settings assistant**. `no_prompt`: the file that `assistant.template` names cannot be read or is empty, and `assistant.prompt` is empty. |

Errors are `{"error":"…","code":"…"}`. The log records `settings.assist_asked` and `settings.assist_failed` with lengths, the use and the keys, never the request, the instructions or the answer.

## Models

`GET /api/models` returns an `ETag` header and the same quoted value in `etag`, plus `saved_in`, `kinds`, `uses` and `items`. The kinds registry currently has `openai`, labeled **OpenAI-compatible endpoint**. Uses are `report`, labeled **Report generation**, `logs`, labeled **Activity inquiry**, `settings`, labeled **Settings assistant**, and `mcp`, labeled **MCP assistant**.

A model item has this shape:

```json
{
  "id": "night-qwen",
  "kind": "openai",
  "name": "Night Qwen",
  "uses": ["report", "logs"],
  "fields": {
    "url": "http://vllm:8000",
    "model": "qwen/qwen3",
    "token": "••••••••",
    "context_window": 64000,
    "reserved_output": 4096,
    "reasoning_effort": "",
    "temperature": 0.2,
    "request_timeout": "2m0s",
    "chars_per_token": 3
  },
  "builtin": false,
  "environment": {"token":"NIGHTAGENT_MODEL_NIGHT_QWEN_TOKEN"}
}
```

Create and replace bodies are `{id,kind,name,uses,fields,test_id}`. `test_id` may be left out when the connection did not change. Secret fields return as `"••••••••"`; sending the mask or leaving `token` out keeps the saved token when the URL is unchanged. User information in URLs is refused with `fields.url`; an older configured URL is shown as `https://…@host`, and sending that fixed form keeps the saved value. An environment-locked field ignores the submitted value and preserves the file. The built-in `default` item writes its `fields` to `report.*`; its entry in `models` stores only its name and uses.

Giving a use to a model removes it from its previous model. A successful POST or PUT returns `{item,items,etag,moved}`. Each move is `{use,from}`. DELETE returns `{items,etag,moved}`. Model mutations require one current ETag in `If-Match`; a missing tag answers 428 `precondition_required`, and an old tag answers 412 `revision_changed`. The tag changes at restart and cannot be used to test token guesses.

`POST /api/models/test` accepts the create or replace body without `If-Match`. It returns HTTP 200 with `ok`, a plain `message`, `latency_ms`, and `test_id` only on success. A pass lasts 10 minutes, can be used once, is lost at restart, and matches the effective ID, kind, URL, model ID and token. A new model or changed connection answers 409 `model_test_required` without it. When a saved token's URL changes, send the token again or send an explicit empty token; a mask or omitted `token` answers 409 `credentials_required`. An environment token can go only to a URL that is unchanged or environment-locked.

Deleting a model with locked environment fields answers 409 `locked_by_environment`. For `default`, the lock applies to its URL, model ID or token. Tokens and user information from legacy URLs are masked in every answer and `settings.changed` record.

## Projects

A project is a named folder of the machine that NightAgent runs on. The list is kept in `.projects/projects.json` in the results folder, not in `nightagent.yaml`. A prompt works in a project when its front matter names the ID, see [Choosing a project](PROJECTS.md#choosing-a-project). `POST /api/queue` and `PUT /api/queue/{id}` can also choose the project of a queued prompt, see [Choose a project](#choose-a-project-for-a-queued-prompt).

`GET /api/projects` returns `items`, `machines` (`[]`), `managed_root`, `disk` (`null`) and `issue` (`null`). `managed_root` is the projects folder (`folders.projects`) as the settings give it, or `""` when NightAgent cannot make projects because the harness runs through `nightagent-ssh`; it does not look at the disk. Nothing fills `machines`, `disk` and `issue` in this release. `items` is `[]` when there is no project. The `ETag` header is the tag of the list. `GET /api/projects/{id}` returns one item, also a removed one, and the project's own tag in its `ETag` header. An item has this shape:

```json
{
  "id": "shop-site",
  "name": "Shop site",
  "machine": "",
  "path": "/srv/shop",
  "description": "",
  "context": "",
  "decisions": "normal",
  "defaults": {"model": "", "timeout": "", "max_retries": null, "extra_args": []},
  "one_at_a_time": true,
  "managed": false,
  "origin": {"kind": "folder"},
  "temporary": null,
  "state": "active",
  "last_run_at": "2026-12-29T03:10:00Z",
  "created": "2026-12-28T02:00:00Z",
  "edited": "2026-12-28T02:00:00Z",
  "status": {"folder": "ok", "branch": "main"}
}
```

`path` is the folder. `last_run_at` is the time, in UTC to the second, when an attempt of a step last started or ended in the project. It is left out until a step has run there. Only NightAgent sets it: no request can, and a PUT keeps it. It is not part of the project's own tag, so it does not make a PUT fail, but it is part of the tag of the list. `status.folder` is the folder as it is now: `ok`, `missing`, `unreadable` (a file is in its place, or NightAgent may not open it), `replaced` (only for a project that NightAgent made: `work/` is another folder, or the token file beside it is gone or holds another token, see [Managed folders](PROJECTS.md#when-a-step-says-replaced); when NightAgent may not read the box, or the disk gives an error, it is `unreadable` and not `replaced`) or `unchecked` (it did not answer in time, or the project is removed and its folder is not looked at). For a project that is being made or has failed it is normally `missing`; `state` says why. A folder that was removed after the project was added stays in the list as `missing`. `status.branch` is there only for a folder that is `ok` and has a `.git` folder (not the `.git` file of a worktree): the name of the branch that `.git/HEAD` says is checked out, read without the git program. It is left out for a detached HEAD, for a file that is missing, too large (over 1 KB) or not as git writes it, for a name with a control character, and when the file does not answer in time. It is looked up for each answer, is not stored and is not in the tag. `state` is the state of the project, not of its folder: `active`, `removed` after DELETE, and for a project that NightAgent makes `creating` or `failed`. [`context`](PROJECTS.md#context-folder) and [`defaults`](PROJECTS.md#defaults) (`max_retries` `null` means the value of Settings) count for each step of a prompt in the project, and [`one_at_a_time`](PROJECTS.md#one-at-a-time) can let a step wait. The other fields are stored as they were sent, or with their defaults, and change nothing yet: `machine` (`""` is this machine), `description`, `decisions` (`normal`), `managed`, `origin` and `edited`, which is `created` until the project is changed with PUT. A change that alters nothing leaves `edited` as it is.

`temporary` is `null` for a project that stays, or `{"days": 7}` for a [temporary project](PROJECTS.md#temporary-projects). An active temporary project has more in `status`, in the list, in `GET /api/projects/{id}` and in the answers of POST, PUT and retry. Every other project has none of these keys:

| Key of `status` | Meaning |
| --- | --- |
| `bytes`, `measured_at` | The size of the files in `work/`, in `context/` and beside them, and when it was measured. Both are left out before the first measurement. `0` is a size. |
| `last_activity` | The latest of: made, changed, a step that started or ended, and the newest time of a file or folder. A time up to a day ahead counts as now. |
| `expires_at` | `last_activity` and the days of the project. |
| `trash_at` | The earliest time at which the project can go to the trash: `expires_at`, or `projects.warn_days` after the warning began when that is later. Time in which NightAgent did not look, when it is more than two hours, does not count, so this time then moves. Without a warning that counts, one that begins now is assumed. At that time, and when nothing keeps the project, it moves to the [trash](PROJECTS.md#the-trash). |
| `warned` | `true` while a warning counts, else `false`. |
| `held` | Full sentences that say why the days are not counted, or why no new warning begins, and what to do: a time more than a day ahead, a measurement that failed (too slow, not the folder that NightAgent made, or not readable), or no look at the project for more than two days. Only with the first of these are the days not counted. When the time of the project is over, there is also one sentence for each reason that kept it at the last look, which comes once an hour (see [When the time is over](PROJECTS.md#when-the-time-is-over)). A reason that the failed measurement names already is not said twice. Left out when there is none. |

They are computed for each answer from what is stored, without a look at the disk, and are in no tag of a project. When a time is more than a day ahead, `last_activity`, `expires_at` and `trash_at` are left out, and `held` says what to correct. What NightAgent stores of a measurement, a warning and the reasons is part of the tag of the list, as `last_run_at` is.

The list shows every project that is neither removed nor in the trash; one whose folder is being moved there is still shown. `?state=removed` shows only the removed ones, `?state=trashed` only the trashed ones and those whose folder is being deleted (`deleting`); any other value answers 400 `invalid_request`.

`POST /api/projects` adds a project. `from` is `{"kind":"folder","path":"/srv/shop"}` for a folder that is there already, or `{"kind":"empty"}` for a new empty folder that NightAgent makes. The kind `clone` answers 422 `invalid_project` with `fields.from`, and so does a `path` or `url` beside `empty`. It answers 201 with the item and `warnings`, a list of sentences that is `[]` when there is nothing to say, and the tag of the new project in the `ETag` header.

With `empty`, the folder is `<projects folder>/<id>/work`, see [Managed folders](PROJECTS.md#managed-folders). The ID is also the name of the folder. Without an `id` it is made from the name, as for an existing folder. The item has `managed` true, `origin` `{"kind":"empty"}` and `state` `active`, and `status.folder` is `ok`. If a folder named `<id>` is already in the projects folder, the answer is 409 `folder_taken` with `fields.id`, and nothing there is touched. If NightAgent cannot use the projects folder (it is not there, has files of other makers, has a lost mark, or is another folder than the settings now say), the answer is 503 `root_unavailable` and nothing is saved. If making the box fails, the project stays in the list as `failed`, and the answer is 503 `create_failed` with `retryable` true and a sentence that says what is wrong and that the project is in the list as not made; use **Try again** (below) or remove the project. With `dry_run`, nothing is made or written, not even the projects folder or its mark, and the answer is 200 with the item as it would be. The secret token of the box is never in an answer, an event or an error.

`POST /api/projects/{id}/retry` makes a project that failed once. Send `{}` and the tag of the project in `If-Match`. It is only for a project that NightAgent made as an empty folder and whose `state` is `failed`; any other project answers 409 `not_ready`. It answers 404, 412 and 428 as PUT does. The answer is 200 with the item as it is after the try, or 503 `create_failed` as above. When the projects folder cannot be used (503 `root_unavailable`) or the harness runs through `nightagent-ssh` (422, `fields.from`), nothing is saved and the project stays `failed`. `DELETE /api/projects/{id}` sets `state` to `removed` and keeps the entry: an ID is never used again, because old runs name it.

`PUT /api/projects/{id}` replaces everything that can be edited. Send `name` and `path`; a property that is left out gets the value that POST gives it (`description` and `context` empty, `decisions` `normal`, empty `defaults`, `one_at_a_time` `true`, `temporary` `null`), so read the project and send back what you want to keep. `id`, `machine`, `managed` and `origin` may be sent only with the value that the project has, and then change nothing: another value answers 422 `invalid_project` with the name in `fields`. `state`, `created`, `edited`, `status`, `from`, `dry_run` and any unknown property answer 400 `invalid_request`, and so does a `null`. `name`, `description`, `context`, `decisions` and `defaults` follow the rules below. `temporary` and a `managed` context are refused, as for POST, unless NightAgent made the folder; for such a project `temporary.days` is 1 to 365 (the project then gets a [warning](PROJECTS.md#temporary-projects) before its end, and then its folder goes to [the trash](PROJECTS.md#the-trash)) and the path cannot change (422, `fields.path`). The project must be `active`: another state answers 409 `not_ready`. Another `path` answers 409 `project_in_use` with `fields.path` while a run that is not finished uses the project, a canceled step still works in it, or NightAgent cannot be sure about the runs; prompts in the chain and schedules do not stop a new path, and the other properties can always change.

A `path` that is exactly the stored one is not looked at again, so a project whose folder is gone can still be edited. Any other path gets every check of POST, without the project itself, is stored with its links resolved, and its `warnings` are in the answer. The answer is the item as GET gives it, plus `warnings` (`[]` when there is nothing to say). `edited` becomes the time of the change, and `created` stays. A PUT that changes nothing answers 200 with the same `ETag`, saves nothing and writes no event.

| Property | Rule |
| --- | --- |
| `name` | 1 to 120 characters, no control character. Two projects may have the same name. |
| `id` | Optional. It starts with a small letter and has at most 32 small letters, digits and hyphens; without it NightAgent makes one from the name ("Shop site" becomes `shop-site`). `none`, `new` and the Windows device names (`con`, `prn`, `aux`, `nul`, `com1` to `com9`, `lpt1` to `lpt9`) are refused. The ID of a removed project is taken for good. |
| `from.kind` | `folder` or `empty`. `from` is needed. `clone` is refused. |
| `from.path` | A full path to a folder that exists, without `..` or a control character. The request never creates, changes or deletes the folder. The path is stored with its links resolved, so the item's `path` can differ from what was sent. |
| `machine` | `""` or left out: only this machine can have a project in this release. |
| `description` | Optional, up to 4,000 characters. |
| `context` | Optional: `""`, a relative path inside the project or a full path, without `..`. `managed` is refused for an existing folder, and allowed for `empty`. The folder is given to the steps of the prompts of the project, see [Context folder](PROJECTS.md#context-folder). |
| `decisions` | `strict`, `normal` (default) or `loose`. |
| `defaults` | `{model, timeout, max_retries, extra_args}`. `timeout` is empty or a time above zero such as `1h`; `max_retries` is 0 or more; left out, the item has `null`, the value of Settings. A property of the body cannot be `null`: leave it out instead, as for schedules. They apply to the steps of the prompts of the project, see [Defaults](PROJECTS.md#defaults). |
| `one_at_a_time` | Default `true`. With `true`, a step in this folder does not start while another step works in the same folder, or in a folder inside or around it (see [One at a time](PROJECTS.md#one-at-a-time)). The switch of either project counts. |
| `temporary` | Only for `empty`: `{"days": 7}`, from 1 to 365, makes a [temporary project](PROJECTS.md#temporary-projects). Other days answer 422 with `fields.temporary.days`. Left out, the project stays. For an existing folder it is refused with 422 and `fields.temporary`. |
| `dry_run` | `true` runs every check and answers 200 with the item as it would be and the `warnings`, without an `ETag` header. Nothing is written and no folder is made. |

`managed`, `origin`, `state`, `created` and `edited` cannot be sent: they answer 400 `invalid_request`, as any unknown property does.

DELETE takes a body: `{}` and `{"files":"keep"}` mean the same, and the folder is kept. A project that is `creating` cannot be removed: 409 `not_ready`. A `failed` one can, and nothing on the disk is touched. Any project, also a `failed` one, that something uses, or that NightAgent cannot be sure about, answers 409 `project_in_use` and nothing is changed, see [What uses a project](#what-uses-a-project). `{"files":"trash"}` answers 409 `not_managed` with `fields.files` for a folder that NightAgent did not make. For one it did, an `active` project is checked as in [the trash](PROJECTS.md#the-trash) and its folder moves to `.trash`; the answer is 200 with the list without the project, whose `state` is `trashed` and not `removed`. Another state answers 409 `not_ready`. A refusal is 409 `project_in_use` (something uses it), `folder_replaced`, `unsaved_work` (a git repository), `folder_changed` or `not_ready`, or 503 `root_unavailable` (the projects folder cannot be used) or `projects_unavailable` (NightAgent may move no folder now; retryable). Its message has the sentence of every reason. When the move began and could not be ended, the answer is 503 `root_unavailable` with `retryable` true: it is ended within the hour or after a restart. With `{"files":"keep"}`, a project that is being trashed or restored answers 409 `not_ready`. A trashed project can be removed with `keep`: its folder stays in `.trash` and NightAgent never deletes it. A project that is `deleting` answers 409 `not_ready` ("NightAgent is deleting the folder of this project").

`POST /api/projects/{id}/keep` makes an active temporary project one that stays. Send `{}` and the tag in `If-Match`. It answers 200 with the item and its new `ETag`, and 404, 412 and 428 as PUT does. A project that has no end, also one that NightAgent did not make, answers 200 and nothing is saved. A project that is not `active` answers 409 `not_ready`. It writes `project.kept`.

`POST /api/projects/{id}/restore` takes a `trashed` project back to its old folder. Send `{}` and the tag in `If-Match`. It answers 200 with the item (`active`; the days of a temporary project start again), and 404, 412 and 428 as keep does. It answers 409 `not_ready` when the project is not in the trash or a move is running, 409 `folder_replaced` (with the path) when the folder in the trash is not the one NightAgent moved, 409 `folder_taken` when something has the old name, and 503 `projects_unavailable` (retryable) when NightAgent may not move folders yet. 503 `root_unavailable` means that the projects folder cannot be used or that the move could not be ended; the next hourly look ends a move that began. Once the deletion has begun (`deleting`), Restore is refused with 409 `not_ready`. It writes `project.restored`. The page has no button for keep and restore yet.

A removed project whose files NightAgent deleted after `projects.trash_days` has the key `deleted`: `{at, bytes, files, why, last_activity}`, the small record of the deletion. `why` is `grace_over`. The list with `?state=removed` and GET of the project show it; no other answer does. See [The deletion](PROJECTS.md#the-deletion).

A `trashed` project has these keys in `status`. A `deleting` project (its folder is being deleted for good) has `trashed_at`, `bytes` and `held` only, and no `delete_at`.

| Key of `status` | Meaning |
| --- | --- |
| `trashed_at` | When the move to the trash ended. |
| `bytes` | The size of the folder when it moved. |
| `delete_at` | The earliest time for the deletion: `trashed_at` and `projects.trash_days`, and it moves by the time in which the service did not look, when that is more than two hours. After it the next hourly look deletes the files for good, unless something holds them. Left out when the project waits for a decision. |
| `held` | Sentences for what keeps the folder in the trash: its old name is taken (both paths), something in it changed (`touched`), something uses the project, and so on. For a `deleting` project, why the deletion has not ended (such as `not_deleted`). The service looks again each hour and goes on when the reason is gone. A folder whose old name was taken is never deleted by itself. |

The folder of a trashed project is not looked at, as for a removed one. Any other value of `files` answers 422 `invalid_project` with `fields.files`. An unknown property answers 400.

A project chooses a folder and is not a sandbox, so any folder of the machine can be a project, a hidden one too, with these exceptions. The whole disk (`/`) is refused. So is a folder that is one of NightAgent's own, is inside one or contains one: the folder of the settings file (the configuration folder), the folders of Settings other than the Data folder (the inbox, the results and the others), the folder of the projects file and a folder that holds keys of NightAgent. The refusal names the folder and says whether the project's folder is inside it or contains it. A folder in the Data folder that is in none of them can be a project; the Data folder itself cannot, because it contains the others, and with the default `folders.share` the Data folder is inside the configuration folder, so nothing in it can. Also refused are a path with a control character (an invisible or line-separating one too), a path with `..` in it, a path through a link that leads nowhere, and a path that the system finds too long. The folders of settings that wait for a restart count too. The folder of a removed project is free for another project. A folder inside the folder of another project, or around it, is allowed and named in `warnings`.

Every project has a tag of its own, made from its `id` and what a user can edit: `name`, `path`, `description`, `context`, `decisions`, `defaults`, `one_at_a_time` and `temporary`. It does not change with `state`, `status`, `created` or `edited`, nor with a new size or a warning, and a change of another project never changes it. POST needs no `If-Match`. PUT and DELETE require the project's tag in `If-Match`: a missing tag answers 428 `precondition_required`, a malformed one 400 `invalid_request`, and a tag of an earlier state of the project 412 `revision_changed`. Read the project again and repeat the change. An ID in the address that does not match the ID pattern answers 400 `invalid_request` for GET, PUT and DELETE; a bad `id` in the body of POST answers 422 `invalid_project`.

NightAgent reads `projects.json` once, at the start. If the file cannot be read or is invalid, the service still starts, writes `project.state_failed` and answers every valid projects request, also POST with `dry_run`, with 503 `projects_unavailable` (`retryable` false) until a restart reads a good file; only the [runs of a project](#the-runs-of-a-project) that steps have recorded are still listed. The file is left as it is. A failed save undoes the change in memory, answers 500 `internal_error` and sets the same fault: nothing changes until a restart. When only the last step of the save failed, `project.save_failed` says that the file was replaced, and the restart reads the list with the change. An edit of the file by hand while NightAgent runs is not seen, and the next change overwrites it. The version of the file is 1; a file of the first shape, with `folder` instead of `path`, still loads and the first change writes it in the new shape.

| Status and code | When |
| --- | --- |
| 400 `invalid_request` | An unknown property, a malformed body, tag or ID in the address, or a `state` that is not `removed` or `trashed`. |
| 403 `denied` | NightAgent cannot open the folder: the service account may not open it or a folder above it, also when the path is a link that leads there. An error of the disk or the share when the folder is opened answers the same, and so does POST with `dry_run`. `fields` names `path`. |
| 404 `not_found` | No project has this ID, the project is removed and PUT or DELETE is sent, or the route does not exist. |
| 409 `id_exists` | Another project has this ID, or a removed one had it. `fields` names `id`. |
| 409 `folder_taken` | For `empty`: a folder named `<id>` is already in the projects folder. `fields` names `id`. Also restore, when something has the old name. Otherwise, another project that is not removed has this folder. Capitals do not count: `/srv/Shop` and `/srv/shop` cannot both be projects. Folders are compared where their links lead; the folder of a project that does not answer in time is compared as it is stored. `fields` names `path`. |
| 409 `not_managed` | DELETE with `files` `trash` for a folder that NightAgent did not make. `fields` names `files`. |
| 409 `folder_replaced` | DELETE with `files` `trash`, or restore: the folder is not the one that NightAgent made. |
| 409 `unsaved_work` | DELETE with `files` `trash` for a folder with a git repository. |
| 409 `folder_changed` | DELETE with `files` `trash`: the folder looked different after the move, so it went back. |
| 409 `not_ready` | PUT or keep for a project whose `state` is not `active`. DELETE for a project that is `creating`, or with `files` `trash` for one that is not `active`. Restore for a project that is not in the trash or while a move runs. Retry for a project that is not a managed one with `state` `failed`. Also POST and PUT of a queue entry, the import, POST and PUT of a schedule and POST `/api/runs`, when the project was there at the start of the request and has gone before it was saved: nothing is saved. |
| 409 `project_in_use` | DELETE, also with `files` `trash`, while a run that is not finished, a prompt in the chain or a schedule uses the project, or when NightAgent cannot be sure. PUT with another `path` while a run that is not finished uses it, a canceled step still works in it, or NightAgent cannot be sure about the runs, with `fields.path`. Nothing is changed. Both have `in_use`, but a refusal of `trash` only when something is named, see [What uses a project](#what-uses-a-project). |
| 412 `revision_changed` | The tag in `If-Match` is that of an earlier state of the project. Of two PUTs with one tag, one is kept and the other gets this. |
| 428 `precondition_required` | PUT or DELETE without `If-Match`. |
| 422 `invalid_project` | A property that breaks the rules above, a folder that does not exist, is a file, is the whole disk or overlaps one of NightAgent's own folders, a path with `..`, a control character or a link that leads nowhere, a `files` that cannot be used, a `from` that is `clone`, is `empty` with a path or url, or is `empty` where the harness runs through `nightagent-ssh`, a `temporary` for a folder that NightAgent did not make, or days that are not 1 to 365. PUT also answers it for an `id`, `machine`, `managed` or `origin` that is not the stored one, and for a path that cannot change. `fields` names the property: `name`, `id`, `from`, `path`, `machine`, `managed`, `origin`, `description`, `context`, `decisions`, `defaults.timeout`, `defaults.max_retries`, `temporary`, `temporary.days` or `files`. |
| 500 `internal_error` | The list could not be saved. |
| 503 `root_unavailable` | NightAgent cannot use the projects folder to make a project. Nothing was saved. The log has the cause. |
| 503 `create_failed` | The box could not be made. The project is in the list as `failed`. `retryable` is true. |
| 503 `no_answer` | The folder did not answer in time, for example on a network share that is down. |
| 503 `projects_unavailable` | The file could not be read, or an earlier save failed. Correct the file or the folder, then restart NightAgent. |

The [log](EVENTS.md#projects) has `project.created`, `project.create_failed` (a project that NightAgent makes could not be made, with the stage and the error), `project.changed` (the names of the properties that changed, without their values), `project.removed`, `project.trashed`, `project.restored`, `project.kept`, `project.deleted` (the folder of a project was deleted for good after its days in the trash, with the size and the reason; the history, answers and reports stay), `project.delete_failed` (a move or a deletion failed or could not be ended; its message says whether NightAgent tries again), `project.expiring` (a warning of a temporary project began), `project.measure_failed` (the files of a temporary project could not be measured, with the reason), `project.held` (the time of a temporary project is over and something keeps it, once for each reason), `project.unavailable` (a step that names a project could not start in it), `project.save_failed` and `project.state_failed`.

### What uses a project

Each item of `GET /api/projects`, `GET /api/projects/{id}` and the answer of PUT has `status.in_use`. The answers of POST leave it out. It is read from memory, so a schedule that was edited by hand in its folder shows after the next scan. The four lists are always there:

```json
{"runs":[{"run":"2027-01-02_0100","step":"01a-shop.md"}],"queue":[{"id":"…","name":"shop.md"}],"schedules":[{"id":"nightly","name":"Nightly","enabled":false}],"unknown":["…"]}
```

- `runs` are the steps of runs that are not finished, also the steps of them that ended, and a canceled step whose harness has not stopped yet: when its run has ended, it has `"stopping": true`.
- `queue` are the prompts in the chain that name the project, by their own choice or by their front matter.
- `schedules` are the schedules that name it, also those that are off.
- `unknown` are sentences that say why there can be more than the lists show. The project then counts as in use.

A prompt that waits in the inbox or in another source and names the project does not hold it. DELETE also sees a schedule that somebody edited by hand in its folder. Nobody can stop an edit by hand that names the project after its removal: that run fails with the reason.

DELETE answers 409 `project_in_use` when anything uses the project, or when NightAgent cannot be sure: the chain or the schedules cannot be read, or the state of a run could not be saved. The answer has the same object as `in_use`, beside `error`, `code` and `retryable`. The `error` sentence is complete without the list. DELETE looks at the folder of the schedules itself, for at most 4 seconds. Nothing is changed, so DELETE can be sent again after the use has ended.

### The runs of a project

`GET /api/projects/{id}/runs` lists every step whose record names the project, newest run first and the steps of a run in their order, as History does. An item has `run`, `step`, `chain`, `trigger`, `schedule`, `status`, `attempts`, `started`, `finished`, `run_finished`, `report`, `page`, `links` and `project`. It has no `prompt`, `bytes`, `title` or `removes_at`, because it reads no prompt copy. So, unlike History, it also lists the steps of runs whose prompt copies were removed. Steps that still wait, were skipped, or failed because the project could not be used are in the list: `status` and `project.problem` say so. The list is read from memory and needs no project list, so it answers for a removed project and while `projects.json` cannot be read. `next_cursor` is `null` on the last page.

When no step has the ID, a project that is in the list, in any state, gives `"items": []`; an ID that is not in the list answers 404 `not_found`; and when the list of projects cannot be read, the answer is its 503. A bad ID, `limit` or `cursor` answers 400 `invalid_request`, a cursor whose step is not in the list any more 409 `list_changed` (load the list again from the start), and another method 404.

### The brief of a project

`GET /api/projects/{id}/brief` is what the grill step of a later release reads before it asks its questions, and that text is meant for a model. Nothing asks questions yet. The answer:

```json
{
  "project": {"id": "web-shop", "name": "Web shop", "decisions": "normal", "machine": ""},
  "description": "…",
  "context": {"files": [{"path": "rules.md", "bytes": 812, "text": "…"}], "left_out": 0},
  "scope": {"entries": ["README.md", "cart/", "docs/"], "more": 0, "readme": "…", "readable": true},
  "recent": [{"run": "2027-01-02_1700", "step": "1a-cart.md", "title": "…", "status": "done", "at": "2027-01-02T18:00:00Z"}],
  "answers": [{"question": "…", "answer": "…", "by": "you", "at": "2027-01-02T03:04:05Z"}]
}
```

The lists are never `null`. `context.problem`, `scope.problem` and `answers_skipped` are left out when they are empty or 0.

| Part | Limit |
| --- | --- |
| `context.files` | 64 KiB of paths and texts in all, measured after secrets are hidden, and 200 files. A file is given whole or not at all: one that does not fit is left out, and a smaller one after it can still come. The top files come first, then the deeper ones, each by path. `bytes` is the size of the file. |
| `scope.entries` | 200 names from the folder of the project itself, sorted, a folder with `/` at the end. `more` counts the names beyond them. |
| `scope.readme` | The first 4 KiB of the README, cut at a whole character, with `…` at the end when it was cut. It is `""` when there is none or it is not text. |
| `recent` | The 20 newest steps that recorded the project, by the time they finished, else started, newest first. Steps that wait come after them. `title` is the first line of the prompt copy, and `""` when the copy was removed or cannot be read. `at` is the time the step finished, else started, else `null`. |
| `answers` | The 50 newest [past answers](PROJECTS.md#past-answers), newest first. A question is cut at 1,000 characters and an answer at 4,000. `by` is `you`, `default` or `decided`. `answers_skipped` counts the lines of the answers file that are no answer. |

`context.left_out` counts every visible file of the context folder that is not given, for whatever reason: no room, not text, a link, a special file, a name that is never read, no permission, or no time left. A folder that is not entered counts as one. Names that begin with a dot are passed over and not counted. At most 10,000 names are looked at in the whole context folder, and as many in the folder of the project. What is beyond them is not counted one by one, and a README among them is not found.

What is never read: a link is not followed (in the folder of the project it is only a name, and in the context folder it is left out); a name such as `.env`, `id_rsa`, a key file (`.pem`, `.key`, `.p12`, `.kdbx` and others), `terraform.tfstate`, `client_secret…`, `service-account…` or `credentials`, `secrets`, `passwords` and `tokens` with any ending is neither read nor named, and a folder with such a name is not entered; hidden names; and a file that is not text (binary, not UTF-8, or with a NUL byte). NightAgent does not run git and does not look into `.git`.

`scope.readable` is `true` when the folder of the project could be read. When it is `false`, `entries` is `[]` and `scope.problem` says why: `removed`, `trashed`, `not_ready`, `machine` (the folder is on another machine), `ssh` (the harness runs through `nightagent-ssh`), `missing`, `not_folder`, `denied`, `moved`, `replaced` (not the folder that NightAgent made), `own_folder` or `no_answer`. `context.problem` has the same codes, and is there only when the project has a context folder. It can also be `outside` (the folder leads out of the project), `bad_path` (a brace, a control character or an invisible character in its path) or `private` (a link leads to a hidden folder or one whose name is never read, or the folder is in `.git`). A context in the folder of the project is not read when that folder has a problem, also when it is written as a full path. A context folder that is only empty is no problem. A folder that does not answer is waited for at most about 4 seconds, and the two folders are read side by side. When the time is nearly over, the context has the files that were read until then, and the others count in `left_out`. `no_answer` says that nothing of the folder is in the answer; the description, `recent` and `answers` still come. Only the code is given, never a path of this machine, except what the texts themselves say.

Everything that NightAgent did not make is passed through the same filter as the log before it is put in the answer, so that a known kind of secret is hidden: the name and description, the paths and texts of files, the names in the folder, the README, the titles, and the questions and answers. The text is cut only after it. This cannot find every secret, and a model sees the rest, so keep secrets out of the context folder.

A removed or trashed project has a brief: its description, steps and answers come, and no folder of it is looked at. An ID that is not in the list answers 404 `not_found`, a bad ID 400, another method 404, and when the list of projects cannot be read the answer is its 503. A file of past answers that cannot be read is a 500, and the log has the cause.

## Connect an AI

`GET /api/connect` returns `{enabled, path, login, tokens, environment, instructions, tools, events, hooks, hook_commands}` and either `assistant_model` or `assistant_problem`. `path` is that of the endpoint with the base path. `login` says whether the page asks for a password. `tokens` is `{"read":true,"write":false}`: which tokens exist, never the tokens. `environment` names the variable that holds a token. `tools` is what a session gets, each with `name`, `title`, `about`, `writes` and `hidden`. Each of `hooks` has its `id` and `last`, the outcome of its last delivery since the start: `{at,event,ok,test?,kind?,text,duration_ms}`.

`POST /api/connect/token` with `{"scope":"read"}` or `{"scope":"write"}` makes a token, saves its SHA-256 and returns `{token,scope,tokens}`. This is the only answer that has the token. When that scope has a token already, the call answers 409 `exists`; add `"replace":true` to end the earlier token at once. Without a login it answers 409 `login_needed` unless the page was opened by an IP address or a name without a dot, because another web page could pose as NightAgent otherwise. `POST /api/connect/revoke` with the same body takes the token back and returns `{scope,tokens}`. Both answer 409 `environment` when a variable holds the token.

`POST /api/connect/hook` with `{"id":"chat"}` sends a saved hook a test event and returns `{outcome,output}`; `output` is the end of what a command printed.

Change `mcp.enabled`, `mcp.assistant` and `mcp.hooks` with `PUT /api/settings`. It refuses `mcp.hook_commands`, the token values, and a new hook command unless `mcp.hook_commands` is on. `GET /api/settings` shows only the host of a hook's address, as `https://chat.example.com/••••••••`; sending that back with the same `id` keeps the saved address.

## Working hours

The working hours run from `schedule.start` on each day of `schedule.days` until the next `schedule.stop_after`, which may be on the following day; without a stop time they last 24 hours. While `schedule.windows` has rows, the rows are the working hours instead: each has its own days, start and stop, see [Different hours on different days](CONFIG.md#different-hours-on-different-days). Inside them a prompt of the [chain](#the-chain) starts by itself as soon as no other run is unfinished. `GET /api/status` says where they stand, so that no client has to work out a time:

```json
{"hours":{"open":false,"opens":"2026-12-27T17:00:00Z","windows":["Sun-Thu 17:00-07:30"]},
 "nightly":{"ok":true,"behind":"2026-12-26_1700","missed":{"at":"2026-12-25T17:00:00Z","code":"not_running"}},
 "next":"2026-12-27T17:00:00Z"}
```

- `hours.open` says whether they are open now. `closes` is when they close, and is left out while they are closed and when they never close. `opens` is when they open next, also while they are open, and is left out when no weekday is chosen. `next` is the same time.
- `hours.windows` are the rows in force, in the exact form: those of `schedule.windows`, or the one row that says what `schedule.days`, `schedule.start` and `schedule.stop_after` say. They are left out when there are no working hours, as `opens` is. So no client works out which form counts. The answer also has `schedule`, the saved settings of that section, where `windows` is `[]` while there are no rows.
- With rows, `closes` is when the hours really close: rows that overlap or touch make one stretch, and `closes` is its end. With `["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]` it is Friday 23:00 on a Thursday evening. `opens` is the next time a row starts on one of its days, also when other hours are open then. The hours never close when the rows leave no minute of the week closed, as their times say it; a week in which a clock change takes the one gap away still has `closes`.
- `nightly.ok` is true when working hours will come. `code` is there only when it is false. `no_days`: no weekday is chosen in `schedule.days`, so a prompt of the chain starts only with `POST /api/runs`. `fault`: NightAgent could not save its state, and starts nothing until it is restarted.
- `nightly.behind` is the ID of the unfinished run that the chain waits behind. The next prompts start when it ends, if the working hours are still open.
- `nightly.missed` are the last working hours that passed while NightAgent was not running in any part of them, with prompts waiting; its `code` is always `not_running`. It goes away when a run takes the chain, and at a restart.

The names `nightly` and `next`, and the paths and codes with `queue` in them, are those of earlier releases and stay as they are.

## The chain

The chain holds every prompt that was added, in order, and never closes. Adding an entry copies its exact prompt bytes under `results/.queue`; changing or deleting the waiting source afterwards does not change that copy. When a prompt in the chain can run, it runs: inside the [working hours](#working-hours), as soon as no other run is unfinished. One start takes everything in the chain that can run into one run; a prompt that cannot run, and those that wait for it, stay. The chain's `revision` is also its `ETag`; send it in `If-Match` when labels or a previously displayed chain are involved.

Every entry has `when`, which says when it starts or what it waits for:

| `when.code` | Meaning |
| --- | --- |
| `next` | It starts at the next tick, or right after the unfinished run in `behind`. |
| `after` | It waits for what `after` names: entries of the chain (label and name) and steps of runs (file name). While the working hours are closed, `at` is when they open. |
| `hours` | It starts when the working hours open, at `at`. |
| `retry` | Its start failed. NightAgent tries again at `at`, or earlier when the chain or the settings change. |
| `blocked` | It cannot run, or waits for an entry that cannot; `issue` says why. Change or remove that entry. With `step` (`run`, `step`) it waits for a step of a run that will not be done, see [Wait for a step of a run](#wait-for-a-step-of-a-run); `retry: true` says that the step can be retried. |
| `none` | Nothing starts it: no weekday is chosen, or NightAgent has a fault. |

| Method and path | Request and response |
| --- | --- |
| GET /api/queue | Returns `{revision, chains, entries, steps, by_name, issue}` and an `ETag`. Each entry includes its stable `id`, current `label`, `last`, `title`, origin, links, byte metadata and, when present, a prompt-files manifest. Each entry also has [`when`](#the-chain), [`requires_success`](#run-after-a-failure), and `after_steps` when it [waits for steps of runs](#wait-for-a-step-of-a-run). `last` says that nothing in the chain waits for the entry; a new prompt can wait for any entry, also [beside others](#several-prompts-behind-one-step). `steps` lists the steps of unfinished runs that a new prompt can wait for. NightAgent checks the text of eligible Inbox files and excludes identical copies in the chain. A blank prompt blocks collection from the Inbox, so `runs` is zero. `by_name` is `{source, waiting, runs}`: `waiting` counts the Markdown files of the Inbox, and `runs` those that a start takes by their names, 0 while `folders.schedule_by_name` or the Inbox is off. |
| POST /api/queue | Adds one upload, waiting file, kept history copy, or linked set of history steps to the chain. Inside the working hours it starts by itself. `after` names the entries it waits for, `after_steps` the [steps of runs](#wait-for-a-step-of-a-run), and `new_chain: true` stands in place of both. `requires_success: true` makes it need their success ([Run after a failure](#run-after-a-failure)). A waiting or history source carries its prompt files as `files` (`count`, `bytes`, `digest`). A refused folder answers 422 `invalid_files` and stays waiting. A waiting file renamed, removed or changed while it is added, or whose files change meanwhile (a file uploaded or deleted, or the folder made, moved or removed), adds nothing: 404 when the file is gone, 400 `invalid_request` otherwise. Returns HTTP 201 with `entry`, `queue`, and an `ETag`; `dry_run: true` validates and returns HTTP 200 without writing; the `when` of its `entry`, or of each of its `entries`, says when the prompt would start. Takes `project`, see [Choose a project](#choose-a-project-for-a-queued-prompt). Answers 409 `already_running` when a run took the prompt at that moment. Answers 409 `not_ready` with nothing saved, if the project was there when the request began and has just gone. |
| GET /api/queue/{id} | Returns one entry plus `content` (null when not UTF-8 or over 8 MiB), `utf8`, `digest`, and parsed `options`. |
| GET /api/queue/{id}/raw | Downloads the exact bytes as `text/markdown; charset=utf-8`. |
| GET /api/queue/{id}/files, /api/queue/{id}/files/{path...} | Lists an entry's copied files or downloads one as an attachment. These routes are read-only. |
| PUT /api/queue/{id} | Send `{"content":"…","name":"…","project":{…}}` with any of the three fields, in any combination. The links stay. `project` sets or removes the [choice of a project](#choose-a-project-for-a-queued-prompt), and a `content` that is sent is checked with the choice that the entry has or gets. Or send `{"after_steps":[…]}` by itself to change the [steps of runs](#wait-for-a-step-of-a-run) it waits for; an empty list drops them all. Or send `{"requires_success":true}` by itself to say whether it needs the success of what it waits for ([Run after a failure](#run-after-a-failure)). Returns the changed entry and records `queue.changed`. Answers 409 `not_ready` with nothing saved, if the project was there when the request began and has just gone. |
| DELETE /api/queue/{id} | Send `{}`. Removes the entry and splices its parents into the `after` of its successors; they also take over its `after_steps`, and the one on the same chain its number and `line`. A link that another parent of the successor implies, one it has or one it gets, is not added: in a chain where `b` and `c` follow `a` and `d` joins them, `d` waits only for `b` once `c` is removed. The same holds for steps of one run. A link that the successor has already stays. A successor on a chain letter of its own takes the letter of the step before it when nothing carries that on any more. Returns the chain and records `queue.removed`. |
| POST /api/queue/import | Send `{"source":""}`. Adds every runnable waiting inbox file by its existing chain and step names, all or nothing, skipping an identical source file already held. Each file is read as `file` reads one, so a file over 8 MiB or saved again while it is read counts as an issue of its chain, as does a name over 200 bytes; `fields` names each file of such a chain, with its own issue where it has one. As with `file`, a waiting file or its files changed, renamed or removed during the import imports nothing: 404 when a file is gone, 400 `invalid_request` otherwise. Returns the entries and records `queue.imported`. Answers 409 `already_running` when a run took the prompt at that moment, and 409 `source_gone` when the source is removed or switched off, the Inbox too. Answers 409 `not_ready` with nothing saved, if the project was there when the request began and has just gone. |
| POST /api/queue/drafts | Send `{}`. Moves every prompt of the chain to the [drafts](#drafts), all or none. A prompt whose own waiting file is still in its source, unchanged and with the same files, only leaves the chain. Every other one is written to the Inbox with its files, byte for byte, under a free draft name: `plan.md`, then `plan-2.md`, `plan-3.md`. Links between the prompts are lost, and so is a [project chosen beside the text](#choose-a-project-for-a-queued-prompt): `warnings` then names each such prompt, and is left out otherwise. Returns `{"drafts":[{"source":"","name":"plan.md"}],"queue":{…}}` in the order of the chain, and an `ETag`. When the chain changes meanwhile, it answers 412 `queue_changed`, also without `If-Match`. If a retained original or its files change during the move, the chain stays intact. Rollback removes only unchanged drafts created by this request. If `queue.json` could not be synced, all drafts stay. |
| GET /api/queue/waiting | Returns `{source:"", by_name, items}` for waiting inbox files. Each item has `name`, `bytes`, `modified`, `title`, `issue`, `queued`, `runs` (true when a start takes this file by its name), and a `files` summary (`count`, `bytes`) when present or `files_issue` on refusal. The summary reads metadata only. A matching name gets `blocked: true` and `runs: false` while its chain is held or a validation error prevents collection from that source. An identical copy in the chain alone sets `queued: true` and `runs: false`. |

### Wait for a step of a run

A prompt can wait for a step that already started. `steps` of `GET /api/queue` lists what can be picked: every step of an unfinished run that has not ended, in the order of the run. Each has `run`, `step`, `chain`, `number`, `status`, `started` and `next`, `followed_by` with the file names of the steps of its run and of the prompts of the chain that wait for it already, and `waits_for` (`"lane"`, `"folder"` or `"project"`) and `behind` as in `GET /api/runs`. `after` has the file names of the steps of its own run that it waits for, also in a run without saved links; build the graph of a run from it, not from `followed_by`, since a prompt of the chain can have the name of a step. `requires_success` is always there. `line_goes_on: true` says that something carries on the line of the step already, so a further prompt behind it starts a line of its own. `followed_by`, `waits_for`, `after` and `line_goes_on` are left out when there is nothing to say.

Send `"after_steps":[{"run":"2026-12-26_0000","step":"2b-tests.md"}]` with `POST /api/queue`, alone or beside `after`, to add a prompt that waits for them. Without `after` it gets the next number of the first step whose line nothing carries on yet, and its chain letter where that is free in the chain. The entry keeps the link in `after_steps`, and the step of the run that later takes the prompt has it too.

The first entry behind a step also carries on the line of that step, with or without its letter: `line` (`run`, `chain`) names the run and the chain letter that fill [`{branch}`](CONFIG.md#chains-joins-the-machine-and-branch), and the step that later runs the prompt has the same `line`. So a chain that grows over several runs keeps one branch name, as the steps of one chain do inside one run. An entry behind it on its line carries on the same line, also when a run takes the first and the second stays in the chain, and so does an entry that went back to the chain when the hours closed. An entry that takes the chain letter of another line after a removal takes that line with it, so two entries that do not wait for each other never have the same one. `PUT` with fewer `after_steps` leaves `line` as it is. An entry without `line` starts a line of its own in its run; so does every further prompt behind a step whose line another one carries on, in its run, in a later run or in the chain.

| The step | The entry |
| --- | --- |
| is done | The link is met, also when the step was done before the prompt was added. The entry starts by the rule of the chain. |
| is done or failed, but a step before it, in its run or in an earlier one, runs again after a Retry | `after`, as for a step that has not ended. A failed step behind which the entry has `requires_success: true` blocks it at once. |
| is done or failed, but should not have run, because that Retry was canceled | `blocked` with `reason: parent_skipped` and an `issue` that names the canceled step, such as `2b-tests should not have run, because 1b-plan was canceled`. The same holds when a step that it needs the success of failed in the Retry; a run of an earlier release does not block the entry for that. When the step before it went back to the chain instead, the `reason` is `parent_moved`. |
| has not ended | `when.code` is `after`, with the file name of the step in `after`. |
| failed, and the entry has `requires_success: false` | The link is met as after a step that is done: the entry starts, and its step is told what failed ([Run after a failure](#run-after-a-failure)). |
| failed and the entry has `requires_success: true`, or was canceled or did not start | `when.code` is `blocked`, with `issue` such as `2b-tests failed`, `reason` and `step`. `retry: true` is there while `POST /api/runs/{run}/{prompt}/retry` would be accepted; it runs the step again, and the entry starts when it is done. `retry` is left out while that call would answer 409: another run is unfinished, the rule of [Run after a failure](#run-after-a-failure) does not let the step itself run (a step before it, in its run or in an earlier one, has not ended, or did not succeed while this step needs that), its report is being written, or the copy of its prompt is no longer in the archive. |
| was skipped, went on in the chain, or its run is no longer in the history | `blocked` with `reason` and `step`, without `retry`. |

`when.reason` names the cause for a client: `parent_failed`, `parent_canceled`, `parent_skipped`, `parent_not_started`, `parent_moved` (it went on in the chain) or `parent_gone` (its run is no longer in the history).

In every `blocked` case, `PUT /api/queue/{id}` with `after_steps` without that step lets the entry start without it. After a failed step, `PUT /api/queue/{id}` with `{"requires_success":false}` lets it start too. Until then the entry and those that wait for it stay in the chain, and everything else starts.

`POST` and `PUT` answer 409 `unknown_step` when the run or the step does not exist, and 409 `step_failed` when the step was canceled, was skipped, did not start, went on in the chain, failed while the entry has `requires_success: true`, or is done or failed but should not have run, as in the table. That another step or entry follows it already is no reason to refuse. The prompt starts in the next run, never in the run of that step. A prompt with `requires_success: false` can be added behind a step that failed: it starts at once. `PUT` accepts a step that the entry waits for already, whatever its state.

### Several prompts behind one step

Any number of entries can name the same entry in `after`, or the same step in `after_steps`. They become ready together when it ends, and each is judged by itself: how one of them ends changes only the steps behind it. An entry that names several of them joins them again.

- **Chain letter.** A chain letter is one path. The first entry behind another one carries its letter on, and so the `{branch}`; every further one starts a new letter and a branch of its own. In `1a`, `2a`, `2b` both second entries follow `1a`. A join takes the letter of its first parent that nothing else carries on.
- **Lanes.** A step that is `running`, `waiting_for_budget` or `retrying` holds one of the `chains.max_parallel_chains` lanes, and so does a canceled one until its process has ended. Ready steps take the free lanes in the order of the run, which is that of the chain. One that finds none stays `queued` with `waits_for: "lane"` and starts by itself when a lane gets free. `waits_for` is worked out for each answer and never saved. `"lane"` is left out while the step waits for another step or for a time, while the run is paused or behind another run, and after its stop time. A step that lacks a free lane and also the folder gets `"project"`, and `"lane"` says that only a free lane is missing. `"project"` is on a queued step that waits for a step in the same folder, or inside or around it, in the same way, and has `behind`. A waiting step holds no lane, so this wait cannot lock a run up. The other value, `"folder"`, is on a step that is `running`, holds its lane and waits for [its output folder](CONFIG.md#the-output-folder-check) to answer, also while the run is paused.
- **Circles.** `after` can name only entries that exist, and no request changes the `after` of an entry, so no circle can form. NightAgent also checks the whole chain at every start and before every save, and refuses one.
- **`queue.json`** stays `"version": 2`. The release before refuses a file in which two entries name the same one in `after`, see [Operations](OPERATIONS.md#update-to-working-hours-and-the-chain). Two entries that name the same step of a run in `after_steps` are no split inside the file: a release that knows `after_steps` but allows one next step per step reads them and runs them correctly.

### Run after a failure

Every entry has `requires_success`. `false`, the default of a new entry, lets its step run when the steps it waits for have ended, also after a failed one; `true` lets it run only when all of them are done, and skips it otherwise.

| The step it waits for | `requires_success: false` | `requires_success: true` |
| --- | --- | --- |
| `done` | runs | runs |
| `failed` | runs | skipped |
| `canceled`, `skipped` | skipped | skipped |
| not ended, `not_started`, `moved` | waits | waits |

With several parents the first that skips decides; otherwise the step waits while one has not ended.

- `POST /api/queue` takes `"requires_success": true` or `false` for one prompt; with `history_steps` it answers 400 `invalid_request`, because each of those prompts keeps the value of its step. Without the field a prompt that History adds again keeps the value of its step, else the front matter of the prompt decides (`requires_success: true`), else it is `false`. `POST /api/queue/import` reads the front matter of each file; the import of an upgrade gives `true`. `POST /api/queue/drafts` keeps only what the text says.
- `PUT /api/queue/{id}` with `{"requires_success": true}` by itself changes it, under `If-Match` like every change of an entry: 200 with the entry and the new `ETag` (a new revision also when the value stays), 412 `queue_changed` for an old revision, 404 `not_found`, 503 `queue_unavailable`, and 400 `invalid_request` when the body holds other fields too or none. It records `queue.changed` with `requires_success`, as a `PUT` of `content` does when its front matter changes the value. Turning it on behind a step that failed is accepted; the entry is then `blocked` with `reason: parent_failed`. A `PUT` of `content` whose front matter states the key sets the value again; a text without the key, and a rename, leave it.
- A step of a run has `requires_success` too. A step without it is from a run made before this release and counts as `true`. A step that was skipped has the cause in its last event: `Skipped: the previous step failed`, `Skipped: the previous step was canceled` or `Skipped: the previous step was skipped`, and `step.skipped` carries it as `reason` (`parent_failed`, `parent_canceled`, `parent_skipped`) with `requires_success`. A step that a step of an earlier run holds has the words of its message after "because" instead, such as `Skipped: 2b-tests should not have run, because 1b-plan was canceled (2b-tests is a step of run 2026-12-21_2239)`, since no step of its own run was skipped; `reason` and `because` stay as they were.
- A step that ran after a failed one got a note at the start of its new session (and again when the harness lost that session) that names each failed step with its error, on one line of at most 500 bytes, and the path of its answer. The step keeps what it was told as `failed_parents` (`step`, `status`, `why`, and `run` for a step of another run), saved when its first session starts and again after a Retry of the step. Every call to the report model gets a line `Previous step: <step> failed: <why>` from it, also when the report is made again after the failed step was retried.
- Retry of a failed step does not run again the steps behind it that already ran; it runs those that were skipped or did not start. Retry of a step behind a failed one is accepted when that step's own rule lets it run. The rule asks earlier runs too: retry and rerun of a step answer HTTP 409 when a step of an earlier run that its prompt waited for (`after_steps`) was canceled, should not have run because the Retry of a step before it was canceled, or failed while this step requires success. The same holds for a step behind such a step in its run, also when that one is done. The error names the step that holds it and the run of that step, such as `2b-tests should not have run, because 1b-plan was canceled, so this step does not start (2b-tests is a step of run 2026-12-21_2239)`; the step that was canceled can be one of a run before that one. A step whose run is no longer in the history is not asked. A step without `requires_success`, from a run made before this release, is not refused for a failed step of an earlier run, only for one that was canceled or should not have run. A run asks the same before it starts a step: one that is queued again by the retry or rerun of a step before it, or that is still queued when the run goes on after a restart, is skipped, with `because` as the name of the step of the earlier run and a message that names that step and its run. A step that is running is not stopped; only what is behind it is skipped. A rerun queues the steps behind the step again and removes their answers, except a `done` or `failed` step that could not run again after this rerun: a step of an earlier run skips it, a step before it in its run is kept this way, or a step before it in its run is not queued again and its end alone makes this step skip (canceled or skipped, or failed while this step requires success). Such a step stays as it is, with its answer, error, patch and report, and takes no part in the checks for a worker, a report or the copy of its prompt, also inside one run. A step before it that is queued again by the rerun holds nothing, so a canceled step behind the rerun step and what is behind it are queued again. A held step that is skipped, canceled or not started is queued again and then skipped. Retry is unchanged. A step that is skipped this way never has `waits_for: "lane"`.
- `queue.json` has `"version": 2`. A version 1 file is read once, with every entry as `requires_success: true`, and saved as version 2. A release before this one refuses a version 2 file, also an empty one: to go back, empty the chain, stop NightAgent and remove `results/.queue/queue.json`.

### What the closing hours leave

When the working hours close during a run that the chain or `POST /api/runs` with `{}` started, a step that is running can finish. Every step that made no attempt goes back to the front of the chain, in order: NightAgent first saves the chain with these entries, then ends the steps in their run with status `moved` and records `step.moved`. After a restart between the two it finds the entries by their `went_on` and adds none twice.

Such an entry has `from: "run"` and `went_on` (`run`, `step`). It keeps its name, or gets the next free one (`plan-2.md`) when the chain has that name by now, its chain letter where no other line has it, its prompt files and its links: to another step that went back as `after`, to a step of the run that is still running as `after_steps`. A step keeps every step it waited for, done or not, in its run and in earlier runs, except one whose run is no longer in the history: a step can be run again, and the entry must then wait for it, or be held when that Retry is canceled. The next run tells the step of one that failed. An entry that waited for a step that went back waits for its entry.

A `moved` step is no failure: `run.finished` counts it under `moved`, and retry and rerun of it answer HTTP 409. The stop time of such a run (`stop`) is when the working hours close; hours that never close give none. `POST /api/runs` with `{}` outside the hours gives the next `schedule.stop_after` that lies ahead, so a run never stops in the moment it is made. With rows in `schedule.windows` it gives the time the next working hours close, and so does a recurring run that starts outside the hours; one that starts inside them stops when they close. A recurring run keeps the earlier rule, and so does a run whose chain cannot be saved at that moment: their steps end as `not_started`. An `immediate` run and a `rerun` have no stop time. A step that a person canceled never goes back. While such a run is paused (`paused: true`), closing time leaves its steps that made no attempt as they are, and the run stays unfinished with the chain behind it; `POST /api/runs/{run}/resume` after the stop time sends them back to the chain then.

### Drafts

A **draft** is a waiting file that no start takes. It has the name of the prompt itself when its source does not run files by name or the name does not fit `chains.pattern`. Otherwise its position is left out, so `1a-plan.md` becomes `plan.md`; when even that fits the pattern, the draft is `draft-plan.md`.

If the folder cannot be synced after a draft save, NightAgent removes only the unchanged file and attachments it created. Edits and replacements stay.

### Add to the chain

Send `"require_run":true` with `POST /api/queue` or `POST /api/queue/import` to require that working hours will come. NightAgent checks `nightly.ok` again when saving, including for a preview with `dry_run`. Omit `require_run` to allow a prompt that nothing starts until `POST /api/runs`.

`POST /api/queue` accepts this strict JSON body, at most 8 MiB:

```json
{"name":"merge-report.md","content":"…","source":"","file":"merge-report.md",
 "history":{"run":"2026-12-18_1700","step":"2a-x.md","content":"…"},
 "history_steps":{"run":"2026-12-18_1700","steps":["1a-x.md","2a-y.md"]},
 "project":{"use":"project","id":"shop"},
 "after":["2a","2b"],"new_chain":false,"dry_run":false,"require_run":true}
```

Choose exactly one origin:

- `content` uploads bytes and requires `name`; its stored origin is `upload`.
- `file` reads a regular waiting file from `source` (`""` is the inbox); its stored origin is `source`, and `name` defaults to the file name. A file that is saved again while NightAgent reads it is refused with `invalid_request`, so a mixture of two versions is never added; send the request again.
- `history` reads one kept copy; optional `content` is an edited copy and `name` defaults from the step.
- `history_steps` reads several steps from one run, preserves their links, and requires `new_chain: true`. Where a step's parent is not among them, the step waits for the nearest selected steps before it, as a removal splices the chain, so the steps keep the order they ran in; a step that waits for none starts a chain of its own.

Choose either `new_chain: true` or `after`, with 1 to 26 stable IDs or current labels of last entries. A join waits for every entry in `after`, runs once in a fresh session, and continues along one of its parent lanes. `history`, `import`, and the one-time `upgrade` import are the other stored origins. `from` is therefore one of `upload`, `source`, `history`, `import`, or `upgrade`.

Without `If-Match`, labels resolve against the current chain. With it, an old revision is refused. An add or multi-step history add is all or nothing. The chain holds at most 1,000 entries. A state of the chain that cannot be loaded or saved stops starts and answers `queue_unavailable` until NightAgent is restarted after the problem is fixed. So does a change whose new `queue.json` is in place but whose folder could not be synced: it answers 500, a power loss could still bring back the chain before it, so NightAgent keeps the prompt copies of both, and the restart goes on with the `queue.json` it finds.

| HTTP | `code` | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | Bad JSON, an unknown field, a bad name, wrong origin or link choice, more than 26 parents, or a duplicate parent. Also a `project` of the wrong form (`fields.project`), see [Choose a project](#choose-a-project-for-a-queued-prompt). |
| 404 | `not_found` | No such waiting file, entry of the chain, run, or step. |
| 405 | `method_not_allowed` | See the `Allow` header. |
| 409 | `name_taken` | Another entry of the chain has this name, in any case or Unicode form: `Report.md` and `report.MD` would be one file on a case-insensitive disk, as would `é.md` written with one character and with `e` and a combining accent on a disk that ignores Unicode normalization, such as macOS's, and both would write the same answer. |
| 409 | `files_shared` | Another waiting file has the same stem, such as `report.txt` or `Report.txt` beside `report.md` (stems are compared in any case or Unicode form, as for `name_taken`), so their files folder belongs to neither and cannot be changed through either. Rename one of them. |
| 409 | `unknown_step` | A parent ID or label names no entry. |
| 409 | `source_gone` | The Inbox is switched off or read-only, so it cannot take the drafts of `POST /api/queue/drafts`. |
| 409 | `no_run` | With `require_run: true`, no working hours will come: no weekday is chosen, or NightAgent has a fault. Nothing was added. |
| 409 | `waiting_changed` | A waiting file, its attachments or its source changed during a move to drafts. Check the Drafts tab and try again. |
| 409 | `queue_full` | The chain already has 1,000 entries, or an import would go past them; nothing was added. |
| 410 | `prompt_removed`, `prompt_missing` | A kept history copy was removed or is missing. |
| 412 | `queue_changed` | `If-Match` names an older revision, or the chain changed while its prompts were moved to the drafts. Read and merge the current chain. |
| 413 | `too_large` | The request or prompt is over 8 MiB. |
| 422 | `invalid_prompt` | The copied prompt would not run; `fields` identifies the problem. `fields.project` names a project that is unknown, removed, trashed or not ready, or a `workdir` that is a full path beside a chosen project. |
| 422 | `invalid_name` | A start would take every draft name of this prompt, because of `chains.pattern`. |
| 422 | `invalid_files` | The prompt's folder has a link, special file, invalid path, too many files or too many bytes. `fields.files` names the path and reason; nothing is added. |
| 500 | `internal_error` | The log has the error and `queue.save_failed`. |
| 503 | `queue_unavailable` | The saved state of the chain is unavailable; fix it and restart. |
| 503 | `source_unavailable` | The source of a waiting file cannot be reached now; try again. |

Changes to the chain also have the API's ordinary authentication and same-origin checks: wrong credentials answer 401, a cross-site request answers 403, and a method not listed above answers 405. Every error reached by its handler has `error`, stable `code`, `retryable`, and optional `fields`.

### Choose a project for a queued prompt

`POST /api/queue`, `PUT /api/queue/{id}` and a `POST /api/runs` that starts a prompt by itself take `project`, which says in which project the prompt works. It has three forms:

- `{"use":"prompt"}`: the front matter of the text decides, as if `project` were left out.
- `{"use":"none"}`: no project, whatever the front matter says.
- `{"use":"project","id":"shop"}`: the project with this ID, whatever the front matter says.

In `POST`, left out means that the front matter decides; in `PUT`, that the choice stays as it is; and for a prompt that History adds again (`history` or `history_steps`), the choice that its step had. But when `content` of `PUT` or `history.content` names another project in its front matter than the text before it, or none where that one named one, the new text decides and the choice is gone; the answer of `PUT` says so in `warnings`, also when the new text names the same project as the choice. The answers of `POST /api/queue` and `POST /api/runs` do not say it yet, so send `project` with an edited text of History, if the prompt must work in a certain place. A `project` in the request wins over both, also `{"use":"prompt"}`, and with `history_steps` it counts for each of the prompts.

The choice is stored on the entry as `project`, and only when it is `none` or `project`: it is left out when the text decides. It is kept beside the text, so the text, its digest and its bytes never change, and GET of the raw text shows the text as it was sent. The step that takes the entry has the choice as `project_choice`, beside `project`, which is only the record of the folder. A step that goes back to the chain, and a Retry, a restart or a Rerun, keep it. `PUT` with `{"use":"prompt"}` removes the choice.

The answer is 400 `invalid_request` with `fields.project` for another `use`, an `id` beside `none` or `prompt`, a missing `id`, and an `id` that is no project ID. `"project":null` is 400 `invalid_request` too, without `fields`, as in every request.

A new or changed prompt cannot name a project that is unknown, removed, trashed or not ready (still being made), by the choice or by its front matter. The answer is 422 `invalid_prompt` with `fields.project`, also for a dry run, and nothing is added or changed. The same 422 answers a `workdir` that is a full path beside a chosen project, and a text that is invalid by itself stays invalid whatever is chosen. `PUT` looks at the project only when `project` is sent or `content` is another text, so a prompt whose project is gone can still be renamed.

What can be right again by the time the prompt runs does not refuse it: a folder that is missing or moved, a share that does not answer, or a list that cannot be read. The answer then has `warnings`, a list of texts with at least one text for each such project, and the prompt is added. The key is there only when there is a warning. The step fails when it starts and the problem is still there.

`POST /api/runs`, the import and schedules accept a project that was already gone at the start of the request: the step fails with `project.unavailable`. A project that goes while the request is saved answers 409 `not_ready` and nothing is saved. The events `queue.added` and `queue.changed` have `project_use` and `project`, see the [log](EVENTS.md).

## History

These endpoints read the prompts that runs took, from the archive and `run.json`. A run keeps its copies for [`history.keep_days`](CONFIG.md#history) after it ended. `POST /api/runs/{run}/{prompt}/rerun` runs a chain again inside the same run and replaces its answers, except those of a step that could not run again ([Run after a failure](#run-after-a-failure)). `POST /api/runs` with `history` or `history_steps` makes a new `rerun` at once from chosen kept copies. Starting new text or a waiting file the same way makes an `immediate` run. Adding any of the same shapes to the [chain](#the-chain) lets it start by itself inside the working hours instead.

| Method and path | Request and response |
| --- | --- |
| GET /api/history | Prompts whose copies are kept, newest run first, the steps of a run in their order. Each includes its `files` manifest when present. Accepts `limit` (1 to 200, default 50), `cursor`, `q` (run ID, step name, slug, schedule ID or source, any case), `status` (a step state such as `done`, `failed` or `moved`), `run` (one run ID), `project` (the ID of a project: only the steps that recorded it, also after it was removed, and also a step that failed because the project could not be used; an ID that no step has gives an empty list, a malformed ID 400) and `recurring` (`true` or `false`). Each item and the single entry have `project`, the project as the step recorded it, and have no `project` when the prompt named none. Returns `items`, `next_cursor`, `keep_days`, `kept_since` and, when `results/.history-since` cannot be read or written, `retention_issue`, which says why no copies are removed until it can. |
| GET /api/history/storage | Where history is and what it holds: `path`, `runs`, `prompts`, `bytes`, `keep_days`, and `partial` when there is more: counting stops after two seconds, and leaves out what it cannot read. |
| GET /api/history/{run}/{step} | One entry, plus `content` (the text, or null when it is not UTF-8 or is over 8 MiB), `utf8`, `too_large`, `digest` (SHA-256 in hex), `options` (its front matter), `issue` (why it would not run with today's settings, or empty), and its prompt-files manifest when present. |
| GET /api/history/{run}/{step}/raw | The original bytes, as `Content-Type: text/markdown; charset=utf-8` with `Content-Disposition: attachment`. |
| POST /api/history/enqueue | Send `{"items":[{"run":"…","step":"…","content":"…","name":"…","source":"…"}],"on_conflict":"fail","draft":true}`. All but `run` and `step` are optional; `on_conflict` is `fail` or `rename`. With `draft`, every item goes back under its [draft](#drafts) name. For a detached step, supply a destination explicitly or the item fails with 409 `source_gone`. A source replaced while NightAgent reads the archive also gives `source_gone`. Send `"source":""` for the Inbox. The request puts each prompt and its kept files in the chosen source and returns `{"items":[{"run","step","name","source","renamed","edited"}],"failed":null}`. |
| GET /api/history/{run}/{step}/files, /api/history/{run}/{step}/files/{path...} | Lists a kept step's copied files or downloads one as an attachment. These routes are read-only and answer 410 after `history.keep_days` removes the run's prompt copies. |

An entry:

```json
{"run":"2026-12-18_1700","step":"02a-refactor.md","chain":"a","slug":"refactor","trigger":"schedule","schedule":"",
 "source":"","rerun_of":null,"status":"done","attempts":1,"started":"…","finished":"…","run_finished":"…",
 "prompt":"kept","removes_at":"2026-12-26T05:12:00Z","title":"Refactor the parser","bytes":812,
 "report":"ready","page":false,"output":null,
 "links":{"answer":"/results/2026-12-18_1700/02a-refactor.md","report":"/responses/2026-12-18_1700/02a-refactor.html"}}
```

- `trigger` is empty for runs of earlier releases that the inbox started, and is `immediate` when one new prompt was started directly. `schedule` names the schedule of a recurring run. `source` is empty for the inbox.
- `prompt` is `kept`, or `missing` when the run still has its copies but this file is not in the archive. Copies that `history.keep_days` removed are not listed. A copy that is there but cannot be read, for example while the share is away, fails the list with 500 `internal_error`, and `request.failed` in the log names it.
- `removes_at` is when the copy goes, or null while the run works, with `keep_days: 0`, or when `retention_issue` is set. Runs that ended before this release first looked at history count from `kept_since`.
- `title` is the first line of the text that is not empty, after any front matter, without its leading `#`, at most 120 characters.
- `links` have `server.base_path` in front: `answer` once the step ended after at least one attempt, `report` when `report` is `ready`, and `page` when `page` is true.

**Put back** makes a waiting file again, and does not start a run. **Put back as a draft** (`"draft":true`) gives it a name that no start takes; without `draft`, the next start takes it when its source runs files by name. It writes the archived bytes, or `content`, into the inbox and never replaces a file there: the new file is linked to its name, so the inbox folder must support hard links. On a share that does not, Put back answers 500 `internal_error` and `prompt.enqueue_failed` says why; copy the file from `archive/<run>/` by hand instead. A name or a step number that is taken or cannot be used is no failure: the answer says which, and `prompt.enqueue_refused` notes it at level `info`. The name is `name`, or the step's name in its source when it fits `chains.pattern`, or `1<chain>-<schedule>.md` for a recurring `prompt.md`. A prompt with kept files also counts its name as taken while its `<stem>.files` exists or another waiting file has the same stem. With `on_conflict: "rename"`, a taken name or step number moves the prompt to the first free chain letter, or else to the next free step numbers of its chain. Items go in order, and the first that fails stops the rest: with nothing put back yet the answer is that error, otherwise HTTP 200 lists what was put back in `items` and the failure in `failed`, with `index`, `run`, `step`, `code`, `error` and `fields`. The prompt is then an ordinary prompt of the inbox; NightAgent keeps no note in it of where it came from.

Send `content` only when the text was changed: a browser's text field turns CRLF into LF. Errors use the shape of the [schedule errors](#schedules): `error`, a stable `code`, `retryable` and `fields`, which name the item, such as `items[1].content`. Requests refused before these endpoints (wrong credentials, another site, or a content type other than JSON) only have `error`.

| HTTP | `code` | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | Bad JSON, an unknown field, no items or more than 200, an item twice, a bad run or step name, or a bad query or cursor. |
| 404 | `not_found` | No such run or step. |
| 405 | `method_not_allowed` | See the `Allow` header. |
| 409 | `name_taken`, `position_taken`, `no_free_name`, `source_gone` | Put back could not place the prompt: the name or its step number is taken, no free name was found, or its source is no longer set up (send `"source":""` for the inbox). |
| 409 | `list_changed` | The entry of the cursor went. Load the list from the start. |
| 410 | `prompt_removed`, `prompt_missing` | The copy went after `history.keep_days`, or is not in the archive. |
| 413 | `too_large` | The request is over 8 MiB. |
| 422 | `invalid_prompt`, `invalid_name`, `name_required` | The text would not run, or the name does not fit `chains.pattern`. |
| 500 | `internal_error` | The [log](LOGS.md) has the error. |
| 503 | `state_unavailable`, `source_unavailable` | The run state cannot be saved, or the source cannot be reached now; try again. |

## Logs

These endpoints serve the [Activity page](LOGS.md#the-logs-page). Every answer has `Cache-Control: no-store`, and none waits for the runs while it reads files. Known secrets are hidden in every answer, see [Logs](LOGS.md#what-is-hidden-and-what-cannot-be).

`from` and `to` are RFC 3339, or a time without a zone such as `2026-12-18T17:00`, which means NightAgent's timezone. `from` is included and `to` is not; without `to` the range goes on until now. The sources are `app=1` for NightAgent's own records except `ui.*`, `ui=1` for records sent by the page, `steps=all` for the sessions of every step in the range, and `step=<run>/<step>` for one step, once per step. With `app=1&ui=1`, both kinds of record are one source in time order.

| Method and path | Request and response |
| --- | --- |
| GET /api/logs | The server's time (`now`), `timezone` and `level`. `log` has `writable`, and when it is false the `error` and the time `since`, and the times of the `oldest` and `newest` record. `chat` says whether the chat is `ready`, its `code` (`no_model` when no Activity inquiry model is assigned), the `reason` when it is not, the `host` and `model` that get its calls, and its limits. `limits` are the most `rows` and `bytes` of one page. |
| GET /api/logs/events | `events`: the list of [EVENTS.md](EVENTS.md) with the `session.*` events, each with `name`, `level`, `area`, `meaning`, `hint` or `hints`, and `fields`. |
| GET /api/logs/size?from&to&app&ui&step&steps | What a range holds: `{"bytes":325058560,"rows":180400,"sources":[{"source":"app","bytes":91000,"rows":412},{"source":"2026-12-18_1700/02a-refactor.md","bytes":14680064,"rows":2812,"session":"kept"}]}`. Rows are estimated from bytes. A UI-only source is named `ui`. `session` is `kept`, `cut`, `removed` or `none`. |
| GET /api/logs/range?from&to&app&ui&step&steps&after&max_rows&max_bytes | The rows of a range as JSON lines, in time order, see below. |
| GET /api/logs/raw?ref&view&offset&length | `{"text":"…","next":6000,"total":14210}`: the readable text of a row (`view=text`) or its original line (`view=line`), counted in characters from `offset`, at most 262,144 at once (`length`, default 6,000). `next` is 0 at the end. `&download=1` gives all of it as a file. |
| GET /api/logs/download?format&from&to&app&ui&step&steps | The range as a file, `format=jsonl` or `format=text`, without the limit of the page. Its first line says that the file is complete only when its last line gives the number of rows, and its last line does: `{"end":true,"rows":412,"damaged":0}`, or `# End: 412 rows.` |
| GET /api/logs/download?run={run} | The run as ZIP: `records.jsonl`, `run.json`, `sessions.jsonl` (the harness session of each attempt of each step, two for an attempt that lost its saved session), `sessions/<step>.log` and `.times`, `answers/`, and `README.txt`, which says what is missing or was cut. |
| POST /api/logs/ui | Adds 1–20 records from the page and answers 204. The body is `{"entries":[{"event":"ui.error","message":"…","page":"#runs","detail":"…"}]}`. See the limits below. |
| POST /api/logs/chat | One call of the chat to the Activity inquiry model, see below. When no model is assigned, the 503 answer includes `code: "no_model"`. |

**The range** is sent in time order: at equal times NightAgent's own records come first, then the sessions by step name. Its first line is the state of the runs and steps that overlap the range, as they are now, then one line per row, then a last line:

```json
{"state":{"runs":[{"run":"2026-12-18_1700","started":1766070000000}],"steps":[{"run":"2026-12-18_1700","step":"02a-refactor.md","status":"failed"}]}}
{"ref":"a:20261218T170000.123Z:48211","ts":1766084645123,"level":"error","event":"step.failed","run":"2026-12-18_1700","step":"02a-refactor.md","message":"…","src":"runner_complete.go:87","data":{"exit_code":1},"bytes":812}
{"end":true,"rows":412,"damaged":0,"last":["a:20261218T170000.123Z:48211"],"more_from":"2026-12-19T00:14:07.512Z"}
```

- `ref` says where the original line is: `a:<file>:<offset>` for a record and `s:<run>/<step>:<offset>:<part>` for a session row. It is the same in every request. A `ui.*` row keeps its `a:` ref and has `"origin":"ui"`. `session` is the harness session that wrote a session row, between `step` and `schedule`; NightAgent's own records have none, and the key is left out. A resumed attempt keeps the session it resumed, and an attempt that loses its saved session goes on in a new one. The rows of an attempt of a running step that began less than 30 seconds ago come only once its harness has named its session; until then `last` stays at the row before them. See [Logs](LOGS.md#sessions-of-the-rows). Keys without a value are left out, and `exact` is sent only as `false`, for an estimated time.
- A range stops at 200,000 rows or 100 MB of text, or earlier at `max_rows` and `max_bytes`. `more_from` is then the time of the next row; without it the range is complete.
- `last` has the last row of each source. Send each as `after=<ref>` to go on behind it, as **Continue**, **Load from** and Follow do: nothing is lost or repeated, also in the middle of many rows with the same time. A source without `after` starts at `from`.
- When the file of an `after` is gone, that source goes on with the next file, or ends if it is a session, and the last line has a `note`. A stream without the last line was cut off.

**UI records** accept `ui.error`, `ui.request_failed` and `ui.notice`. Every entry needs `event` and `message`. `ui.request_failed` also needs `method`, `path` and `status`; 0 means no answer. `page` is the hash route. `detail` is available on errors and notices, though NightAgent's page does not send notice details. No other fields are accepted. For an uncaught error, the client sends the error kind and the file, line and column of the top frame in its own code. It leaves out arbitrary Error messages; only fixed browser diagnostics for TypeError, ReferenceError and RangeError may follow. Failed requests leave out the query and body. With no body, `{}`, or only a boolean `dry_run`, the page records the server error. With any other body it records a fixed refusal, the server code and API field names, never their values. A successful answer that is not JSON uses a fixed message and its real status. Calls canceled by the page and calls that send these records are left out. The server keeps only the hash route in `page`, removes a query or fragment from `path`, and cuts `message` to 500 characters, `page` to 200, `detail` to 2,000, `path` to 300 and `method` to 10. The whole body is at most 64 KiB. Authentication and cross-site checks are the same as for the other API routes. The service accepts 30 batches a minute; another one answers 429 with `code: "rate_limited"` and `Retry-After`.

**The chat** takes one call of a question at a time. The browser runs the loop; the server holds the token and the instructions, counts the tokens, hides secrets and keeps nothing:

```json
{"kind":"action","overview":"…","history":"…","question":"…","work":"…","results":"…","lookups_left":7,"part":0,"parts":0,"look_for":"","spent":{"calls":3,"prompt":10400,"completion":390,"ms":8200}}
```

| `kind` | Reply |
| --- | --- |
| `action` | The next lookup, `{"note":"…","action":"sql","sql":"select …","target":"","question":""}`, with `"usage":{"prompt":3900,"completion":120}`. |
| `notes` | Notes on one part of a scan, with `part`, `parts` and `look_for`: `{"text":"…","usage":{…}}`. |
| `answer` | The answer as JSON lines while the model writes it: `{"text":"The tests "}` … `{"end":true,"usage":{…}}`, or `{"error":"…"}`. The server adds this call to `spent` and writes `chat.answered`. |

| HTTP | When |
| --- | --- |
| 400 | A wrong date, an unknown run, step, `ref`, `view`, `kind` or parameter, or a field that is too long. The message begins with the name of the parameter. |
| 404 | The file behind a `ref` was removed. |
| 409 | Another chat call is running. The page tries again every second, ten times. |
| 413 | A chat call has too many tokens: `{"error":"…","tokens":12900,"limit":11800}`. |
| 429 | More than four range, download or ZIP requests at once, or more than 30 UI log batches in a minute. |
| 502 | The model server failed. The message has its status and its own words. |
| 503 | No Activity inquiry model is assigned, its effective context limit is below 8,000, or the chat template cannot be used. |

## Schedules

These endpoints read and write the [schedule](CONFIG.md#schedules) folders.

| Method and path | Request and response |
| --- | --- |
| GET /api/schedules | Returns `items`, `next_cursor`, `server_time` and `capabilities`. Waiting schedules come first, then the next due. Filter with `q`, `type` and `state`. `state=problem` finds invalid and blocked ones. Each item has `schedule`, the rule as stored in `settings.json` (`type` and its `at`, `days`, `expression`, `every` or `anchor`), next to the text in `summary`. `schedule` is null when `settings.json` is missing, cannot be read, or was not read yet. A rule that was read but is refused, such as a bad cron expression, is sent together with `issue`. `project` is there only when the front matter of `prompt.md` names a project: `id`, `name` when the list of projects has it, and `problem` when that list says that no prompt can work there, for example because there is no such project. Nothing looks at the folder for it. |
| POST /api/schedules | Creates a schedule and returns HTTP 201. Answers 409 `not_ready` with nothing saved, if the project was there when the request began and has just gone. |
| GET /api/schedules/{id} | Returns the definition with its `ETag`. If `settings.json` cannot be read, `settings` is null and `raw_settings` holds the text. `issues` lists problems, and `protected` says why NightAgent would refuse a save. Leave these three out when you send the definition back. |
| PUT /api/schedules/{id} | Replaces the whole definition. Send the `ETag` you read as `If-Match`. Answers 409 `not_ready` with nothing saved, if the project was there when the request began and has just gone. |
| GET /api/schedules/{id}/status | Returns `state`, `next_at`, `active_run`, `last_run`, `issue`, the current `revision`, and `schedule` and `project` as in the list. |
| GET /api/schedules/{id}/runs | Returns past and active runs, newest first, also after the folder was removed. |
| POST /api/schedules/{id}/recalculate | Send `{}` with `If-Match`. Calculates the date again after a failure. |
| POST /api/schedules/preview | Returns up to five `occurrences` and any `warnings` without saving. |

Create and replace take the same body. Leave out `script` unless the type is `script`.

```sh
curl -i http://VM_HOST:8080/api/schedules -H 'Content-Type: application/json' -d '{
  "id": "monday-review",
  "prompt": "Review the open changes.",
  "settings": {
    "version": 1, "name": "Monday review", "enabled": true, "timezone": "Asia/Jerusalem",
    "schedule": {"type": "weekly", "days": ["Monday"], "at": "09:00"}
  }
}'
```

Preview takes `timezone`, `schedule`, an optional `script`, an optional `after` date and an optional `count` from 1 to 5.

A `state` is one of `invalid`, `disabled`, `suspended` (schedules are off or their storage is unavailable), `blocked` (the date calculation failed, scripts are switched off, the saved state is damaged, or the last start did not find the schedule), `calculating`, `waiting` (due, not started yet) or `scheduled`. `next_at` is the due time, not a promised start time.

`capabilities.issue` of the list says why no schedule starts now, or why the last start found none of the schedules that it knew; otherwise it is null. While the folder of the schedules is not the one that NightAgent opened at its start, for example because a share went away, create, replace, read and recalculate answer 503 `storage_unavailable` and nothing is written. So do replace, read and recalculate of a schedule that the last start did not find, and create with its ID. See [What uses a project](PROJECTS.md#what-uses-a-project).

Errors add a stable `code`, a `retryable` flag, and `fields` with a message for each rejected property. Requests refused before they reach these endpoints (wrong credentials, another site, or a content type other than JSON) only have `error`.

| HTTP | `code` | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | Malformed body, ID, query or cursor. |
| 403 | `scripts_disabled` | `recurring.scripts_enabled` is off. |
| 404 | `not_found` | No such schedule. |
| 405 | `method_not_allowed` | See the `Allow` header. |
| 409 | `id_exists`, `id_mismatch`, `not_blocked`, `list_changed`, `unsafe_definition`, `unsupported_version` | The request conflicts with what is stored. After `list_changed`, load the list from the start. |
| 412 | `revision_changed` | The files changed since your `ETag`. Read them again and merge your edit. |
| 413 | `too_large` | A file is over 64 KiB or the request is over 8 MiB. |
| 422 | `invalid_schedule`, `invalid_prompt`, `no_occurrence`, `script_syntax`, `script_error`, `script_output`, `script_timeout`, `script_limit` | The definition cannot run. See `fields`. |
| 428 | `precondition_required` | `If-Match` is missing. |
| 429 | `preview_busy` | Too many script previews. Try again in a moment. |
| 500 | `internal_error` | The [log](LOGS.md) has the error. |
| 503 | `storage_unavailable`, `state_unavailable`, `runtime_unavailable` | The server could not read, save or calculate. |

After a lost response, read the schedule again and compare it before you resend.
