# Answers: scheduling, prompt files and PR 11

Checked at `feat/history` `dc85903` (scheduling, prompt files) and `feat/logs-session` `6f797ec` (PR 11). Claude Code's flags were read in its documentation on 2026-12-23.

## Scheduling
- **Q1: The order they were scheduled; no reordering in this pull request.** The plan is right. The approved sketch has no control for it, and `queue.json` keeps `chains` as an ordered list, so reordering later is one route and no new format.
- **Q2: The next start.** The plan is right. A run's steps are fixed once `run.json` exists, and a manual start is refused while any run is unfinished (`engine_start.go:53`). The dialog names the next start, so nobody waits by surprise.
- **Q3: No.** The plan is right. Every chain of today would get new text and spend tokens in each step, and the approved sketch says "continues that chain" for one parent.

## Prompt files
- **Q1: A marked folder: `report.files/` beside `report.md`.** Folders in the inbox are ignored today (`prompts.go:112`), and upgraded installs keep by-name scheduling and `move` (`config.go:33`). So a `report/` that was already there would leave the inbox with its prompt and go after `history.keep_days`, or refuse the night when it is over a limit. A marked name takes only folders made for it. **REVISIT**
- **Q2: Always empty when the configuration does not set it.** NightAgent suggests flags that widen what a harness may do and never adds them (`docs/DECISIONS.md:10`, `harness.go:31`), and `--add-dir` also lets Claude Code edit the folder and load skills and subagents from a `.claude/` inside it. The recipes that work at night skip permission checks (`docs/CONFIG.md:29`) and need no flag; the presets and a comment in the example file carry it for the others. **REVISIT**
- **Q3: 64 MiB and 1000 files.** The plan is right. Both are settings, and larger data belongs in the context folder, which is never copied.
- **Q4: Later.** The plan is right. It changes how the wrapper talks to the remote machine, and its end-to-end test. Until then `docs/DOCKER.md` says that the folders are on the NightAgent machine.
- **Q5: `context`, created at start; no step is told of it while it is empty.** NightAgent already makes its share folders at start (`engine.go:138`). Without the second half, every prompt of every install would get a new line about an empty folder, and over SSH about a folder that the remote machine does not have.

## PR 11
- **Keep 30 seconds, and keep holding the rows instead of filling the session in later.** Every preset names its session in its first lines (`harnessoutput.go:69-80`), so its rows wait only while it starts, and 30 seconds is also the SSH wrapper's connection limit (`remote/nightagent-ssh:42`). Only a harness that never names a session pays, and only on the Logs page: `step.started` and the step page's live view do not wait. Filling in later ends the range's promises that no row comes twice and that a row is the same in every request (`docs/API.md:58-60`, `docs/LOGS.md:168`), and needs an update path through the browser's database (`web/logs-worker.js:155`) in the UI that the Svelte plan replaces.

## Later
- Scheduling Q1: a route that reorders `chains`.
- Scheduling Q3: a switch on one prompt that gives it its parent's answer.
- Prompt files Q1: also take `report/`, with a rule for folders that were in an inbox before.
- Prompt files Q2: `nightagent doctor` says when `harness.dir_args` is empty.
- Prompt files Q4: `nightagent-ssh` copies a prompt's files and the context folder to the remote machine.
- PR 11: end the wait at the first line of an attempt that is neither JSON nor from stderr, so a plain-text harness waits only until it prints.

## REVISIT
- Prompt files Q1: the folder is `report.files/`, not the `report/` that the plan recommended.
- Prompt files Q2: no `--add-dir` unless set. Claude Code that keeps its permission checks and works in a folder that does not hold the share cannot read a prompt's files until `harness.dir_args` is set.
