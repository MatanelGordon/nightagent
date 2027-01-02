# Contributing

Thanks for helping. This page is the short path from a fresh clone to a pull request that passes its checks. Coding agents should also read [AGENTS.md](AGENTS.md).

## Set up

The quickest start is a GitHub Codespace: open the repository, choose **Code → Codespaces → Create**. It has Go, Node 24 and Docker. Locally you need Go (see `go.mod` and the [Development](README.md#development) section of the README), Node 24 and `bash`.

Builds never use the network: dependencies are vendored (`vendor/`) and the `Makefile` sets `-mod=vendor`.

```sh
make test      # unit and integration tests (about 90 seconds), and a syntax check of the JavaScript
make test-changed # up to 60 reached Go tests, 5 times with the race detector
make build     # build/nightagent
make prepush   # the fast checks before a push, under a minute
make hooks     # optional: run the linters before every commit and make prepush before every push
```

`make test-only TESTS="TestA TestB"` runs the Go tests whose names begin with those words, which is faster while you work.

## Before you push

`make prepush` looks at the files that are not pushed yet and runs only what they need: the linters, `gofmt` and `go vet`, the tests of the event registry and the settings, up to 20 changed Go tests, the type check of `web/`, and the tests of the browser test runner. A change of documents only runs the linters. The logs are in `build/prepush/`. It checks the files as they are in your working tree and does not replace CI.

`make hooks` makes git run it before every push, in this clone and all its worktrees. `git push --no-verify` skips it once.

## One heavy job at a time

Builds, tests and linters that compile take all of a small machine, and with several worktrees or coding agents at work a few of them at once make it unusable. So every heavy `make` target first takes a lock that the whole machine shares, and another session waits for its turn:

```text
heavy-lock: waiting for feat/night-theme (make test), held for 48s; trying again in 13s
```

`scripts/heavy-lock.sh` does this, and `scripts/heavy-lock.ps1` is the same for PowerShell on Windows, with the same file.

- **The lock file** is `~/.tmp/nightagent/heavy.lock`. Its first line is the branch that holds the lock; the lines below name the host, the user, the process, the start and the command. It is not in the repository, because every worktree is a folder of its own and would have a lock of its own. `bash scripts/heavy-lock.sh --status` prints it.
- **Times.** The holder updates the file every 30 seconds and removes it at the end, also when the job fails or you press Ctrl+C. Who waits tries again after a random 10 to 20 seconds. A file that nobody updated for 2 minutes belongs to a session that crashed, and the next one that waits resets it. When its process still lives, or runs on another host such as a container, the lock is reset only after it stays untouched for another 35 seconds, because a machine that slept looks the same.
- **A lost lock.** When the file no longer names its holder, somebody else may have started, so the holder stops its job and exits with 76.
- **Half of the CPUs.** A job gets at most half of the CPUs, at least one, and a low priority: `GOMAXPROCS`, the processes of `make test`, the workers of Vitest, the parts of `make e2e-logs`, and on Linux also the CPUs it may run on at all. The browser tests run one after the other. `NIGHTAGENT_JOBS=3 make test` sets another number. A Docker build runs in the Docker daemon, which knows none of this; `make docker-e2e` and `make s3-e2e` pass the number on as the build argument `GOMAXPROCS`.
- **Other commands.** `make heavy CMD="go vet -mod=vendor ./..."` runs any command under the lock. A heavy target inside another one uses the lock that is already held.
- **Waiting limit.** `NIGHTAGENT_LOCK_MAX_WAIT=600` gives up after that many seconds, with exit status 75. Without it there is no limit.
- **A reset without a waiter.** `bash scripts/heavy-lock.sh --reap` resets a stale lock and ends. Nothing needs it, since every waiter does the same, but a timer may call it: `* * * * * bash /path/to/nightagent/scripts/heavy-lock.sh --reap` in the crontab of the user who runs the jobs.
- **Containers** see another home folder, so a job in a container does not know the lock of its host. Take the lock on the host, around `docker run`, or mount the folder into the container and name it with `NIGHTAGENT_LOCK_DIR`.

`NIGHTAGENT_LOCK_DISABLE=1` turns all of it off: the command runs as if the lock were not there. It is for pipelines and release builds, which have a machine of their own: the workflows in `.github/workflows`, the `Dockerfile` and `dev.sh` of the development zip set it. Only the value `1` counts. Coding agents must never use it ([AGENTS.md](AGENTS.md)), and `scripts/lint/lock.sh` fails when it stands anywhere else.

A new heavy target in the `Makefile` starts its commands with `$(HEAVY)`; `make test-heavy-lock` fails when one does not. `node-check`, `test-node-version-message`, `hooks` and `test-heavy-lock` itself are light and take no lock.

## Browser tests

`make chromium` installs Playwright, pinned in `tools/e2e`, and its headless Chromium. `make e2e` runs every browser test, `make e2e SHARD=2/5` one shard, and `make e2e-logs PART="list sql"` some parts of the Activity page. A failed test does not stop the others.

- **Shards.** `scripts/e2e-shards.cjs` lists every browser test and the CI job that runs it. Add a new test there. Each **Browser shard** job writes the seconds of its tests into its summary, so move a test when one shard falls behind. **Browser tests** passes only when every shard did.
- **Time limits.** Write every limit as `limit(milliseconds)` of `scripts/e2e-time.cjs`, with the time that a fast machine needs. It doubles them; `NIGHTAGENT_E2E_TIME_FACTOR=4` gives a slow machine more.
- **Failures.** A shard that fails uploads **browser-failures-n**, with a picture and the text of each page that a failed test had open. On your machine they are in `build/e2e-failures/`.
- **Pictures for the docs.** A green run publishes them in the **screenshots** artifact. Download it and copy the pictures used by the README and guides into `docs/screenshots/`.

## Lint and format

One command per job, for every language in the repository (Go, shell, Python, Dockerfiles, GitHub Actions workflows, JavaScript, a secret scan, and the places of the lock's off switch):

```sh
make lint            # the files you changed (against origin/main)
make lint-all        # every file
make fmt             # fix what a formatter can fix, in the files you changed
make lint TOOLS=go   # one tool: go, shell, python, docker, actions, js, lock, secrets
make lint-test       # the tests of the lint scripts themselves (scripts/lint/test.sh)
make test-scripts    # the tests of the test runner, the changed-test selector and the lock
```

The tools are pinned to exact versions with checksums and download into `build/lint-tools` on first use. Every run checks the kept download against its checksum again and takes the tool out of it afresh, so a file that something else left in `build/lint-tools` never runs. Without a network, put the tools on your `PATH` and set `LINT_USE_PATH=1`.

A tool script exits 0 when its files are clean, 1 when it found problems and 2 when the tool could not check them, as with a config that it cannot read. Then it prints the tool's own message: a linter that did not run never counts as clean.

### The ratchet

Old code has problems nobody should have to fix just to touch a file. Each tool keeps a baseline of what `main` already has in `scripts/lint/baseline/<tool>.tsv`. A pull request fails only on problems **beyond** the baseline, so your change must not add new ones, and fixing old ones is welcome but optional. `make fmt` never reformats a file that is baselined as unformatted, so a small change stays a small diff.

When a change fixes old problems, lower the baseline with `LINT_BASELINE=update scripts/lint/<tool>.sh --all` and commit it. Never raise a baseline to let a new problem through. `make lint` and CI count the baseline of the merge base, not the one in your change, and they fail a change that adds an entry or raises a count, even with no problem behind it, so that no change can bank an allowance for a later one: a baseline only goes down. A change that has to raise one, such as an upgrade of a linter that brings new rules, fails its lint jobs until it is on `main`. Lint is not a required check, so a maintainer who has read the new entries can still merge it. `make lint-all` counts the baseline in your working tree. The secrets baseline stays empty: a secret is never accepted.

## Commits and pull requests

- Commit messages are `<type>: <description>`, with a body that says why. Types: `feat`, `fix`, `refactor`, `docs`, `test`, `chore`, `ci`, `perf`.
- Change `main` only through a pull request. Fill in the template, above all **How to test**: the steps and the pages to check.
- Add tests for new behaviour, update the docs, and add a line under `## Unreleased` in [CHANGELOG.md](CHANGELOG.md) for anything a user can see.
- A new log event needs an entry in `events.go`, a test that causes it and a place that writes it; run `make event-docs` to write `docs/EVENTS.md` again.

These checks run on every pull request, whatever its base branch: **Unit tests**, **Race tests**, **Changed tests**, **Browser tests** with its shards, and one **Lint** job per tool, including **Lint (secrets)**. **Unit tests** also fails when the first visit of the UI downloads more than the limit of `make ui-check`.

In a pull request into another branch than `main` the first two are named **Unit tests (stacked)** and **Race tests (stacked)**, so they do not count as the required checks of `main`.

A new base branch starts no checks: the results from the old base stay on the pull request. This also happens when a base branch is merged and deleted, and GitHub moves its pull requests to the base of the merged one. So close and reopen the pull request after such a change, or push to it. Running the jobs again is not enough: that tests the old base once more.

### Make lint required

**Unit tests** and **Race tests** are the only required checks. The **Lint** jobs run the pull request's own `lint.yml` and `scripts/lint/`. They hold no secret, but a pull request can change how it is linted, and only its diff shows that. So review every change to `scripts/lint/`, the linters' configs (`.golangci.yml`, `.shellcheckrc`, `ruff.toml`, `.hadolint.yaml`, `eslint.config.mjs`, `.prettierrc.json`, `.prettierignore`, `.markdownlint-cli2.jsonc`, `.gitleaks.toml`) and `.github/workflows/` with care. To make the lint jobs block a merge:

- **In an organization on GitHub Team or Enterprise Cloud**, add an organization ruleset for this repository's `main` with **Require workflows to pass before merging**, and choose `.github/workflows/lint.yml` of this repository at `main`. GitHub then runs that file as `main` has it on every pull request, and the merge waits until its jobs pass. The lint scripts still come from the pull request, so the review above still matters.
- **In a personal account**, as this repository is now, GitHub has no such rule. Instead, add the lint jobs that you want to block a merge, such as `Lint (go)` and `Lint (secrets)`, to **Require status checks to pass** in a repository ruleset for `main`, with GitHub Actions as their source. A pull request can still change `lint.yml`, so the review keeps the lint checks honest. First give each such job another name for other base branches, as `tests.yml` does for its two required jobs. Otherwise a result for a feature branch counts for `main` once the pull request moves there.

## Secrets

Never commit a token, key, password or credential, not even a test one that looks real. If a secret reaches a commit, treat it as leaked: revoke it first, then ask for the history to be cleaned. A fake key that a test needs on purpose goes in the allowlist of `.gitleaks.toml` as a regular expression that matches that one value exactly, with a comment that says where it is and why it is made up. Never allowlist a whole file: a real key could follow the fake one into it. Better still, make the key when the test runs. **Lint (secrets)** runs `scripts/lint/secrets.sh` with `.gitleaks.toml` on every pull request.

Report a vulnerability privately, as [SECURITY.md](SECURITY.md) describes.
