# Plan: CI, linters and PR QA

**Status:** executing (2026-12-23)

## The owner's request (verbatim)
"ok can you also spawn a subagent that creates pipelines and checks for UT for every Pull request opened to main and can you add some sort of linter so that you wont need to obsess about linting and organaizing your code? this applies to all programming languages in this project. can you work on it from a worktree here and split to as many agents as possible and just make it work? this needs to look like a professional repo. for every PR opened to main, can you also make a claude step that scans the Pr, reads the description and manually tests it with pupetteer to make sure it is working? and i am talking about both visual testing and functionality wise. all of that work will and should be ported to another cli agent. and also do not expose my creds or keys anywhere on git be super careful"

## Goal
Every pull request to `main` runs these checks:
- the unit tests, as today: the job "Unit tests" in `tests.yml`, unchanged and still required;
- one lint job per language;
- security checks;
- a QA agent. It reads the PR's description, starts the built app, drives it in a real browser with Puppeteer (visual and functional), and posts what it found as a PR comment with screenshots.

The QA step is agent-neutral. Claude Code runs it today, and any other CLI agent (Codex first) can run it through the same interface, in CI or locally. No credential is ever written to the repository.

## Done means
- `make lint`, `make lint-all` and `make fmt` work on a fresh clone in a Codespace. They download the pinned tools and verify their checksums.
- On a pull request, the lint, security and QA workflows run.
  - Lint and security are green on this PR.
  - QA posts a report, or, when no agent secret is configured, a clear notice that it skipped.
- `AGENTS.md` tells any coding agent how to build, test, lint and format.

## Out of scope
- Reformatting existing code. Linters check changed files by default (a ratchet), so open branches do not conflict.
- The ESLint and Prettier setup for `web/src` (Svelte and TypeScript). It lands on `feat/svelte-ui` after its phase 2.
- Changing `tests.yml`, which `feat/svelte-ui` also edits.

## The lint contract (already in place: `scripts/lint/lib.sh` and `run.sh`, base commit)
- `scripts/lint/<tool>.sh [--fix] [--all]` sources `lib.sh` and exits 0 when clean, 1 on findings and 2 when it cannot run.
- `lint_files REGEX` lists this run's files: by default those changed against the merge base with `LINT_BASE` (default `origin/main`) plus untracked files; with `--all`, every tracked file. `vendor/`, `web/vendor`, `web/fonts`, `web/dist`, `build/` and `node_modules` are always skipped.
- `lint_fetch NAME VERSION URL SHA256 [MEMBER]` downloads a pinned binary into `build/lint-tools` and verifies its SHA-256. Each tool script pins its version, and one checksum per platform: linux_amd64 and linux_arm64 at least, darwin_arm64 when the tool publishes it. `LINT_USE_PATH=1` uses tools from PATH instead, for offline machines.
- `lint_report NAME STATUS` prints the summary line.
- **Ratchet:** `lint_ratchet TOOL` reads findings as `path<TAB>rule<TAB>message` on stdin and fails only on findings beyond `scripts/lint/baseline/TOOL.tsv` (`count<TAB>path<TAB>rule`). So old problems never block a PR that touches an old file, and new ones always do. `LINT_BASELINE=update scripts/lint/TOOL.sh --all` writes the baseline. Formatters report an unformatted file as rule `format`. Under `--fix` they leave baselined files alone (`lint_baselined TOOL PATH format`), so touching an old file never reformats it.
- Every tool must pass `scripts/lint/<tool>.sh --all` on this branch: either clean, or with its baseline committed. Each owner writes its own `scripts/lint/baseline/<tool>.tsv`, generated on `feat/ci`'s base, which is `main`.
- `run.sh` runs every `scripts/lint/*.sh` except `lib` and `run`, or the tools named after it. The Makefile targets are `lint`, `lint-all`, `fmt` (`--fix`) and `hooks`, and `TOOLS=go` picks one tool.
- Tool names, which are also the job names "Lint (<name>)" in CI: `go`, `shell`, `python`, `docker`, `actions`, `js`, `secrets`.

## Owners (disjoint files)
| Owner | Files |
|---|---|
| coordinator (base) | `scripts/lint/lib.sh`, `scripts/lint/run.sh`, `Makefile` targets, this plan |
| ci-lint-go | `.golangci.yml`, `scripts/lint/go.sh`, `scripts/lint/baseline/go.tsv` |
| ci-lint-scripts | `scripts/lint/shell.sh`, `scripts/lint/python.sh`, `scripts/lint/docker.sh`, `scripts/lint/actions.sh`, `.shellcheckrc`, `ruff.toml`, `.hadolint.yaml`, `scripts/lint/baseline/{shell,python,docker,actions}.tsv` |
| ci-lint-js | `scripts/lint/js.sh`, `tools/lint/package.json`, `tools/lint/package-lock.json`, `eslint.config.mjs`, `.prettierrc.json`, `.prettierignore`, `scripts/lint/baseline/js.tsv` |
| ci-repo | `.github/workflows/lint.yml`, `.github/workflows/security.yml`, `.github/dependabot.yml`, `.github/pull_request_template.md`, `.github/ISSUE_TEMPLATE/**`, `scripts/lint/secrets.sh`, `.gitleaks.toml`, `scripts/lint/baseline/secrets.tsv` (must stay empty: a secret is never baselined), `scripts/git-hooks/pre-commit`, `.editorconfig`, `CONTRIBUTING.md`, `SECURITY.md`, `AGENTS.md`, a "Development" section in `README.md`, `CHANGELOG.md` |
| ci-pr-qa | `.github/workflows/pr-qa.yml`, `scripts/pr-qa/**`, `testdata/pr-qa/**`, `docs/PR-QA.md`, `.gitignore` (build output of pr-qa only) |

## Rules for every owner
- **Secrets.** Never write a token, key, password or credential into any file, log or commit. Workflows read secrets only through `${{ secrets.NAME }}` in `env:` of the step that needs them. Never echo or print the environment. The QA workflow never runs for pull requests from forks.
- **Actions are pinned** to full commit SHAs, with the version in a comment (`uses: actions/checkout@<sha> # v4.2.2`). Each workflow sets `permissions:` to the minimum it needs.
- **Tools are pinned** to exact versions with checksums. Use no `latest` and no unpinned `curl | sh`.
- The neutral author goes on every commit. There is no AI attribution anywhere. Use no personal names, emails or home paths.

## Amendments
- **2026-12-23, review R2.3.** The secret scan of a pull request moved from `security.yml` to its own `secret-scan.yml`, which starts on `pull_request_target`, so GitHub runs it as `main` has it and a pull request cannot rewrite its own scan. It has no secret and may only read, checks out only the base, fetches the pull request's commits as git objects and runs no file of the pull request. The job keeps the name `Secret scan`; `push` to `main`, the weekly run and a manual run scan the whole history. The pull request that adds the file gets no run of it, because `main` has none yet.
- **2026-12-23, review R2.4.** Lint stays on `pull_request` with the pull request's own `lint.yml` and scripts: its jobs hold no secret, it is not a required check (the one active ruleset requires only `Unit tests`), and a change to `scripts/lint/**`, the configs or the workflows shows in the diff that the reviews read. `CONTRIBUTING.md` says how the owner makes lint and `Secret scan` block a merge from `main`. In an organization on GitHub Team or Enterprise Cloud, that is an organization ruleset with **Require workflows to pass before merging**, pointing at `lint.yml` and `secret-scan.yml` on `main`. The decision named a repository ruleset with that rule, but GitHub offers the rule only in organization rulesets, and this repository is in a personal account. So for this repository the docs name a repository ruleset that requires the checks by name.
- **2026-12-23, review R2.6.** `lint_fetch` keeps each tool's download in `build/lint-tools/NAME-VERSION/download`, checks it against the committed SHA-256 on every call, downloads it again when it is missing or does not match, and takes the binary out of it afresh, so an executable or a link left at the binary's path never runs.
- 2026-12-23: the owner dropped the AI QA pass, the separate secret-scan workflow and the security workflow; CI is the unit tests and the linters.
