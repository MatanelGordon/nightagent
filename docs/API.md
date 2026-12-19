# HTTP API

Prepend `server.base_path` to API, UI and file routes. `GET /healthz` is also available at the listener root. If configured, include HTTP Basic Auth on app and API requests. JSON mutations require `Content-Type: application/json`.

| Method and path | Request and response |
| --- | --- |
| GET /healthz | Returns `{"status":"ok"}` or HTTP 503 if state could not be persisted. |
| GET /api/status | Returns `runs`, `next`, `timezone`, `pattern`, `healthy`, and a `recurring` summary. Timestamps use RFC 3339. Add `?limit=N` for the newest N runs plus any unfinished one. A step has `page: true` when Claude's answer holds an HTML page, and `report_at` is when its report was last written. A step has `output` when its log was cut at `logs.step_max_mb` (`state` `cut`, with `limit_mb`) or removed after `logs.step_keep_days` (`state` `removed`, with `keep_days`), and `at` says when. Send the `ETag` back in `If-None-Match` to get HTTP 304 while nothing changed. |
| GET /api/runs | Returns `items` and `next_cursor`, newest first. Accepts `limit` (1 to 200, default 50) and `cursor`. |
| GET /api/runs/{run} | Returns one run. Runs started by a schedule have an `origin`. |
| POST /api/runs | Send `{}`. Snapshots and starts the inbox; returns HTTP 201 and run state. |
| POST /api/runs/{run}/{pause\|resume} | Send `{}`. Controls dispatch for the run. |
| POST /api/runs/{run}/{prompt}/{cancel\|retry\|rerun\|report} | Send `{}`. Cancels or requeues a step, requeues a chain suffix, or generates a report. |
| GET /api/log/{run}/{prompt}/stream | SSE with byte-offset event IDs and JSON-encoded log chunks. Reconnection accepts `Last-Event-ID`. `?tail=BYTES` starts at the last lines of a long log. |
| GET /api/prompts | Returns filename, chain, numeric order, validation and metadata. |
| GET /api/prompts/{name} | Returns `name` and `content`. |
| PUT /api/prompts/{name} | Send `{"content":"...","original":"..."}`. Use an empty original for creation; set the old name for an edit or rename. |
| DELETE /api/prompts/{name} | Send `{}` to remove a prompt. |
| POST /api/prompts/reorder | Send `{"first":"1a-one.md","second":"2a-two.md"}` to swap order numbers. |
| GET /api/settings | Effective saved values, environment override names, restart state, and `harness_presets`. Secrets are masked. The `logs` section and `folders.logs` are the settings of the [log](LOGS.md#settings). |
| PUT /api/settings | Accepts a partial set of section and key values; returns saved values and `restart_required`. Older `claude.*` names are stored under `harness`; sending both names of one setting is an error. |
| POST /api/test/harness | Send `{}`. Runs a tiny prompt with the saved settings. Returns the harness name, its answer and latency. `/api/test/claude` still works. |
| POST /api/test/vllm | Send `{}`. Returns model name, connection result, and latency. |
| GET /results/{run}/{file}.md | Serves the harness's final output as plain text. The same route also serves saved `.diff` files. |
| GET /responses/{run}/ | Serves the night overview. `/responses/{run}/index.html` is the same page. |
| GET /responses/{run}/{file}.html | Serves a report. |
| GET /pages/{run}/{file}.html | Serves the HTML page in the answer: the whole answer, or its first complete document in an `html` code block. HTTP 404 if there is none. |

A page from `/pages` runs in a sandbox with its own origin. Its inline scripts and styles work. It cannot call this API, read the app, or load anything from the network. NightAgent adds a short script that opens links to other sites in a new tab.

Encode each filename or run ID separately in URL paths. API errors return JSON with an `error` string. A failure of NightAgent or the share, such as a status 500, also writes a `request.failed` record to the [log](LOGS.md); a wrong name or password writes `login.refused`, without the name that was typed.

## Schedules

These endpoints read and write the [recurring prompt](CONFIG.md#recurring-prompts) folders.

| Method and path | Request and response |
| --- | --- |
| GET /api/schedules | Returns `items`, `next_cursor`, `server_time` and `capabilities`. Waiting schedules come first, then the next due. Filter with `q`, `type` and `state`. `state=problem` finds invalid and blocked ones. |
| POST /api/schedules | Creates a schedule and returns HTTP 201. |
| GET /api/schedules/{id} | Returns the definition with its `ETag`. If `settings.json` cannot be read, `settings` is null and `raw_settings` holds the text. `issues` lists problems, and `protected` says why NightAgent would refuse a save. Leave these three out when you send the definition back. |
| PUT /api/schedules/{id} | Replaces the whole definition. Send the `ETag` you read as `If-Match`. |
| GET /api/schedules/{id}/status | Returns `state`, `next_at`, `active_run`, `last_run`, `issue` and the current `revision`. |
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

A `state` is one of `invalid`, `disabled`, `suspended` (recurring prompts are off or their storage is unavailable), `blocked` (the date calculation failed, scripts are switched off, or the saved state is damaged), `calculating`, `waiting` (due, not started yet) or `scheduled`. `next_at` is the due time, not a promised start time.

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
