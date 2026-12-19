
## How to fix (every fix worker of review round 2)
- The findings are in `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/reviews/round2-*.md` (read the rows named above in full, with "How to make it happen" and "Fix"). Reviewers left scratch tests under `/private/tmp/claude-501/review-*/` — reuse them as a start where they help.
- **Test first** for every finding: a test that fails on the current code for the reason the finding gives, then the fix, then the test passes. A finding about a test that cannot fail is fixed when that test fails against a deliberately broken version (show it once by hand, then restore) and passes on the real code.
- The specification (`.plan/app-logs/spec.md`, `events.md`) wins. If a finding's proposed fix would change what an operator sees beyond the specification, choose the smallest fix inside it and say so.
- If you judge a finding wrong after checking, do not fix it: say why in the report (with the code path).
- Keep every file you touch under ~450 lines (split into new files of your own prefix if needed). No new dependency.
- Do not export GIT_AUTHOR_NAME or similar in a shell that runs tests; set the neutral author only on the commit command.
- Report: STATUS, then one line per finding id: `fixed` (test name), `not fixed` (why), and `make test` (and the other commands below) with results.
