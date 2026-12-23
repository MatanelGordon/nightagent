# Guide for coding agents

This file is for any coding agent (Codex, Claude Code and others). Humans: see [CONTRIBUTING.md](CONTRIBUTING.md). `CLAUDE.md` imports this file, so both read one source.

NightAgent is a Go service with an embedded web UI. It runs Markdown prompts through a coding-agent CLI overnight and writes a morning report. See [README.md](README.md) for what it does.

## Layout

- Go code is in the repository root (package `main`): `engine*.go`, `runner*.go`, `server.go`, `eventlog*.go`, and so on. The README's "Project layout" table lists each file group.
- `web/` is the UI (plain HTML, CSS and JavaScript, embedded in the binary). `web/vendor/` is third-party and untouched.
- `templates/` holds prompt and report templates; `docs/` the guides; `remote/`, `docker/` and `Dockerfile` the SSH wrapper and image.
- `scripts/` holds release, test and browser-test scripts. `scripts/lint/` holds the linters, `scripts/git-hooks/` the opt-in pre-commit hook, `scripts/pr-qa/` the QA agent step.
- `testdata/` holds fakes (`fake-claude`, `fake-vllm`) and recorded output. `vendor/` is vendored Go code: never edit it by hand.

## Build, test, lint

Builds are offline: `-mod=vendor`, `GOPROXY=off`, `GOTOOLCHAIN=local`. Run builds and tests in a Codespace or another machine with Go and Node 24, not on a small laptop disk.

| Task                    | Command                               |
| ----------------------- | ------------------------------------- |
| Build                   | `make build`                          |
| All tests (about 2 min) | `make test`                           |
| Some Go tests           | `make test-only TESTS="TestA TestB"`  |
| Race detector           | `make test-race TESTS="TestEventLog"` |
| Browser tests           | `make e2e`                            |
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

Every pull request to `main` runs: **Unit tests** (`tests.yml`), one **Lint (language)** job per tool (`lint.yml`), **Secret scan** (gitleaks in `secret-scan.yml`, which GitHub runs from `main`), **Security** (govulncheck and CodeQL in `security.yml`) and **QA** (`pr-qa.yml` builds the app with no credential, then `pr-qa-report.yml` tests it from `main`). The QA agent reads the description, starts the built app in a container and drives it in a real browser, then comments with what it found and screenshots, and sets the commit status **QA in the browser**. So the pull request description needs a **How to test** section with concrete steps and the pages to check. See [docs/PR-QA.md](docs/PR-QA.md).
