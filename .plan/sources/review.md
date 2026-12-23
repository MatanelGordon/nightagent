# Prompts from many folders and S3 buckets

**Status:** approved (2026-12-23), rebuilt on [scheduling](../scheduling/plan.md); build after scheduling and prompt-files · Full plan for the agent: [plan.md](plan.md)

A source is a library of waiting files: shared folders and S3-compatible buckets such as MinIO. You schedule a file from any source on the Waiting tab or with `POST /api/queue`. Outputs go back to the source each prompt came from.

![Where prompts come from and where outputs go, today and after this plan](diagrams/flow.svg)

## What changes
- A `sources:` list; today's share becomes the source `default`.
- No collection by priority, no per-night limit; priority only orders the Waiting tab's source list.
- `POST /api/queue` and `GET /api/queue/waiting` take `source`; the file is copied into the queue.
- `schedule_by_name` per source (off by default; `default` follows the folders setting): only those are read at a start.
- A source that is down is skipped; no by-name prompt runs twice, even with two NightAgents on one bucket.
- The Waiting tab's source switcher replaces a Sources screen on Prompts.

## Your call
| # | Question | Options | Recommended | If you say nothing |
|---|---|---|---|---|
| Q1 | A taken folder prompt that cannot be removed | never run again / run again | never again | never again |
| Q2 | A source down at the start | skip / retry that night | skip | skip |
| Q5 | Recurring prompts | local / copy to a source | local | local |
| Q6 | Two NightAgents, no conditional writes | warn / refuse | warn | warn |
| Q7 | Copies when history deletes a run | keep / delete | keep | keep |
| Q8 | Front matter from a source | allowed / off switch | allowed | allowed |

## Already decided
- Q3: no collection by priority; priority orders the Waiting list only.
- Q4: entries keep their names; by-name steps of other sources are `<source>.<file>`.
- Own small S3 client; no new dependency.
- Local `results/` stays the original; sources get copies.
- S3 claims use `If-None-Match: *`; AWS, MinIO and R2 support it.
- Secrets are masked, scrubbed from logs, sent only to their endpoint.

![How the sources pull request is built](diagrams/prs.svg)

One pull request, `feat/sources`, in five packages, after scheduling and prompt-files merge.

## Risks
| Risk | What the plan does about it |
|---|---|
| The start lets go of the engine lock while a bucket answers | Only for remote by-name sources; race tests |
| Bucket writers can steer the agent | Documented; Q8 |

## How we will know it worked
- `make test` passes; `TestSourcesNight` runs one by-name source and one file scheduled from a bucket.
- `testdata/s3/e2e.sh`: the same against real MinIO, and two NightAgents taking each prompt once.
