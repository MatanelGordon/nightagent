# Schedule prompts on the Prompts page or the API, and join chains

**Status:** approved · Full plan for the agent: [plan.md](plan.md) · Sketch: [prompts-schedule.html](sketch/prompts-schedule.html)

A file in a folder only waits. You schedule it on the Prompts page or with `POST /api/queue`, which copies it byte for byte. A step can wait for several chains.

![How a prompt reaches a run, before and after scheduling](diagrams/overview.svg)

## What changes
- Prompts gets three tabs: Queue, Waiting, History.
- Add a prompt: the file, when it runs, what it waits for.
- The canvas lets you pick only last steps: one continues a chain, several make a join.
- `POST /api/queue` takes the file plus `after: ["2a","2b"]` or `new_chain: true`.
- Upgraded installs keep running inbox files by their names; fresh installs don't.

![A join of chains a and b](diagrams/join.svg)

## Already decided
- Q1: chains start in the order they were scheduled; no reordering in this pull request. Later, if needed: one route that reorders `chains`.
- Q2: a prompt scheduled while a run works waits for the next start; a run's steps are fixed once `run.json` exists.
- Q3: an ordinary step is not given its parent's answer; only a join is.
- Keep it waiting shows no canvas.
- A join runs once in a new session, given every parent's answer.
- A failed parent skips the join and what follows it.
- After a join the chains continue as one chain.
- No cycles: entries attach only to existing last steps; the API still checks.
- Steps gain `after`; old runs behave as before.
- First start of this release imports the inbox into the queue once, by the old names.
- `folders.schedule_by_name`: on for upgraded configurations, off in the example file.
- History: Run again opens the same dialog; `POST /api/history/run` is not built. Put back makes a waiting file.
- Sources: no automatic collection; priority orders the Waiting list.
- One pull request, `feat/scheduling`, after `feat/history` merges; prompt-files and sources follow.
- Two Codex review rounds at xhigh reasoning, each writing PR comments.

## Risks
| Risk | What the plan does about it |
|---|---|
| `advance` is the busiest code path | Same single pass; `TestRunGraphOldRuns` replays every chain fixture |
| Queue write fails after a run commits | Starts stop (`queueFault`); restart drops taken entries |
| A file runs twice, by name and from the queue | `queueHolds` skips same source, name and bytes |
| Old UI cannot schedule | Upgraded installs keep scheduling by name |
| Join answers too large for one argument | 16 KiB each, 64 KiB in all, with the path to the rest |
| Labels move after a removal | Ids never change; `If-Match` guards labels |

## Not in this plan
- UI code: the Svelte plan's `p2-schedule-ui` builds it.
- Adding steps to a run already working.
- Forks and joins by file name.
- Prompt files (sibling plan) and S3 (sources plan).

## How we will know it worked
- A join scheduled by API runs after both parents, in a new session, given both answers: `make test-only TESTS="TestQueueJoinEndToEnd"`.
- After an upgrade, the old inbox shows in the queue and runs once: `make test-only TESTS="TestQueueImportUpgrade"`.
- `make test` green in a Codespace; "Unit tests" green on the pull request's head.
