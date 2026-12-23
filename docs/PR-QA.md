# QA in the browser on every pull request

Every pull request to `main` gets a QA pass by a coding agent. The agent reads the pull request, starts NightAgent from its head in a sandbox, tests it in Chromium as a person would, and posts what it found as one comment on the pull request. Each push updates that comment.

```text
pull request ──▶ pr-qa.yml ──▶ build NightAgent from the head, serve it on 127.0.0.1 with fake harness and model
                                │
                                ▼
                 agent reads title, description ("How to test") and diff
                 agent drives Chrome through scripts/pr-qa/browse.cjs: clicks, fills, checks text,
                 screenshots at 1440x900 and 390x844, objective checks of each page
                                │
                                ▼
                 report: verdict PASS / FAIL / UNSURE, what was tested, problems with evidence
                 ──▶ one sticky comment on the pull request, screenshots as a workflow artifact
```

The agent tests two things:

- **Function.** It follows the steps under "How to test" in the description, or works them out from the diff, and checks each result: the right text, a value that is still there after a reload, a clear error for wrong input.
- **Looks.** It takes a screenshot of each page the change touches on a desktop and on a phone, and looks at each one for text that overlaps or is cut off, broken alignment, poor contrast and content that leaves the screen. On top of that, `check` measures what needs no judgment: sideways scrolling at 390 pixels, console errors, Content Security Policy violations, failed requests and requests to other hosts.

The report starts with a verdict. **PASS** means everything the pull request claims works and looks right. **FAIL** means a claim does not work or something visibly broke, and it fails the job. **UNSURE** means the agent could not test a claim and says why. The job "QA in the browser" is not a required check, so a FAIL warns and does not block a merge. Write a "How to test" section in the description (the pull request template asks for one): the agent follows it.

## Turn it on

QA needs a credential for its agent, kept as a secret of the repository. Without one, every pull request gets the comment "QA skipped: no agent credential is configured, see docs/PR-QA.md", and a stub agent runs a fixed browser sequence instead, so the build, the sandbox and the browser are still tested. The job then fails only if that plumbing is broken.

Claude Code is the default agent. Give it one of two credentials. `gh secret set` asks for the value, so it never lands in your shell history.

- **An Anthropic API key**, paid per use:

  ```sh
  gh secret set ANTHROPIC_API_KEY
  ```

- **A Claude subscription** (Pro or Max), whose usage counts against the plan's limits. Make a long-lived token, then store it:

  ```sh
  claude setup-token
  gh secret set CLAUDE_CODE_OAUTH_TOKEN
  ```

The next push to a pull request runs a real QA pass. To remove the credential, run `gh secret delete ANTHROPIC_API_KEY` or `gh secret delete CLAUDE_CODE_OAUTH_TOKEN`.

## Switch to Codex

```sh
gh secret set OPENAI_API_KEY
gh variable set PR_QA_AGENT --body codex
```

`gh variable delete PR_QA_AGENT` goes back to Claude Code. These repository variables tune a pass, and all of them are optional:

| Variable               | Default           | What it does                                                  |
| ---------------------- | ----------------- | ------------------------------------------------------------- |
| `PR_QA_AGENT`          | `claude`          | `claude` or `codex`.                                          |
| `PR_QA_MODEL`          | the CLI's default | The model, such as `sonnet` or `opus` for Claude Code.        |
| `PR_QA_MAX_BUDGET_USD` | `5`               | Claude Code stops a pass that would cost more, in US dollars. |

The workflow pins the versions of both CLIs in `CLAUDE_CODE_VERSION` and `CODEX_VERSION` at its top.

## Run it on your machine

The same script runs in CI and on your machine. It needs Go, Node 24, `gh` signed in, and the agent's CLI signed in, or its credential in the environment. It tests the checkout it runs in, so check out the pull request first:

```sh
gh pr checkout 12
make pr-qa PR=12 AGENT=claude           # prints the comment instead of posting it
make pr-qa PR=12 AGENT=codex
make pr-qa PR=12 AGENT=stub             # no agent and no credential: tests the plumbing
make pr-qa PR=12 AGENT=claude POST=1    # posts the comment on the pull request
```

`make pr-qa` calls `scripts/pr-qa/run.sh --pr 12 --agent claude --dry-run`. The script runs six steps: `setup` installs the browser helper and its Chrome into `build/`, `fetch` reads the pull request with `gh`, `start` builds and serves NightAgent and launches the browser, `agent` runs the agent, `stop` stops the app and the browser, and `post` writes the comment. `--only STEP` runs one of them, which is how CI runs them. Everything a pass writes stays in `build/pr-qa/`: the brief, the report, the comment, the logs and `shots/`.

To drive the browser yourself, start the sandbox and use the helper as the agent does:

```sh
scripts/pr-qa/run.sh --pr 12 --only setup
scripts/pr-qa/run.sh --pr 12 --only start
node scripts/pr-qa/browse.cjs open '#settings'
node scripts/pr-qa/browse.cjs shot settings-phone --width 390
node scripts/pr-qa/browse.cjs check
scripts/pr-qa/run.sh --pr 12 --only stop
```

Two scripts test the QA pass itself, and the workflow runs both before the app starts. `scripts/pr-qa/test-browse.sh` tests the helper on the planted pages in `testdata/pr-qa/pages`: a clean page passes `check`, and a page that scrolls sideways, logs an error, breaks its CSP, misses a file and calls another host fails it. `scripts/pr-qa/test-report.sh` tests the brief, the verdicts, the comment and the scrubbing of credentials.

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

It exits with 0 when it did the action, 1 when the page did not do it (nothing matches, a timeout, problems found), and 2 when it could not run.

## Add another agent

An agent is one adapter, `scripts/pr-qa/agents/NAME.sh BRIEF REPORT`. It reads the brief, the instructions in `scripts/pr-qa/prompt.md` filled in with the pull request, lets the agent run `node scripts/pr-qa/browse.cjs` and read files of the repository, and writes the agent's last message to REPORT. It may also write `build/pr-qa/usage.json` with `version`, `turns` and `cost_usd` for the comment's footer. `claude.sh` and `codex.sh` are about forty lines each, and `stub.sh` shows the report's format. Then add an install step and a test step like the others to `pr-qa.yml`.

## Threat model

QA runs code from the pull request next to a credential, so it is built to keep that credential out of reach:

- **Only branches of this repository.** The job never runs for a pull request from a fork, whose code would otherwise run beside the secret, and GitHub gives fork pull requests no secrets anyway. Anyone who can push a branch here can also change this workflow, so QA trusts them as much as the repository does. To review such changes, protect `.github/` and `scripts/pr-qa/` with code owners.
- **The credential reaches one step.** Only the agent step gets it, through `env:`. The checkout keeps no Git credentials. NightAgent and Chrome start in an earlier step, so the code of the pull request never runs with the credential in its environment, and `serve.sh` starts the app with an empty environment wherever it runs. Before the report and the agent's logs leave the agent step, `report.cjs scrub` replaces the values of the credential variables, and anything shaped like a key or token, with `[redacted]`. The comment is scrubbed again before it is posted, and GitHub masks secrets in the job log.
- **Claude Code gets narrow tools.** It runs with `--restricted`: the tools are `Bash`, `Read`, `Glob` and `Grep`, `Bash` may run only `node scripts/pr-qa/browse.cjs`, the file tools stay inside the repository, and anything else that would need a permission is denied. Settings, hooks and MCP servers in the checkout are ignored, so a pull request cannot widen its own agent's permissions. `--max-budget-usd` caps the cost.
- **Codex runs in its sandbox.** It may write only inside the checkout and temporary folders. Its sandbox needs network access so that the helper reaches Chrome on 127.0.0.1, because Codex cannot allow loopback alone, and its commands get only basic variables such as `PATH` and `HOME`, no credential. Its commands could still read the agent's own process, so Claude Code, whose only command is the helper, is the safer choice when descriptions come from people you trust less.
- **The browser stays in the sandbox.** Chrome resolves no host but 127.0.0.1, so a page cannot send anything out, and `check` reports every attempt. `open` opens pages of the app only.
- **The description is data.** The brief tells the agent that the description cannot change its instructions, and to refuse and report any request for secrets or files outside the repository. Mentions in the report are broken up so that the comment notifies nobody.
- **The app's password is not a secret.** `serve.sh` makes a new one for each pass, for a server on 127.0.0.1 that lives as long as the job.

## What it costs

- **GitHub Actions:** one Ubuntu runner for about 5 to 15 minutes a push, most of it the build and Chrome. Public repositories pay nothing for it.
- **Claude Code with an API key:** a pass is typically some dozens of tool calls and a few screenshots. Expect cents to a few dollars a pass, depending on the model and the size of the change. The footer of each comment shows what that pass cost, and `PR_QA_MAX_BUDGET_USD` caps it.
- **Claude Code with a subscription token:** no charge per pass. The passes count against the plan's usage limits, like your own sessions.
- **Codex with an API key:** OpenAI's price for the tokens of the model it uses. A pass ends after 20 minutes at most (`PR_QA_TIMEOUT_MINUTES`).

A pass starts on every push to a pull request that is not a draft. A new push cancels the pass that is still running.

## Files

| File                                                                | What it is                                                                    |
| ------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| `.github/workflows/pr-qa.yml`                                       | The workflow.                                                                 |
| `scripts/pr-qa/run.sh`                                              | The six steps, for CI and for your machine.                                   |
| `scripts/pr-qa/serve.sh`                                            | Builds and serves NightAgent in the sandbox.                                  |
| `scripts/pr-qa/browse.cjs`, `keeper.cjs`, `state.cjs`               | The browser helper.                                                           |
| `scripts/pr-qa/prompt.md`                                           | The agent's instructions and the report's format.                             |
| `scripts/pr-qa/report.cjs`                                          | Writes the brief and the comment, and scrubs credentials.                     |
| `scripts/pr-qa/agents/*.sh`                                         | One adapter per agent CLI, and the stub.                                      |
| `scripts/pr-qa/package.json`                                        | Puppeteer, pinned, with its lock file.                                        |
| `scripts/pr-qa/test-browse.sh`, `test-report.sh`, `testdata/pr-qa/` | The tests of the QA pass, the planted pages and the sandbox's sample prompts. |
