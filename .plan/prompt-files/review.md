# Give each prompt a folder of files, and every prompt a shared context folder

**Status:** approved (2026-12-23; Q1 and Q2 marked REVISIT for the owner) · Full plan for the agent: [plan.md](plan.md)

A prompt can bring data files beside it, which travel with it byte for byte. A shared `context/` folder is readable by every prompt.

![Where a prompt's files go](diagrams/overview.svg)

## What changes
- `report.files/` beside `report.md` is the prompt's files.
- Scheduling copies them into the queue entry; the run keeps them in `archive/<run>/.files/report.md/`.
- History keeps them; Schedule again and Put back reuse them; `history.keep_days` removes them.
- The agent gets `NIGHTAGENT_FILES_DIR`, `{files}`, `{context}` and a short note.
- The Claude Code and Copilot presets carry `--add-dir`; nothing is passed until `harness.dir_args` is set.
- Symbolic links, special files, or more than 64 MiB or 1000 files are refused, with `prompt.files_refused`.

## Already decided
- Q1 (REVISIT): the files folder is `report.files/` beside `report.md`.
- Q2 (REVISIT): `harness.dir_args` is empty unless set; presets and a comment in the example file carry `--add-dir`.
- Q3: 64 MiB and 1000 files per prompt.
- Q4: `nightagent-ssh` copies no files in this pull request; later.
- Q5: `context` created at start; an empty folder is told to no step.
- Files ride with each queue entry, in the slot the scheduling plan reserves.
- One walk checks a folder once, on the way in; later copies are links of a clean tree.
- The archived files are read-only (0440).
- The shared context is read live, never copied, and has no limit.
- Uploads use `application/octet-stream` on one route; everything else stays JSON.
- S3 comes with the sources plan, through `promptFilesStore`.
- One pull request, `feat/prompt-files`, after `feat/scheduling` merges.
- Two Codex review rounds at xhigh reasoning, each writing PR comments.

## Risks
| Risk | What the plan does about it |
|---|---|
| A folder `<stem>.files` beside a prompt is taken, and removed in `move` mode | No folder gets that name by accident; bold note in `CHANGELOG.md`; changed folders stay |
| The agent edits the archived copy | Files are 0440; the note says they are a copy |
| `--add-dir` also lets Claude Code edit, and load skills from the folder | Off unless set; docs say both beside the recipe |
| By-name starts copy under the engine lock | Bounded by the limits; the queue copies outside it |
| A second content type widens the API | One route, not CORS-safelisted, security pass in review |

## Not in this plan
- UI code: F1–F8 go to the Svelte plan.
- Files for recurring prompts.
- S3 kinds (sources plan) and SSH copying (Q4).

## How we will know it worked
- A prompt with two files is scheduled, archived byte for byte, and named to the harness: `make test-only TESTS="TestPromptFilesEndToEnd"`.
- Schedule again and Put back carry the same files: `make test-only TESTS="TestPromptFilesHistory"`.
- `make test` green in a Codespace; "Unit tests" green on the head.
