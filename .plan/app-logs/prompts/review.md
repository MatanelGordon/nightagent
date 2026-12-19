# Review {ROUND}, reviewer `{SLUG}`: {TITLE}

You review code you did not write, for NightAgent's new application log and Logs page (one pull request, both parts). You find defects; you do NOT change any code. Write your findings to `{OUT}` (the only file you may create or change) and end with a short summary.

## What to read
- The change: `git -C {WT} diff d9df07d..HEAD -- {PATHS}`, at the fixed commit in the read-only worktree `{WT}` (cd there; do not commit, do not edit). `d9df07d` is the base (recurring prompts with main merged in). Read the whole files where the diff is not enough.
- What it must do: `{WT}/.plan/app-logs/spec.md` (the specification; sections {SECTIONS}), `events.md` (every event), `tests.md`, and `plan.md` (Background, Contracts, and Amendments, which hold the operator's answers: step output is kept 7 days by default; one pull request).
- You may run tests to prove a finding: `make fixtures` once, then `go test -mod=vendor -count=1 -run 'TestName' .` or `make test-only TESTS="…"`. Browser parts need `NIGHTAGENT_PLAYWRIGHT=~/.hermes/hermes-agent/node_modules/playwright-core NIGHTAGENT_SCREENSHOTS=/tmp/review-shots` and free ports; use only ports {PORT} to {PORT9}. Put any scratch file under `/private/tmp/claude-501/review-{SLUG}/`, never in the worktree. Never export GIT_AUTHOR_NAME or similar into a shell that runs tests.

## Focus
{FOCUS}

## What a finding is
A defect you can point at: a place (`file:line`), a way to make it happen (inputs or steps, or a failing test you wrote in your scratch folder and ran), what goes wrong, and the smallest fix you would make. Not style preferences; not "consider". Weight:
- **CRITICAL** — data loss, a secret leaving the server, a crash or hang of the service, a security hole.
- **HIGH** — the specification or an acceptance criterion is not met in a way an operator would notice; a race; an error dropped silently; a test that cannot fail for the thing it claims to prove.
- **MEDIUM** — wrong in an edge case; misleading message; missing test for a stated case; a file far above 800 lines.
- **LOW** — small inaccuracy, naming, comments that say something false.
Verify each finding before you write it (read the code path, or run it). Drop what you cannot make happen. Say so if you found nothing in an area you checked.

## Output: `{OUT}`
```
# Review {ROUND} — {SLUG}: {TITLE}
Commit: <sha>   Scope: <paths>
| # | Weight | Place | Finding | How to make it happen | Fix |
|---|---|---|---|---|---|
| {SLUG}-1 | HIGH | file.go:123 | … | … | … |
## Checked and fine
- <areas you checked and found correct, one line each>
```
Your final message: the number of findings per weight and the three most important, under 150 words.
