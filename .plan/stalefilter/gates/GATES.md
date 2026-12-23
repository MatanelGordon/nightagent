# Gates: stale Logs page

- [x] A disposed Logs page cannot mutate the shared engine after an awaited load finishes, and a newly mounted run page keeps its route and loads its range.
      CHECK: bash -lc 'source ~/.nvm/nvm.sh && flock /tmp/nightagent-heavy.lock npm --prefix web test -- --run src/logs/page/page.test.ts --coverage.enabled=false'
      EVIDENCE: 2026-12-23, 43 tests passed.
- [x] The Svelte and TypeScript checks pass.
      CHECK: bash -lc 'source ~/.nvm/nvm.sh && flock /tmp/nightagent-heavy.lock npm --prefix web run check'
      EVIDENCE: 2026-12-23, 0 errors and 0 warnings.
- [x] Changed JavaScript and Svelte files pass the repository linter against main.
      CHECK: bash -lc 'source ~/.nvm/nvm.sh && LINT_BASE=origin/main flock /tmp/nightagent-heavy.lock scripts/lint/js.sh'
      EVIDENCE: 2026-12-23, lint js clean.
- [x] The final diff contains one regression fix, its test, and one Unreleased changelog line, with no unrelated edits.
      CHECK: bash -lc 'git diff --check && test "$(git diff -- CHANGELOG.md | grep -c "^+[-] ")" -eq 1'
      EVIDENCE: 2026-12-23, diff check clean and one added Unreleased entry.
