# Keep every prompt a run takes, and run it again

**Status:** reviewed · Full plan for the agent: [plan.md](plan.md)

Runs already copy each prompt into `archive/<run>/`, byte for byte. Nothing lists, reuses or removes those copies. This plan turns them into a History: kept 7 days, runnable again now, or put back for the next night.

![What happens to a prompt after a run takes it](diagrams/overview.svg)

## What changes
- `history.keep_days` (default 7, 0 keeps forever) removes old copies; answers and reports stay.
- `GET /api/history` lists kept prompts; `/raw` returns the exact original bytes.
- `POST /api/history/run` starts a new run from them, same or edited text. The old run stays untouched.
- `POST /api/history/enqueue` puts them back through `enqueuePrompt`, never overwriting a prompt.
- In-place Retry of a run whose copies are gone answers 409 with the reason.
- A rerun that is still working no longer blocks the nightly start; the night waits behind it.

## Your call
| # | Question | Options | Recommended | If you say nothing |
|---|---|---|---|---|
| Q1 | Where History lives in the UI | tab in Prompts · own rail item | tab in Prompts | tab in Prompts |
| Q2 | Old copies at the first start after the update | remove at once · keep 7 more days | keep 7 more days | keep 7 more days |
| Q3 | What `keep_days` removes | prompt copies only · whole old runs | copies only | copies only |
| Q4 | Run again while another run works | refuse, offer Put back · wait in line | refuse | refuse |
| Q5 | Terminal command `nightagent history` | none · list and enqueue | none | none |

## Already decided
- History is the archive plus `run.json`, with no new store, so earlier releases' archives count at once.
- Runs record `trigger`; steps record `source` and `rerun_of`.
- Reruns never reuse `origin`, which means "recurring" to the schedule code.
- A name clash in the inbox asks first. One click picks a free name.
- The sweep marks, renames under the lock, deletes outside it. A crash is finished next round.
- No UI code here: the Svelte plan absorbs U1–U11.

## Pull request
One PR, `feat/history`, holds the whole feature. H1 goes first; then H2, H3 and H4 run at once in separate files and worktrees.

![One pull request: H1 first, then H2, H3 and H4 at once](diagrams/pull-requests.svg)

## Risks
| Risk | What the plan does about it |
|---|---|
| Deletes the only copy of a moved prompt | Finished runs only; grace (Q2); 0 keeps forever |
| Both plans edit `config.go`, `engine_start.go`, `server.go`, docs | Hunks assigned per plan, all in H1; the two feature PRs merge one at a time |
| `enqueuePrompt` may not fit S3 | Sources planner confirms it before H4 |
| Browser turns CRLF into LF | Server uses the archived bytes unless text was edited |
| Older releases refuse `history` in YAML | Docs say to remove it before going back |

## Not in this plan
- Sources, S3 and connector cards: the sources plan.
- UI code, release zips, a size cap on the archive.

## How we will know it worked
- `make test` is green in a Codespace after each package, and "Unit tests" passes on the PR's exact head before it merges.
- `make test-only TESTS="TestHistorySweepEndToEnd TestHistoryRerunEndToEnd TestHistoryEnqueueEndToEnd"` passes on `feat/history`.
