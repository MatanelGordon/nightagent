# Task: worker `page-samples` of the app-logs plan — the night fixture the rest of part 2 is tested against (wave 1)

You are an autonomous coding subagent in an isolated git worktree: `{WT}` (branch `sa/page-samples`). Work only there. Do not ask questions; pick the most conventional option, proceed, and note it in your report.

FIRST: if `WORKER-HANDOFF.md` exists at the worktree root, read it and continue from its NEXT line.

**Your brief:** `page-samples` in `.plan/app-logs/workers.md`, steps 3 and 4 only (steps 1, 2 and 5 are done: `fake-claude`, `fake-vllm` and the four `testdata/harness/*-tools.jsonl` already exist). Read plan.md "Fixtures" and "Tool calls in samples"; spec 6.1, 7, 9.5, 11 (the range); `events.md` (all); `tests.md` section 2, the row `TestFixtureNight` and `TestToolSamples` of section 4, and section 6 (the ten facts).

## Scope — what you own
`testdata/logs/night/**`, `testdata/logs/overview.txt`, `testdata/logs/range.jsonl`, `logsfixtures_test.go` (add `TestFixtureNight`, `TestToolSamples`; keep `TestFakeModel`, `TestFakeClaudeTools`), `WORKER-HANDOFF.md`, your status file (slug `page-samples`).

## Off-limits
Every other file. Other workers change most Go files of the root package right now.

## What to build
`testdata/logs/night/` is a copy of a share after one night: `logs/nightagent-<UTC time of first record>.jsonl` (records exactly in the format of spec 6.1, one per line, about 400 of which few are problems), `results/<run>/run.json` and step logs `<step>.log` with `<step>.times` (`<offset> <unix ms>` per line) using the lines of the four harness samples, so the facts of tests.md section 6 are true and can be found by a plain text search. Use the run `2026-12-18_1700`, timezone `Asia/Jerusalem`, the steps named in tests.md section 6 (e.g. `01a-tests.md`, `02a-refactor.md`, `03b-docs.md`), and every event of the registry that can be in a file except `login.refused`, `chat.*` and `log.write_failed`. Use `go run`-free Go tests only; the fixture is static files you write.
Write `range.jsonl` by hand: the exact answer of `GET api/logs/range` for the whole night (state line, rows in time order with `ref`, end line), as spec section 11 defines. Write `overview.txt`: the overview of spec 9.5 for that range.
Before you write the fixture, read `events.go` and the shape of `run.json` in `engine.go` so every record and state file matches the code.

## Acceptance criteria
1. `make test-only TESTS="TestFixtureNight TestToolSamples TestFakeModel TestFakeClaudeTools"` passes: every record fits the registry (known event, its level, all fields that are not optional, no unknown field), every step log fits its `.times` and `run.json`, the ten facts can be found by a plain search; each tools sample has a command that works and one that fails and no name, home folder or address.
2. `make test` passes.

## Iterations and WORKER-HANDOFF.md
Work in slices. After each finished part, or when your budget is mostly used, overwrite `WORKER-HANDOFF.md` (OBJECTIVE verbatim: "The night fixture of .plan/app-logs/workers.md page-samples steps 3 and 4", DONE with commit shas, NEXT, BLOCKED, DECISIONS) and commit it. Delete it and commit in the final iteration.
