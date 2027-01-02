# Guide for coding agents

This file is for any coding agent (Codex, Claude Code and others). Humans: see [CONTRIBUTING.md](CONTRIBUTING.md). `CLAUDE.md` imports this file, so both read one source.

NightAgent is a Go service with an embedded web UI. It runs Markdown prompts through a coding-agent CLI overnight and writes a morning report. See [README.md](README.md) for what it does.

## Layout

- Go code is in the repository root (package `main`): `engine*.go`, `runner*.go`, `server.go`, `eventlog*.go`, and so on. The README's "Project layout" table lists each file group.
- `web/` is the UI (plain HTML, CSS and JavaScript, embedded in the binary). `web/vendor/` is third-party and untouched.
- `templates/` holds prompt and report templates; `docs/` the guides; `remote/`, `docker/` and `Dockerfile` the SSH wrapper and image.
- `scripts/` holds release, test and browser-test scripts. `scripts/lint/` holds the linters and `scripts/git-hooks/` the opt-in pre-commit and pre-push hooks.
- `testdata/` holds fakes (`fake-claude`, `fake-vllm`) and recorded output. `vendor/` is vendored Go code: never edit it by hand.

## Build, test, lint

Builds are offline: `-mod=vendor`, `GOPROXY=off`, `GOTOOLCHAIN=local`. Run builds and tests in a Codespace or another machine with Go and Node 24, not on a small laptop disk.

| Task                    | Command                               |
| ----------------------- | ------------------------------------- |
| Build                   | `make build`                          |
| All tests (about 2 min) | `make test`                           |
| Some Go tests           | `make test-only TESTS="TestA TestB"`  |
| Race detector           | `make test-race TESTS="TestEventLog"` |
| Browser tests           | `make e2e` (`SHARD=2/5` for one)      |
| Fast checks before push | `make prepush`                        |
| Lint changed files      | `make lint` (`TOOLS=go` for one tool) |
| Lint every file         | `make lint-all`                       |
| Format                  | `make fmt`                            |
| Test the lint scripts   | `make lint-test`                      |
| Event docs              | `make event-docs`                     |

Linters exist for Go, shell, Python, Dockerfiles, workflows and JavaScript, plus a secret scan. They work as a ratchet: a change fails only on problems beyond `scripts/lint/baseline/<tool>.tsv` as it is at the merge base, and a change that adds or raises an entry of a baseline fails. Do not raise a baseline. Do not reformat files you do not need to change.

## Conventions

- Follow the surrounding code: naming, comment density, error handling and the test style of the nearby `_test.go` files.
- Write the test first and watch it fail. Handle every error; never swallow one. Prefer new values to mutation.
- Keep files focused: about 400 lines, never over 800.
- A user-visible change updates `docs/` and adds a line under `## Unreleased` in `CHANGELOG.md`. A new log event needs an entry in `events.go`, a test and a writer; then run `make event-docs`.
- Commit messages are `<type>: <description>` with types `feat`, `fix`, `refactor`, `docs`, `test`, `chore`, `ci`, `perf`.

## Rules that never bend

- **No secrets.** Never write a token, key, password or credential into a file, a commit, a log or a pull request. Workflows read secrets only as `${{ secrets.NAME }}`. Never print the environment. `scripts/lint/secrets.sh` scans for leaks.
- **No AI attribution.** No `Co-Authored-By` trailer, no "Generated with" line, and no sentence saying an AI wrote the change, in commits, pull requests, issues or comments.
- **No personal data.** No personal names, emails or home paths (`/Users/...`) in files. Use `example.com`, `/home/night` or relative paths.
- Every `uses:` in a workflow is pinned to a full commit SHA with the version in a comment; each workflow sets minimal `permissions:`.
- Change `main` only through a pull request. Do not push to `main` or force-push.

## How a pull request is checked

Run `make prepush` before every push: it takes under a minute and finds what fails most often. Then every pull request, also one into a feature branch, runs **Unit tests**, **Race tests**, **Changed tests** and **Browser tests** (`tests.yml`) and one **Lint** job per tool (`lint.yml`), including **Lint (secrets)**. In a pull request into another branch than `main` the first two are named **Unit tests (stacked)** and **Race tests (stacked)**.

A new browser test goes into the list of `scripts/e2e-shards.cjs`, starts its browser with `launch()` of `scripts/e2e-browser.cjs`, and writes its time limits as `limit(ms)` of `scripts/e2e-time.cjs`. `make test-e2e-target` checks all three.
