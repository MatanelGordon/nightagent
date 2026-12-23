# Contributing

Thanks for helping. This page is the short path from a fresh clone to a pull request that passes its checks. Coding agents should also read [AGENTS.md](AGENTS.md).

## Set up

The quickest start is a GitHub Codespace: open the repository, choose **Code → Codespaces → Create**. It has Go, Node 24 and Docker. Locally you need Go (see `go.mod` and the [Development](README.md#development) section of the README), Node 24 and `bash`.

Builds never use the network: dependencies are vendored (`vendor/`) and the `Makefile` sets `-mod=vendor`.

```sh
make test      # unit and integration tests (about 2 minutes), and a syntax check of the JavaScript
make build     # build/nightagent
make hooks     # optional: run the linters before every commit in this clone
```

`make test-only TESTS="TestA TestB"` runs the Go tests whose names begin with those words, which is faster while you work.

## Lint and format

One command per job, for every language in the repository (Go, shell, Python, Dockerfiles, GitHub Actions workflows, JavaScript, and a secret scan):

```sh
make lint            # the files you changed (against origin/main)
make lint-all        # every file
make fmt             # fix what a formatter can fix, in the files you changed
make lint TOOLS=go   # one tool: go, shell, python, docker, actions, js, secrets
make lint-test       # the tests of the lint scripts themselves (scripts/lint/test.sh)
```

The tools are pinned to exact versions with checksums and download into `build/lint-tools` on first use. Without a network, put the tools on your `PATH` and set `LINT_USE_PATH=1`.

A tool script exits 0 when its files are clean, 1 when it found problems and 2 when the tool could not check them, as with a config that it cannot read. Then it prints the tool's own message: a linter that did not run never counts as clean.

### The ratchet

Old code has problems nobody should have to fix just to touch a file. Each tool keeps a baseline of what `main` already has in `scripts/lint/baseline/<tool>.tsv`. A pull request fails only on problems **beyond** the baseline, so your change must not add new ones, and fixing old ones is welcome but optional. `make fmt` never reformats a file that is baselined as unformatted, so a small change stays a small diff.

When a change fixes old problems, lower the baseline with `LINT_BASELINE=update scripts/lint/<tool>.sh --all` and commit it. Never raise a baseline to let a new problem through. `make lint` and CI count the baseline of the merge base, not the one in your change, so a raised or added entry lets nothing through: it counts only once it is on `main`, where a reviewer saw it. `make lint-all` counts the baseline in your working tree. The secrets baseline stays empty: a secret is never accepted.

## Commits and pull requests

- Commit messages are `<type>: <description>`, with a body that says why. Types: `feat`, `fix`, `refactor`, `docs`, `test`, `chore`, `ci`, `perf`.
- Change `main` only through a pull request. Fill in the template, above all **How to test**: the steps and the pages to check. The QA step reads it and tries the change in a real browser.
- Add tests for new behaviour, update the docs, and add a line under `## Unreleased` in [CHANGELOG.md](CHANGELOG.md) for anything a user can see.
- A new log event needs an entry in `events.go`, a test that causes it and a place that writes it; run `make event-docs` to write `docs/EVENTS.md` again.

These checks run on every pull request to `main`: **Unit tests**, one **Lint** job per language, **Secret scan**, **Security** (vulnerability check and CodeQL) and **QA** (see [docs/PR-QA.md](docs/PR-QA.md)).

## Secrets

Never commit a token, key, password or credential, not even a test one that looks real. Workflows read secrets only through `${{ secrets.NAME }}`, and only from `main`: the QA agent's credential is a secret of the `pr-qa` environment, which serves `main` alone (see [docs/PR-QA.md](docs/PR-QA.md)). If a secret reaches a commit, treat it as leaked: revoke it first, then ask for the history to be cleaned. A fake key that a test needs on purpose goes in the allowlist of `.gitleaks.toml` as a regular expression that matches that one value exactly, with a comment that says where it is and why it is made up. Never allowlist a whole file: a real key could follow the fake one into it. Better still, make the key when the test runs. The **Secret scan** of a pull request starts on `pull_request_target`, so GitHub runs `secret-scan.yml` as the base branch has it, never the pull request's copy, and that workflow runs the base's `scripts/lint/secrets.sh` and `.gitleaks.toml`: a change to any of the three counts once it is merged, and `.gitleaksignore` files and `gitleaks:allow` comments hide nothing. `pull_request_target` is safe there because nothing of the pull request runs: the job has no secret, its token may only read, it checks out only the base, and it reads the pull request's commits as git objects.

Report a vulnerability privately, as [SECURITY.md](SECURITY.md) describes.
