# A log for everything, a page to search it, and a chat that explains it

**Status:** draft · Full plan: [plan.md](plan.md) · Every user flow: [spec.md](spec.md) · Every event: [events.md](events.md) · What to test: [tests.md](tests.md) · Who does what: [workers.md](workers.md)

NightAgent will write one clear record for every important moment and every error. A new Logs page lets you pick a time range, filter it, query it with SQL, and ask your own model.

![What is logged today and after this plan](diagrams/overview.svg)

## What changes
- 71 named events say what happened, where, when and what to do next. A ten-step night writes about 45.
- Log files change daily or at 10 MB, and go after 30 days or above 200 MB.
- Only the range you choose is loaded into your browser, up to 200,000 rows.
- SQL runs in your browser, in the Monaco editor with SQLite colours, completion and error marks.
- The chat searches by itself with SQL, links its answers to rows, and recommends queries. A typical question takes five calls of 4,000 tokens.

![The Logs page on a desktop screen](diagrams/screen.svg)

## Your call
| # | Question | Options | Recommended | If you say nothing |
|---|---|---|---|---|
| Q1 | When does the work start? | After pull request 2 (recurring prompts) is merged, or now | After it | After it |
| Q2 | What may the chat read? | Records and agent sessions, or records only | Both | Both |
| Q3 | How long is the agents' full output kept? (Reports stay) | Forever, or 90 days | 90 days: the largest log | Forever |
| Q4 | Did "an evil happened" mean an eval, a schedule's script being run? | Yes, or something else | Yes | Yes |
| Q5 | Where is chat history kept? | Until you reload, or on the server | Until reload | Until reload |
| Q6 | Log commands typed in a terminal too? | No, or yes | No | No |
| Q7 | Merge the log first, before the page is ready? | Yes, or all together | Yes: useful alone | Yes |

## Already decided
- Logs stay plain files; the server gets no database.
- Questions and excerpts go only to your report model's server.
- The chat can read, never change anything.
- SQLite and Monaco ship inside NightAgent, so it works offline. The program grows by 5.7 MB.

## How the work is split
One worker prepares the shared code. Then up to four work at once, each with its own files, brief and tests.

![Workers, what each waits for, and the two pull requests](diagrams/work.svg)

## Risks
| Risk | What the plan does about it |
|---|---|
| A small model writes wrong SQL | It sees SQLite's message and passes ten test questions first |
| A secret appears in a log | Known secrets are hidden; the page says this is not complete |
| Monaco's version without a build step is outdated | Fixed version, tested, with a plain text field as fallback |
| Pull request 2 changes the same files | Work starts after it is merged |

## Not in this plan
- Alerts, charts, saved views, and sending logs elsewhere.
- Monaco on phones (a plain text field instead).

## How we will know it worked
- You find why a step failed in three clicks, without a shell.
- 25 acceptance criteria, most checked by `make test` and `make e2e`.
- Your own model answers at least eight of ten known questions correctly.
