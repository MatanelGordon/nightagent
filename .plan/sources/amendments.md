# Sources: amendments of 2026-12-24

They win over `plan.md` where they differ. They follow the answers to the approved sketch: a list with a side sheet, order by arrows only, a passed test before saving, copies held while a source is off, a choice about queued prompts on removal, Copy now, a Source column in Logs, and sources that survive a rebuilt VM.

## Persistence
`sources:` in `nightagent.yaml` is the only authority (atomic write, mode 0600). Never copy sources or keys to a share. No restore, no scan. Rebuilding a VM with an empty disk works by keeping the configuration FOLDER on private storage that survives.

## GET /api/sources
`{etag, saved_in, kinds, items[]}`. `saved_in` is the path of the settings file. Default first, then priority descending, then ID. `items[].status`:
`health` ("off" | "unknown" | "ok" | "slow" | "down"), `last_read_at`, `last_read_ms`, `last_error_at`, `last_error`, `last_start`, `publishing` (active copies), `copies_waiting` (steps whose publish state is "queued"), `publish_error`, `publish_error_at`, `waiting`, `listed_at`. Absent when unknown.
Health: off when disabled; unknown before the first read; down when the latest read attempt failed because of connection, sign-in or time limit; slow when the last successful read took MORE than half the source's timeout; otherwise ok. Only real use counts: uncached listings, prompt reads, collection at a start. Cache hits, status polls, draft tests, copies and an invalid prompt's content do not. In memory only: unknown after a restart or a changed connection. Name, order and switches keep it. A late answer from a replaced client is discarded.

## Test before save
`POST /api/sources/test` (body as today) answers `{ok, checks, warnings, test_id?}`; `test_id` only when ok. Server-side, in memory, bounded (100), valid 10 minutes, used up by a successful save. It is bound to a digest of ID, kind and the EFFECTIVE connection: all kind fields after masks, defaults and environment, plus `read_only` and `timeout`. Never put secrets or their digest in an answer or a log.
`POST /api/sources` and `PUT /api/sources/{id}` take `test_id` in the body. A new source, or a PUT whose effective connection differs from the saved one, needs a matching pass, otherwise 409 `source_test_required`. Not needed: name, enabled, priority, schedule_by_name, snapshot, order, removal, and the built-in `default`. Warnings pass. Hand-written YAML is trusted and only validated.
Before testing AND saving: a stored secret (sent as the mask) may not go to a changed `endpoint` or `ca_file`; a secret from the environment may go only to an endpoint that is empty (AWS), unchanged, or also set by the environment. Otherwise 409 `credentials_required`.
Checks are named `reach`, `sign_in` (absent for folders), `list`, `write` (absent when read only), `outputs` (absent when off). "Cannot be reached" and "wrong key" are different checks; a check that cannot run because an earlier one failed is left out.

## Order
`POST /api/sources/reorder` `{ids:[...]}` with `If-Match`: every non-default ID exactly once, else 400 `invalid_order`. Saves once, answers `{etag, items}`. Writes descending priorities; keeps the order of the YAML list (by-name runs follow it). A priority locked by the environment that would have to change: 409 `order_locked`. More than 100 non-default sources: 400 `too_many_sources`. A POST without `priority` puts the new source last, by the same renumbering.

## Removal
`DELETE /api/sources/{id}` with `If-Match`, body `{}` or `{queued:"keep"|"drop", queue_revision}`. Entries of `GET /api/queue` with `source == id` count as queued prompts. Some exist and no choice: 409 `queued_prompts`. Stale revision: 412 `queue_changed`. "drop" removes the entries, never the waiting originals. "keep" lets them run; their answers stay local even if the ID is used again: the entry, and steps of unfinished runs, get `detached: true`, and `queuePublish` ignores a detached step. If saving fails, neither queue nor sources change.

## Copies
Publishing looks at the configured set, enabled or not. Off: `publish.state` stays "queued" with Next, Tries and Error unchanged; a prompt that finishes while its source is off is queued too; an active copy finishes. On again: dispatch goes on. A removed source: its outstanding copies become "skipped" at once, in `reopenSources`, so a reused ID never gets them.
`POST /api/runs/{run}/{step}/copy`, body `{}`: sets a queued copy's Next to now, keeps Tries, answers 202 `{publish}`. 404 `not_found`; 409 `source_gone`, `source_off`, `copy_running`, `copy_not_pending`; 500 when it cannot be saved. Clicking twice makes one copy.
Run and step answers carry `source` and `publish {state: queued|publishing|done|skipped, next, tries, error, at}`. The UI derives "held" from state queued plus a source that is off.

## Logs
Every `step.*` record of a step from a non-default source carries `data.source` (the ID). The browser's SQLite table `logs` gets a nullable column `source`, filled from `data.source` only for areas source, step, prompt and queue. Old rows stay empty.

## Error shape
As `respondError` does today: `{error, code, ...}`. Messages are plain sentences a person can act on.
