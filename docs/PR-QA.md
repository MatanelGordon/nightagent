# QA in the browser on every pull request

Every pull request to `main` gets a QA pass by a coding agent. The agent reads the pull request, starts NightAgent from its head in a sandbox, tests it in Chromium as a person would, and posts what it found as one comment on the pull request. Each push updates that comment.

```text
pull request ──▶ pr-qa.yml, the pull request's own code, no credential
                 test the QA scripts, build NightAgent, self-test the plumbing with the stub agent
                                │  the built app, as an artifact
                                ▼
                 pr-qa-report.yml, always main's code, with the agent's credential
                 run the app in a container: no credential, no internet, fake harness and model
                 agent reads title, description ("How to test") and diff
                 agent drives Chrome through main's scripts/pr-qa/browse.cjs: clicks, fills, checks text,
                 screenshots at 1440x900 and 390x844, objective checks of each page
                                │
                                ▼
                 report: verdict PASS / FAIL / UNSURE, what was tested, problems with evidence
                 ──▶ one sticky comment, the commit status "QA in the browser", screenshots as an artifact
```

The agent tests two things:

- **Function.** It follows the steps under "How to test" in the description, or works them out from the diff, and checks each result: the right text, a value that is still there after a reload, a clear error for wrong input.
- **Looks.** It takes a screenshot of each page the change touches on a desktop and on a phone, and looks at each one for text that overlaps or is cut off, broken alignment, poor contrast and content that leaves the screen. On top of that, `check` measures what needs no judgment: sideways scrolling at 390 pixels, console errors, Content Security Policy violations, failed requests and requests to other hosts.

The report starts with a verdict. **PASS** means everything the pull request claims works and looks right. **FAIL** means a claim does not work or something visibly broke: it turns the job and the commit status **QA in the browser** red. **UNSURE** means the agent could not test a claim and says why. QA is not a required check, so a FAIL warns and does not block a merge. Write a "How to test" section in the description (the pull request template asks for one): the agent follows it.

## Turn it on

QA needs a credential for its agent. Keep it in the `pr-qa` environment, limited to the `main` branch, and never as a repository secret: a pull request can change its own workflows, and any of them could read a repository secret. An environment that serves `main` alone is out of their reach, and only `pr-qa-report.yml`, which runs from `main`, uses it.

1. Create the environment and limit it to `main`. In the repository's **Settings → Environments → New environment**, name it `pr-qa`, and under **Deployment branches and tags** choose **Selected branches and tags** and add the branch `main`, and nothing else. **Protected branches only** is not enough: it admits every protected branch, and every branch while none is protected, so QA refuses it. Or with `gh` (replace `OWNER/NAME`):

   ```sh
   gh api --method PUT repos/OWNER/NAME/environments/pr-qa --input - <<'EOF'
   {"deployment_branch_policy": {"protected_branches": false, "custom_branch_policies": true}}
   EOF
   gh api --method POST repos/OWNER/NAME/environments/pr-qa/deployment-branch-policies -f name=main -f type=branch
   ```

2. Give Claude Code, the default agent, one of two credentials. `gh secret set` asks for the value, so it never lands in your shell history.
   - **An Anthropic API key**, paid per use:

     ```sh
     gh secret set ANTHROPIC_API_KEY --env pr-qa
     ```

   - **A Claude subscription** (Pro or Max), whose usage counts against the plan's limits. Make a long-lived token, then store it:

     ```sh
     claude setup-token
     gh secret set CLAUDE_CODE_OAUTH_TOKEN --env pr-qa
     ```

The next push to a pull request runs a real QA pass. To remove the credential, run `gh secret delete ANTHROPIC_API_KEY --env pr-qa` or `gh secret delete CLAUDE_CODE_OAUTH_TOKEN --env pr-qa`.

Until then, every pull request gets the comment "QA skipped: no agent credential is configured", and the stub agent runs a fixed browser sequence instead, so the build, the sandbox and the browser are still tested. If the environment holds a credential but serves more than `main`, no agent runs, the comment says "QA skipped: the pr-qa environment … must serve the main branch only", and the job fails until the environment is limited. A broken stub run fails the job too.

The pull request that adds QA cannot get a pass of its own, because GitHub runs `pr-qa-report.yml` only once it is on `main`. It gets no QA comment either, because only `pr-qa-report.yml` may comment: the self-test's result is the job **Build and self-test**, whose log prints the comment it would make.

## Codex runs on your machine only

CI never gives Codex a credential. Every command that Codex runs is a shell with the same user as the Codex CLI, and such a shell can read the CLI's environment, its API key included, from `/proc/PID/environ`, then send it off the runner, because Codex's sandbox needs network access to reach Chrome. A description written to mislead Codex would be enough. If the variable `PR_QA_AGENT` asks for `codex`, `pr-qa-report.yml` runs the stub instead and the comment says why. What would lift this: Codex's commands in a PID namespace of their own, as Claude Code's are, and network access only to the model's API and the app.

On your own machine Codex uses your own login, and the same adapter tests a pull request: `make pr-qa PR=12 AGENT=codex` (see [Run it on your machine](#run-it-on-your-machine)), so the QA pass is not tied to one agent.

These repository variables tune a pass in CI, and all of them are optional:

| Variable               | Default           | What it does                                                            |
| ---------------------- | ----------------- | ----------------------------------------------------------------------- |
| `PR_QA_AGENT`          | `claude`          | `claude`. `codex` runs the stub in CI, and the comment says why.        |
| `PR_QA_MODEL`          | the CLI's default | The model, such as `sonnet` or `opus` for Claude Code.                  |
| `PR_QA_MAX_BUDGET_USD` | `5`               | Claude Code stops a pass that would cost more, in US dollars, per pass. |

`scripts/pr-qa/agent-cli/package.json` pins the version of Claude Code, and its lock file holds the registry address and the sha512 hash of every package. Both workflows install it from there with `npm ci --ignore-scripts`, before any credential is in the job, so `pr-qa.yml` tests the adapter with the very CLI that `pr-qa-report.yml` hands the credential to, and Dependabot proposes its updates. Claude Code's only install script copies the native binary of the platform's package over a stub, so the scripts stay off and the adapter runs that binary from `node_modules/@anthropic-ai/claude-code-<platform>/claude` itself. `scripts/pr-qa/serve.sh` pins the container image by digest, which Dependabot does not update, so update it by hand after a pass on a pull request.

## Run it on your machine

The same script runs in CI and on your machine. It needs Go, Node 24, `gh` signed in, and the agent's CLI signed in, or its credential in the environment. It tests the checkout it runs in, so check out the pull request first:

```sh
gh pr checkout 12
make pr-qa PR=12 AGENT=claude           # prints the comment instead of posting it
make pr-qa PR=12 AGENT=codex
make pr-qa PR=12 AGENT=stub             # no agent and no credential: tests the plumbing
make pr-qa PR=12 AGENT=claude POST=1    # posts the comment on the pull request
```

`make pr-qa` calls `scripts/pr-qa/run.sh --pr 12 --agent claude --dry-run`. The script runs seven steps: `setup` installs the browser helper and its Chrome into `build/`, `fetch` reads the pull request with `gh`, `build` builds NightAgent and the fakes into `build/pr-qa/app/`, `start` serves that app and launches the browser, `agent` runs the agent, `stop` stops the app and the browser, and `post` writes the comment. `--only STEP` runs one of them, which is how CI runs them. Everything a pass writes stays in `build/pr-qa/`: the brief, the report, the comment, the logs and `shots/`.

On your machine the app runs on 127.0.0.1 with an empty environment. `PR_QA_SANDBOX=docker` runs it in containers as CI does, which needs Docker.

To drive the browser yourself, start the sandbox and use the helper as the agent does:

```sh
scripts/pr-qa/run.sh --pr 12 --only setup
scripts/pr-qa/run.sh --pr 12 --only build
scripts/pr-qa/run.sh --pr 12 --only start
node scripts/pr-qa/browse.cjs open '#settings'
node scripts/pr-qa/browse.cjs shot settings-phone --width 390
node scripts/pr-qa/browse.cjs check
scripts/pr-qa/run.sh --pr 12 --only stop
```

Four scripts test the QA pass itself, and `pr-qa.yml` runs them from the pull request's head, so they test its changes to the QA scripts. `scripts/pr-qa/test-browse.sh` tests the helper on the planted pages in `testdata/pr-qa/pages`: a clean page passes `check`, a page that scrolls sideways, logs an error, breaks its CSP, misses a file and calls another host fails it, a page that fetches from an IP literal and opens a WebSocket to one reaches nothing, and an argument that holds a credential, or 12 characters of one, is refused. `scripts/pr-qa/test-report.sh` tests the brief, the verdicts, the comment and the scrubbing of credentials. `scripts/pr-qa/test-agent.sh` runs the Claude adapter with the pinned Claude Code, made-up credentials and a fake Anthropic API on 127.0.0.1 (`testdata/pr-qa/agent`), so it needs no credential: a probe in the helper's place finds neither credential in its environment or in `/proc`, a command that is not the helper is denied, pieces of a credential in the helper's arguments arrive empty or are refused, and hostile project instructions in the pull request's files (a `CLAUDE.md` that imports `AGENTS.md`, `CLAUDE.local.md` and `.claude/`) reach the model in no request, while Claude Code without the adapter sends them. `scripts/pr-qa/test-workflows.sh` reads the two workflows: `pr-qa.yml` hands no token or secret to the pull request's code and may only read the contents, `pr-qa-report.yml` gives Codex no credential, and its step that keeps the files as data, run on planted files, leaves no instructions, settings or links for an agent.

## The browser helper

`scripts/pr-qa/browse.cjs` is the agent's only way to the app. Each call is one action, and one Chrome stays open between the calls: `start` leaves a small process, `keeper.cjs`, that holds the browser, logs in to the app and records what the pages report.

| Command                     | What it does                                                                                                                      |
| --------------------------- | --------------------------------------------------------------------------------------------------------------------------------- |
| `start`, `stop`             | Launches and closes Chrome.                                                                                                       |
| `open [path]`               | Opens a page of the app, such as `#settings`. It refuses other hosts.                                                             |
| `click <selector-or-text>`  | Clicks a CSS selector, else an accessible name, else a text.                                                                      |
| `type <field> <text>`       | Fills a field, found like `click`. A label works.                                                                                 |
| `press <key>`               | Presses a key, such as `Enter` or `Escape`.                                                                                       |
| `text [selector]`           | Prints the visible text of the page or of one element.                                                                            |
| `wait <text> [--timeout S]` | Waits until the text shows.                                                                                                       |
| `shot <name> [--width N]`   | Saves a full-page screenshot in `build/pr-qa/shots/`, 1440x900 or 390x844.                                                        |
| `console`                   | All console errors and CSP violations since `start`.                                                                              |
| `check`                     | Sideways scrolling at 390 px, console errors, CSP violations, failed requests and requests to other hosts, since the last `open`. |

It exits with 0 when it did the action, 1 when the page did not do it (nothing matches, a timeout, problems found), and 2 when it could not run, which includes an argument that holds a credential or 12 characters of one.

## Add another agent

An agent is one adapter, `scripts/pr-qa/agents/NAME.sh BRIEF REPORT`. It reads the brief, the instructions in `scripts/pr-qa/prompt.md` filled in with the pull request. It runs the agent in `PR_QA_SOURCE`, the pull request's files, lets it run the helper by the full path that the brief gives and write in `build/pr-qa`, and writes the agent's last message to REPORT. It may also write `build/pr-qa/usage.json` with `version`, `turns` and `cost_usd` for the comment's footer. `claude.sh` and `codex.sh` are under a hundred lines each, and `stub.sh` shows the report's format. An adapter runs on your machine at once. Before it runs in CI, its commands must be unable to reach its credential, in their environment or in `/proc` (see [Codex runs on your machine only](#codex-runs-on-your-machine-only)), with a test like `scripts/pr-qa/test-agent.sh`. Then pin its CLI with a lock file in `scripts/pr-qa/agent-cli` (or a folder like it, which Dependabot watches), install it with `npm ci --ignore-scripts` as Claude Code's step does, and add a test step like Claude Code's to `pr-qa-report.yml`, with the credential from the `pr-qa` environment.

## Threat model

QA runs code from the pull request on the same runner as an agent with a credential. The rule that keeps the credential safe: **it reaches only code that is already on `main`.**

- **Forks are skipped, and so are drafts.** Neither workflow runs a pass for a pull request from a fork. A draft gets its pass when it is marked ready. Dependabot's pull requests get none, because GitHub gives their runs no secrets.
- **Two workflows, one credential.** A `pull_request` workflow comes from the pull request itself, so a pull request could rewrite it to print any secret it can reach. That is why `pr-qa.yml` holds no credential at all, and its token may only read the contents: it hands no token to the pull request's code, reads the pull request from the event that started it, and writes no comment or status. It runs the pull request's code (its tests, its build, the self-test) and hands the built app on as an artifact. `pr-qa-report.yml` starts on `workflow_run`, which GitHub always runs from `main`. Its checkout is `main`, so `run.sh`, `serve.sh`, `browse.cjs`, `keeper.cjs`, `report.cjs` and the adapters are all `main`'s. The Claude adapter allows only `main`'s copy of `browse.cjs`, by its full path.
- **The credential reaches only `main`'s scripts.** It is a secret of the `pr-qa` environment, which serves `main` alone. A pull request that adds `environment: pr-qa` to its own workflow is refused, because GitHub checks the environment's branches against the pull request's merge ref. `pr-qa-report.yml` reads the environment's branch policy before each pass and runs no agent while the environment serves other branches: anything but one custom policy for the branch `main` counts as that. Within the job, only the agent step gets the credential, through `env:`. No checkout keeps Git credentials.
- **The app under test runs from the head, with no secret.** `pr-qa-report.yml` runs the pull request's programs only in two containers, started before the agent step. They run as an unprivileged user, with no capabilities and a read-only system, on a Docker network that has no way out to the internet, and they see only their temporary folder and the programs. They cannot read the runner's processes, its files or the agent's environment, and they could not send anything anywhere if they did. The artifact is checked first: it must hold the three programs and no links.
- **The pull request's files are only read.** `pr-qa-report.yml` checks out the head into `build/pr-qa/source` for the agent to read. Before the agent starts, the step removes from that copy, at any depth, the `.git` folders, every `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md` and `.mcp.json`, everything whose name starts with `.claude` or `.codex`, and every symbolic link, and nothing runs from it. Instructions in those files would outrank the brief, which treats the description as data.
- **Claude Code gets narrow tools.** It runs with `--restricted`. It ignores the settings, hooks and MCP servers of the machine and of the pull request, and its file tools stay inside the pull request's files and `build/pr-qa`. The adapter also sets `CLAUDE_CODE_DISABLE_CLAUDE_MDS=1`, so Claude Code loads no `CLAUDE.md`, `CLAUDE.local.md`, `.claude/rules` or file that they import, from the pull request or the machine, even when one is left in the folder. Its tools are `Bash`, `Read`, `Glob` and `Grep`, and `Bash` may run only the helper. Anything else that would need a permission is denied, and `--max-budget-usd` caps the cost.
- **No command that Claude Code runs sees its credential.** The adapter sets `CLAUDE_CODE_SUBPROCESS_ENV_SCRUB=1`: Claude Code keeps the credential for its own requests and strips it from the environment of every command it runs, the helper among them. On Linux those commands also run in a PID namespace of their own, so they cannot read the credential from `/proc/PID/environ` of Claude Code or of the step's other processes either. That isolation needs bubblewrap (`bwrap`) and `socat`: both QA workflows install them, and on a Linux machine of your own install the `bubblewrap` and `socat` packages before a run. Without them Claude Code refuses to start or to run a command, so the pass never runs unprotected.
- **Codex never runs in CI.** Codex writes only in the pull request's files, `build/pr-qa` and temporary folders, and its commands get only basic variables such as `PATH` and `HOME`. But its sandbox needs network access so that the helper reaches Chrome, because Codex cannot allow loopback alone, and its commands can run anything and read the CLI's `/proc/PID/environ`, so a description written to mislead it could send its key away. That is why `pr-qa-report.yml` gives Codex no credential and runs the stub when Codex is asked for.
- **Nothing a credential could ride on leaves the job.** As a second layer behind the scrub, the helper refuses arguments that hold a credential of its environment, anything shaped like one, or any 12 characters in a row of one, so no key, whole or in part, can be typed into the app or a screenshot's name. It cannot see a key that an agent encoded first. Before the report and the agent's logs leave the agent step, `report.cjs scrub` replaces the values of the credential variables, and anything shaped like a key or token, with `[redacted]`. The comment is scrubbed again before it is posted, and GitHub masks secrets in the job log.
- **The browser cannot reach other hosts.** Chrome sends every request to a proxy that is not there (127.0.0.1, port 9), except requests to the app's own host and 127.0.0.1, so other hosts are unreachable, by name or by IP literal, over HTTP or WebSocket. Chrome's own exceptions for loopback and link-local addresses, such as a cloud's metadata service, are turned off, WebRTC may not send UDP around the proxy, and as a second layer the names of other hosts do not resolve. `open` opens pages of the app only, and `check` reports every request to another host and every WebSocket.
- **The description is data.** The brief tells the agent that the description cannot change its instructions, and to refuse and report any request for secrets or files outside the pull request. Mentions in the report are broken up so that the comment notifies nobody.
- **The app's password is not a secret.** `serve.sh` makes a new one for each pass, for a sandboxed server that lives as long as the job.

What remains: anyone who can push a branch here can change `pr-qa.yml` and what it builds, but not `pr-qa-report.yml`, the scripts it runs or the environment's secrets, until a pull request is merged into `main`. Review changes to `.github/` and `scripts/pr-qa/` with care, for example with code owners.

## What it costs

A pass starts on every push to a pull request that is not a draft, and a new push cancels the pass that is still running. Every cost below is **per pass**, so a pull request with five pushes can cost five passes.

- **GitHub Actions:** two Ubuntu runs a push, about 5 to 15 minutes together, most of it the build and Chrome. Public repositories pay nothing for them.
- **Claude Code with an API key:** a pass is typically some dozens of tool calls and a few screenshots: cents to a few dollars, depending on the model and the size of the change. Claude Code stops a pass at 5 US dollars. To lower that cap, set the repository variable, for example `gh variable set PR_QA_MAX_BUDGET_USD --body 1`. The footer of each comment shows what its pass cost.
- **Claude Code with a subscription token:** no charge per pass. The passes count against the plan's usage limits, like your own sessions.
- **Codex on your machine:** what your own plan or key pays for the tokens of the model it uses. Codex has no cost cap. Like any agent, it stops after 20 minutes at most (`PR_QA_TIMEOUT_MINUTES`).

## Files

| File                                                  | What it is                                                                                                                   |
| ----------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `.github/workflows/pr-qa.yml`                         | The first half: tests, build and self-test from the head, with no credential.                                                |
| `.github/workflows/pr-qa-report.yml`                  | The second half, from `main`: the agent's pass, the comment and the status.                                                  |
| `scripts/pr-qa/run.sh`                                | The steps, for CI and for your machine.                                                                                      |
| `scripts/pr-qa/serve.sh`                              | Builds NightAgent, and serves it on this machine or in containers.                                                           |
| `scripts/pr-qa/browse.cjs`, `keeper.cjs`, `state.cjs` | The browser helper.                                                                                                          |
| `scripts/pr-qa/prompt.md`                             | The agent's instructions and the report's format.                                                                            |
| `scripts/pr-qa/report.cjs`, `secrets.cjs`             | Writes the brief and the comment, and keeps credentials out of them.                                                         |
| `scripts/pr-qa/agents/*.sh`                           | One adapter per agent CLI, and the stub.                                                                                     |
| `scripts/pr-qa/package.json`                          | Puppeteer, pinned, with its lock file.                                                                                       |
| `scripts/pr-qa/agent-cli/package.json`                | Claude Code, pinned, with its lock file.                                                                                     |
| `scripts/pr-qa/test-*.sh`, `testdata/pr-qa/`          | The tests of the QA pass, the planted pages, the sandbox's sample prompts, and the fake API and probe of the adapter's test. |
