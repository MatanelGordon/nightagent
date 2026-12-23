# Prompt sources

NightAgent can read waiting Markdown prompts from its own inbox and from shared
folders or S3-compatible storage. The local `archive`, `results` and
`responses` folders remain authoritative. Outputs are copied back to a source
only when that source has an outputs location.

The built-in source is named `default` and uses `folders.inbox`. A
configuration without a top-level `sources` list behaves as before. Additional
sources are declared in `nightagent.yaml`:

```yaml
sources:
  - id: team
    kind: folder
    name: Team share
    path: /mnt/team/nightagent
    inbox: inbox
    outputs: outputs
    schedule_by_name: true
    snapshot: move
    timeout: 30s
```

See [Configuration](CONFIG.md#sources) for all common and kind-specific keys,
including environment overrides and secret handling.

## Starts and scheduling

Only sources with `schedule_by_name: true` are collected automatically at a
start. The default source follows `folders.schedule_by_name`. Scheduled queue
entries run first, followed by the default inbox and then other sources in
configuration order. Source priority affects display order only.

Every runnable prompt is collected; there is no per-start limit. A prompt from
a nondefault source is named `<source>.<file>` in the run, while its original
source and filename remain recorded. A waiting file already held by the queue
is not collected a second time.

A source that is unavailable, too slow, or contains an invalid prompt is
skipped for that start. Other sources still run. The event log records
`source.collected` or `source.skipped` with the source ID and outcome.

## Claims and shared folders

For a folder source in `move` mode, NightAgent takes an advisory lock named
`.nightagent-claim.lock` in the inbox from collection through run creation and
prompt removal. This prevents two NightAgent processes from taking the same
waiting prompt concurrently. The lock pathname is removed after the operation;
a file left by a crash is safe to reuse.

If a taken prompt cannot be removed, its exact name, size, modification time
and digest are recorded in `results/.sources/<id>/taken.json`. Later starts
retry removal but do not run that exact object again. If the object changes, it
is released from the ledger and the changed prompt may run normally. This rule
does not apply to `keep`, `copy`, read-only, or non-by-name sources.

Do not copy `results/.instance` between machines. It identifies one
NightAgent for source claims. A copied identity can make two installations look
like the same claimant.

The inbox filesystem must support advisory locks, atomic rename, hard links
and file synchronization. Keep each source inbox separate from its outputs and
from NightAgent's local share folders.

## Published outputs

When a nondefault source has an outputs location, NightAgent copies a step's
available files after the step ends and again after its report is ready:

```text
results/<run>/<step>.md
results/<run>/<step>.diff
results/<run>/<step>/**
responses/<run>/<step>.html
```

The answer, diff and report overwrite earlier copies but are never remotely
deleted. When the local step output folder exists, files removed from that
folder are also removed from its published copy. The run overview is not
published because it may contain steps from several sources.

Only regular files are copied. Symbolic links are neither followed nor
published. This prevents a link in a harness output folder from exposing files
elsewhere on the machine.

At most two copies run at once and at most one runs per source. A copy has a
15-minute limit. Failures retry after 1, 2, 4 and then progressively longer
delays, capped at one hour. `source.publish_failed` records a retry;
`source.published` is available at debug log level. A restart safely returns an
interrupted copy to the queue. Removing a source skips its pending copies but
does not delete anything already published.

## Operations

- Use `nightagent validate` after editing source configuration.
- Use `nightagent doctor` to check source reachability and permissions.
- Check `source.skipped` when one source contributes no prompts to a start.
- Check `prompt.kept` when a taken prompt remains in its source.
- Check `source.publish_failed` for output permissions, capacity or network
  failures. Retrying is automatic.
- Use lifecycle rules at the destination to expire published copies.
  NightAgent never removes a complete published run on its own.
