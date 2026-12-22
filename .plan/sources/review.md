# Prompts from many folders and S3 buckets

**Status:** draft · Full plan for the agent: [plan.md](plan.md)

NightAgent will read prompts from several sources, shared folders and S3-compatible buckets such as MinIO, each with a priority. Answers, reports and step files go back to the source each prompt came from.

![Where prompts come from and where outputs go, today and after this plan](diagrams/flow.svg)

## What changes
- A `sources:` list in `nightagent.yaml`; today's share becomes the source `default`, unchanged.
- Each night takes prompts from every enabled source, higher priority first, at most `max_prompts` each.
- A source that is down or slow is skipped; the night goes on.
- No prompt runs twice, across nights or across two NightAgents on one bucket.
- Each step's outputs are copied to its source; the app still serves the local copy.
- An API to add, change, test and remove sources; the Svelte rewrite builds their cards.

## Your call
| # | Question | Options | Recommended | If you say nothing |
|---|---|---|---|---|
| Q1 | A taken folder prompt that cannot be removed | never run again / run again | never again | never again |
| Q2 | A source down at the start | skip until next start / retry that night | skip | skip |
| Q3 | Priority | strict / weighted share | strict, alternate within ties | strict |
| Q4 | Step names from other sources | `<source>.<file>` / refuse clashes | prefix | prefix |
| Q5 | Recurring prompts | stay local / copy to a source | local | local |
| Q6 | Two NightAgents, store without conditional writes | warn / refuse | warn | warn |
| Q7 | Copies in a source when history deletes a run | keep / delete | keep | keep |
| Q8 | Front matter in prompts from a source | allowed / per-source off switch | allowed, documented | allowed |

## Already decided
- Own small S3 client: every maintained S3 module needs Go 1.25 or 1.26, and the README promises 1.21.
- No new dependency; the binary grows by at most 1 MiB.
- Local `results/` stays the original; the SSH wrapper and reports work unchanged.
- One run per night holds every source's steps.
- S3 claims are objects written with `If-None-Match: *`; AWS, MinIO and R2 support it.
- Sources live beside the settings sections, so today's Settings page is untouched.
- Secrets are masked, scrubbed from logs, sent only to their endpoint.

![How the sources pull request is built](diagrams/prs.svg)

One pull request, `feat/sources`, in five packages: core; then engine, S3 and API in parallel; then finish. History is a separate pull request; either merges first.

## Risks
| Risk | What the plan does about it |
|---|---|
| The start lets go of the engine lock while a bucket answers | Only for remote sources; race tests |
| MinIO stopped publishing images | Pin a verified digest, or build from source |
| Hand-written signing can be wrong | AWS's published examples plus live MinIO |
| Bucket writers can steer the agent | Documented; Q8 |
| History plan edits the same files | Fixed order and per-file rules |

## Not in this plan
- UI in today's `web/*.js`.
- Serving outputs from S3, multipart uploads, proxies, cloud roles.
- Recurring prompts in a bucket.

## How we will know it worked
- `make test` passes; old tests change only for Q1.
- `TestSourcesNight`: three sources, priorities, a down source, outputs copied.
- `testdata/s3/e2e.sh` in the Codespace: the same night against real MinIO, and two NightAgents taking each prompt once.
