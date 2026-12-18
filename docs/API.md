# HTTP API

Prepend `server.base_path` to API, UI and file routes. `GET /healthz` is also available at the listener root. If configured, include HTTP Basic Auth on app and API requests. JSON mutations require `Content-Type: application/json`.

| Method and path | Request and response |
| --- | --- |
| GET /healthz | Returns `{"status":"ok"}` or HTTP 503 if state could not be persisted. |
| GET /api/status | Returns `runs`, `next`, `timezone`, `pattern`, and `healthy`. Timestamps use RFC 3339. A step has `page: true` when Claude's answer holds an HTML page, and `report_at` is when its report was last written. Send the `ETag` back in `If-None-Match` to get HTTP 304 while nothing changed. |
| POST /api/runs | Send `{}`. Snapshots and starts the inbox; returns HTTP 201 and run state. |
| POST /api/runs/{run}/{pause\|resume} | Send `{}`. Controls dispatch for the run. |
| POST /api/runs/{run}/{prompt}/{cancel\|retry\|rerun\|report} | Send `{}`. Cancels or requeues a step, requeues a chain suffix, or generates a report. |
| GET /api/log/{run}/{prompt}/stream | SSE with byte-offset event IDs and JSON-encoded log chunks. Reconnection accepts `Last-Event-ID`. `?tail=BYTES` starts at the last lines of a long log. |
| GET /api/prompts | Returns filename, chain, numeric order, validation and metadata. |
| GET /api/prompts/{name} | Returns `name` and `content`. |
| PUT /api/prompts/{name} | Send `{"content":"...","original":"..."}`. Use an empty original for creation; set the old name for an edit or rename. |
| DELETE /api/prompts/{name} | Send `{}` to remove a prompt. |
| POST /api/prompts/reorder | Send `{"first":"1a-one.md","second":"2a-two.md"}` to swap order numbers. |
| GET /api/settings | Effective saved values, environment override names, restart state, and `harness_presets`. Secrets are masked. |
| PUT /api/settings | Accepts a partial set of section and key values; returns saved values and `restart_required`. Older `claude.*` names are stored under `harness`; sending both names of one setting is an error. |
| POST /api/test/harness | Send `{}`. Runs a tiny prompt with the saved settings. Returns the harness name, its answer and latency. `/api/test/claude` still works. |
| POST /api/test/vllm | Send `{}`. Returns model name, connection result, and latency. |
| GET /results/{run}/{file}.md | Serves the harness's final output as plain text. The same route also serves saved `.diff` files. |
| GET /responses/{run}/ | Serves the night overview. `/responses/{run}/index.html` is the same page. |
| GET /responses/{run}/{file}.html | Serves a report. |
| GET /pages/{run}/{file}.html | Serves the HTML page in the answer: the whole answer, or its first complete document in an `html` code block. HTTP 404 if there is none. |

A page from `/pages` runs in a sandbox with its own origin. Its inline scripts and styles work. It cannot call this API, read the app, or load anything from the network. NightAgent adds a short script that opens links to other sites in a new tab.

Encode each filename or run ID separately in URL paths. API errors return JSON with an `error` string.
