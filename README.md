<div align="center">

<img src=".github/assets/banner.svg" alt="NightAgent: add coding-agent prompts before you leave, wake up to finished work and a morning report" width="100%">

<br>
<br>

[![Version](https://img.shields.io/badge/version-0.2.0-f2b84b?style=flat-square&labelColor=161936)](CHANGELOG.md)
[![Go](https://img.shields.io/badge/go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white&labelColor=161936)](go.mod)
![Linux amd64 and arm64](https://img.shields.io/badge/linux-amd64%20%7C%20arm64-9b9fff?style=flat-square&logo=linux&logoColor=white&labelColor=161936)
![Runs fully offline](https://img.shields.io/badge/runtime-fully%20offline-4fd18b?style=flat-square&labelColor=161936)
![Runs Claude Code, Codex, Copilot and Pi](https://img.shields.io/badge/runs-Claude%20Code%20%7C%20Codex%20%7C%20Copilot%20%7C%20Pi-d97757?style=flat-square&labelColor=161936)

**A self-hosted overnight runner for Claude Code, Codex, Copilot, Pi or your own command.**<br>
Drop prompt files in a folder before you leave. NightAgent runs them while you sleep,<br>
waits out usage limits, resumes the same session, and has a report ready by morning.

[Quick start](#quick-start) · [How it works](#how-it-works) · [Writing prompts](#writing-prompts) · [Choosing a harness](#choosing-a-harness) · [Configuration](#configuration) · [Development](#development) · [Docs](#documentation)

</div>

<br>

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/chain-desktop.png" alt="The Prompts page: the chain, with a run at work and its steps, attempts and controls"></td>
    <td width="50%"><img src="docs/screenshots/report-desktop.png" alt="A morning report: execution timeline with a usage-limit wait, decisions, follow-ups and run details"></td>
  </tr>
  <tr>
    <td align="center"><sub><b>The chain</b> · what finished, what runs now and what is next</sub></td>
    <td align="center"><sub><b>Morning report</b> · timeline, decisions and what needs your attention</sub></td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/logs-list-desktop.png" alt="The Activity page: the Problems filter, failed events and the details of a failed step"></td>
    <td><img src="docs/screenshots/logs-chat-desktop.png" alt="The chat of the Activity page: why a step failed, with its lookups and a link to the row it used"></td>
  </tr>
  <tr>
    <td align="center"><sub><b>Activity</b> · from Problems to the failed command in three clicks</sub></td>
    <td align="center"><sub><b>Ask</b> · the Activity inquiry model looks through the log and links what it found</sub></td>
  </tr>
</table>

## Highlights

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>🌙 Add it, then leave</h3>
      Add an upload, a waiting inbox file or a kept history copy to the chain. A sibling <code>&lt;stem&gt;.files</code> folder travels with its prompt. NightAgent copies the exact bytes, so later edits cannot change the work. Inside your working hours a prompt starts by itself as soon as it can run; outside them it waits for them to open.
    </td>
    <td width="50%" valign="top">
      <h3>⛓️ Chains, in order and in parallel</h3>
      Link a step after another one, let several steps follow the same one and run side by side, or join several again. You choose how many prompts run at once.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🔁 Schedules</h3>
      Give a prompt its own timetable: daily, weekly, cron, a fixed interval or a few lines of JavaScript. Edit it in the browser or as plain files, and preview the next five dates before you turn it on.
    </td>
    <td valign="top">
      <h3>📅 One run at a time</h3>
      If a prompt is still running when its next date arrives, that date is skipped. Dates missed during downtime combine into one run, and a restart never repeats a date. Of the chain and the schedules, the one that has waited longest goes first. Every run links back to the schedule that started it.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>⏳ Survives usage limits</h3>
      When the harness hits its usage limit, NightAgent waits, retries every few minutes and resumes the <i>same</i> session, so no work is lost. It also picks up where it left off after its own restart.
    </td>
    <td valign="top">
      <h3>🧾 Reports by morning</h3>
      Your Report generation model summarises each transcript, in chunks when it is long, into a self-contained HTML report with a timeline, decisions, follow-ups, token use, and links to any pull requests it mentions. Reports open inside the app, and so does an answer that is an HTML page.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>📡 Headless, browser-first</h3>
      Watch progress live, edit prompts and settings, pause a run and read reports from any machine on the network. The VM needs no desktop. Optional Basic Auth is built in.
    </td>
    <td valign="top">
      <h3>🔌 Made for air-gapped networks</h3>
      One static Go binary with the UI and fonts embedded: no CDNs, no telemetry. The development zip also carries the full vendored source, Go, Node and an npm cache, so you can test, change and rebuild it with no network.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🖥️ Made for the whole machine</h3>
      Prompts work wherever you point them: no repository to set up, no Git needed. <code>{branch}</code> in a prompt becomes a branch name such as <code>night/{date}/chain-{chain}</code>, for the agent to use if it commits.
    </td>
    <td valign="top">
      <h3>🛡️ Leaves your Claude config alone</h3>
      <code>claude-setup</code> asks Claude to merge NightAgent's settings into your <code>settings.json</code>. It refuses any merge that drops or changes one of your values or adds one nobody asked for, keeps a backup, and has a <code>-dry-run</code>. The installer brings the settings that already work for you to the service and never replaces a unit you edited.
    </td>
  </tr>
  <tr>
    <td valign="top">
      <h3>🧯 Every error on record</h3>
      Each important moment and each error is one JSON record in <code>share/logs</code>, with the run, the step, the cause and what to do next. The files rotate by size and day, known secrets are hidden, and the journal gets the same lines.
    </td>
    <td valign="top">
      <h3>🔎 A log you can query and ask</h3>
      The <b>Activity</b> page puts NightAgent's records and the agents' sessions in one time line, with filters, Follow and downloads. Query it with SQL in the browser, or use Ask with the Activity inquiry model, which looks things up itself and links the rows it found.
    </td>
  </tr>
</table>

## How it works

```mermaid
flowchart TD
    inbox["📥 waiting prompts"] -- "add exact bytes" --> queue["⛓️ the chain"]
    queue -- "start in working hours" --> chains{{"linked steps and joins<br/>run in parallel lanes"}}
    chains --> claude["Claude Code<br/>or another harness"]
    claude -- "usage limit" --> wait["⏳ wait and retry"]
    wait -- "resume the same session" --> claude
    claude -- "final answer" --> model["Report generation model"]
    model --> report["🧾 HTML report"]

    classDef night fill:#161936,stroke:#2b3055,color:#ecedf6
    classDef amber fill:#f2b84b,stroke:#f2b84b,color:#0e1022
    class inbox,chains,wait,model night
    class claude,report amber
```

Everything a run produces lands in the shared folder, so you can read it from Windows or any other machine:

```text
share/
├── inbox/                 you drop prompts here
├── context/               shared reference files, read live by every step
├── scheduled/<name>/      schedules, one folder each
├── history/<run-id>/      the exact prompts that ran, kept 7 days after the run (history.keep_days)
├── results/<run-id>/      the final answers, plus .state/ with logs and run.json
├── responses/<run-id>/    one HTML report per prompt and an index for the night
└── logs/                  NightAgent's own log: one JSON record per moment and error
```

## Quick start

NightAgent ships an offline production zip for a Linux VM (x86-64 or ARM64, systemd), plus a `-dev.zip` with source and offline build tools. Download the built production zip from [release/](release/) (stored with Git LFS), or build both archives on a connected machine with `make toolchains dist`. Copy `nightagent-0.2.0.zip` to the VM, then:

```sh
# 1. Install: a systemd service and a "nightagent" user, files under /opt/nightagent.
#    Copies the Claude connection settings that work for you to that user. To run as yourself, add
#    --user "$USER" and start the commands below at /opt, with no sudo.
unzip nightagent-0.2.0.zip -d nightagent-0.2.0 && cd nightagent-0.2.0
sudo ./install.sh

# 2. Configure the harness command, schedule and LLM models
sudoedit /opt/nightagent/config/nightagent.yaml /opt/nightagent/config/nightagent.env

# 3. Preview the merge of NightAgent's Claude settings into yours; drop -dry-run to apply it
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml claude-setup -dry-run

# 4. Check everything, then start
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml doctor
sudo systemctl start nightagent
```

Open `http://VM_HOST:8080/` from any machine on the network. With no root access, use `./install.sh --no-systemd --prefix /absolute/path` instead. Firewall notes and troubleshooting are in [Operations](docs/OPERATIONS.md). To upgrade an installed 0.1.1, give [Migration](docs/MIGRATION.md) to Claude on the VM.

> [!NOTE]
> The installer reads your Claude settings and never changes them. It copies what Claude needs to connect, and only when the service has no connection of its own. See [Operations](docs/OPERATIONS.md#keep-claude-working-in-a-closed-network). The harness and your vLLM server come from your own network. NightAgent only needs to know how to call them.

### Run it in Docker, with the harness on another machine

NightAgent can also run in a small container (about 25 MB) that has no coding agent of its own. It sends every prompt over SSH to Claude Code or Codex on another machine, streams the session back, and copies the files the agent made into the share:

```sh
echo NIGHTAGENT_SSH_TARGET=agent@build-box > .env   # then put the SSH key and known_hosts in ./ssh
docker compose up -d --build
```

[Docker and SSH](docs/DOCKER.md) covers the remote machine, how files come back, security, and using the SSH wrapper without Docker.

## Writing prompts

A prompt is Markdown. The chain may receive uploaded text, a waiting inbox file, or a kept history copy. Adding copies the exact bytes into `results/.queue`, so a later edit or deletion of the waiting file does not change the prompt in the chain. When a prompt in the chain can run, it runs: inside the working hours, as soon as no other run is at work. See [When a prompt runs](docs/CONFIG.md#when-a-prompt-runs). The working hours can differ by day, such as Sunday to Thursday 18:30 to 07:30 and Friday and Saturday 00:00 to 23:00: choose **Advanced** under Settings › Working hours, see [Different hours on different days](docs/CONFIG.md#different-hours-on-different-days).

Put files for `report.md` in `report.files/` beside it. NightAgent refuses links and special files, checks count and size limits, and carries that one folder through the chain, run archive, history and Put back. The harness receives its archived path as `NIGHTAGENT_FILES_DIR`. Reference material in `share/context/` is read live and offered as `NIGHTAGENT_CONTEXT_DIR` whenever the folder holds a visible entry. See [Prompt files and Context folder](docs/CONFIG.md#prompt-files).

For compatibility, an upgraded configuration without `folders.schedule_by_name` keeps the earlier behavior: runnable inbox files are also added at every start. Fresh example configurations set it to `false`, so inbox files only wait until you add them to the chain. Use the Drafts tab on the Prompts page, or the [chain API](docs/API.md#queue), to add a waiting file; turn `folders.schedule_by_name` off after that workflow is in use.

Prompts can also wait in other shared folders, in S3-compatible storage and in a folder on an SFTP server, with a private key or a password and a pinned host key. Add them in **Settings › Sources**; answers can be copied back to a folder, to S3 or to an answers folder on the SFTP server. A new SFTP source starts read only and writes nothing until you turn that off. See [Prompt sources](docs/SOURCES.md).

Files that run by name use `<step><chain>-<slug>.md`. The number is the step and the letter is the chain:

```text
inbox/
├── 1a-plan.md     chain a, step 1
├── 2a-tests.md    chain a, step 2: starts when 1a is done
└── 1b-docs.md     chain b, step 1: runs alongside chain a
```

Files that don't match, such as `notes.md`, are listed as ignored while running by name is on. A duplicate step in a chain blocks the run, so you notice before night falls. With running by name off, any safe `.md` file may wait in the inbox. The pattern itself is configurable.

Prompts of the chain use explicit links instead of their file names. A new chain has no parent; a next step follows one entry; several next steps can follow the same one and start together when it ends; a join follows two or more entries. The join starts after all parents finish, in a fresh session whose preamble includes their answers. When a step fails, the steps behind it run all the same and are told what failed; a step with **Last run must succeed** (`requires_success: true`) is skipped instead, and a canceled or skipped parent skips what follows in both cases. A prompt can also follow a step that already runs: it starts in a run of its own when that step has ended, and when the step was canceled, or failed while the prompt needs its success, it stays in the chain and says so, with **Retry** for the step and **Run anyway** for the prompt. Steps that made no attempt before the working hours closed go back to the chain and start when the hours open again. Runs saved before this feature still use the file-name chain order exactly as before.

A prompt can start with optional YAML front matter:

```markdown
---
workdir: /srv/my-service
model: opus
timeout: 1h15m
max_retries: 1
---
Review the project and write a short implementation plan.
```

| Field | What it does |
| --- | --- |
| `project` | The ID of a project: the harness works in its folder. A relative `workdir` then means a folder inside the project. |
| `workdir` | The folder the harness works in. |
| `output_dir` | Where new files of this prompt go, an absolute path. Empty means no note for this prompt. |
| `model` | Passed to the harness as `--model`. |
| `timeout` | Time limit per attempt, such as `25m` or `1h15m`. |
| `max_retries` | Retries after an ordinary failure. `0` turns them off. |
| `extra_args` | Extra arguments for this prompt's command. |
| `skip_report` | Skip the automatic report. You can still ask for one later. |
| `requires_success` | `true`: run only if every step it waits for succeeded, else it is skipped. By default a step also runs after a failed one. |

**Runs** is the one place for what has run. **By run** has a row for each run, led by the names of its prompts; a click on the row opens the run, and each step there has its answer, its report and its output log. **By prompt** has a row for each prompt that ran, with a search that filters while you type and stays in the address.

NightAgent keeps an exact copy of every prompt a run took for `history.keep_days`, 7 days by default. Select prompts in **By prompt**, or all of them with **Select all**: **Run again** adds the selected copies to the chain and says when they start. Outside the working hours **Run now** starts only those copies as a separate run and leaves the chain unchanged; **Save as draft** makes waiting files. **Put back as a draft** makes a waiting file that nothing runs until you add it to the chain. See [History](docs/API.md#history) for the API.

<img src="docs/screenshots/history-desktop.png" alt="Runs, By prompt: two exact prompt copies from a completed run, with their status, trigger and retention" width="100%">

<p align="center"><sub><b>Runs › By prompt</b> · inspect exact prompt copies and put selected prompts back in the inbox</sub></p>

### Schedules

To run a prompt again and again, give it a folder in `share/scheduled/` with a `prompt.md` and a `settings.json`, or create it on the **Schedules** page or with `nightagent schedule add`:

```json
{
  "version": 1,
  "name": "Monday review",
  "enabled": true,
  "timezone": "Asia/Jerusalem",
  "schedule": { "type": "weekly", "days": ["Monday"], "at": "09:00" }
}
```

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/schedules-desktop.png" alt="The Schedules page: schedules with their timetable, enabled state and next run"></td>
    <td width="50%"><img src="docs/screenshots/schedule-edit-desktop.png" alt="The schedule editor drawer: schedule name, weekly controls, the next five dates and the prompt text"></td>
  </tr>
  <tr>
    <td align="center"><sub><b>Schedules</b> · see what repeats, when it runs next and whether it is enabled</sub></td>
    <td align="center"><sub><b>Schedule editor</b> · choose a timetable and preview its next five dates</sub></td>
  </tr>
</table>

Schedules are off until you set `recurring.enabled: true`. [Schedules](docs/CONFIG.md#schedules) covers the five kinds of timetable, clock changes and missed dates.

## Choosing a harness

NightAgent runs Claude Code unless you tell it otherwise. The `harness` section is the command it runs, so you control both the tool and its flags. `extra_args` is empty until you fill it in:

```yaml
harness:
  command: [claude, -p, --output-format, stream-json, --verbose, --append-system-prompt, '{night_note}', '{extra_args}', --, '{prompt}']
  extra_args: [--dangerously-skip-permissions]   # added to every run; lets it work without asking
```

To switch to Codex, Copilot or Pi, open Settings and pick it under **Fill in a harness**, or copy its recipe from [Configuration](docs/CONFIG.md#choose-a-harness). Usage-limit waits, session resume and reports work with all four. Any other command that takes a prompt and prints an answer works too. `nightagent doctor` prints the exact command before you trust it with a night.

> [!WARNING]
> Flags that skip permission checks let the harness run anything the service account can. Use them on a VM where that is acceptable.

## Configuration

One YAML file holds every path, time, limit, pattern, command and template. Any key can be overridden with `NIGHTAGENT_<SECTION>_<KEY>`, for example `NIGHTAGENT_SERVER_PORT=9080`. The Settings page edits the same file and shows which values come from the environment. **LLM models** manages the connections for Report generation, Activity inquiry and the two assistants.

```yaml
schedule:
  timezone: UTC
  days: [Sunday, Monday, Tuesday, Wednesday, Thursday]
  start: '17:00'        # working hours open: prompts of the chain start by themselves
  stop_after: '07:30'   # they close: nothing new begins after this; the next day when earlier than start (+1 in Settings)
  # windows: [Sun-Thu 18:30-07:30, Fri-Sat 00:00-23:00]   # different hours on different days, in place of the three above
chains:
  max_parallel_chains: 2   # prompts that run at once
  branch_pattern: 'night/{date}/chain-{chain}'   # what {branch} becomes in a prompt
report:
  url: http://vllm.internal:8000/v1
  model: your-model
server:
  port: 8080
  username: ''          # set both to require Basic Auth
  password: ''
```

The commented [nightagent.example.yaml](nightagent.example.yaml) lists every option, and [Configuration](docs/CONFIG.md) explains them.

### Connect a Claude session

NightAgent is an MCP server, so a Claude Code session on your own computer can ask what happened last night, wait for a step and queue prompts. Switch it on and make a token under **Settings › Connect an AI**, then:

```sh
claude mcp add --transport http nightagent https://night.example.com/mcp --header "Authorization: Bearer YOUR_TOKEN"
```

It has five tools, and every change is shown as a plan before it is done. NightAgent can also call an address or run a command when a step or run ends. See [Connect an AI session](docs/MCP.md).

### Commands

| Command | What it does |
| --- | --- |
| `serve` | Runs the scheduler, web UI and HTTP API. |
| `run-now` | Starts a run now, through the running service if there is one. |
| `validate` | Checks the configuration, every prompt in the inbox and every schedule. |
| `doctor` | Tests executables, folders and the log folder, templates, timezone, schedules and the Report generation model connection. |
| `diagnostics` | Prints a JSON health summary with no secrets or prompt text. |
| `schedule` | Lists, adds, enables and disables [schedules](docs/CONFIG.md#the-schedule-command). |
| `claude-setup` | Merges NightAgent's Claude settings into yours. Try `-dry-run` first. |
| `claude-import` | Copies missing Claude settings and variables from another account. The installer runs it. |
| `mcp` | Connects an MCP client that starts local commands to a NightAgent elsewhere, see [Connect an AI session](docs/MCP.md#a-client-that-starts-a-command). |
| `version` | Prints the version. |

Run any of them as `nightagent -config PATH COMMAND`. Add `-environment PATH` before the command to use the variables in `nightagent.env`.

## Development

[![Unit tests](https://github.com/MatanelGordon/nightagent/actions/workflows/tests.yml/badge.svg?branch=main)](https://github.com/MatanelGordon/nightagent/actions/workflows/tests.yml)
[![Lint](https://github.com/MatanelGordon/nightagent/actions/workflows/lint.yml/badge.svg?branch=main)](https://github.com/MatanelGordon/nightagent/actions/workflows/lint.yml)

Every pull request to `main` runs the unit tests, the browser tests and a linter per language. `make lint` checks your changes, `make fmt` fixes formatting, and [CONTRIBUTING.md](CONTRIBUTING.md) explains the setup, the checks and how to open a pull request.

You need Go 1.26 or later and Node 24; releases are built with Go 1.26.12 and Node 24.24 (the 0.2.0 zip in `release/` was built with Go 1.26.11). Install the locked UI dependencies once with `npm --prefix web ci`. Go dependencies are vendored and `GOPROXY` is off; npm uses the cache you configure, and the development zip ships the cache needed for an offline install.

```sh
npm --prefix web ci # install the locked UI dependencies
make ui             # build the Svelte UI into web/dist
make ui-test        # run the UI unit tests with coverage
make ui-check       # rebuild, type-check, and enforce the size limit of the first visit
make build          # rebuild the UI, then embed it in build/nightagent for this machine
make test           # unit and integration tests against a fake Claude and a fake vLLM
make chromium       # install the pinned Playwright and Chromium for the browser tests (needs network)
make e2e            # browser run with desktop and phone screenshots (Node 24)
make toolchains     # download the Go toolchains and Node for the zip (needs network)
make dist           # production and -dev zips with Linux amd64 and arm64 binaries
make offline-check  # verify both zips and run the packaged smoke test (Linux)
make docker-e2e     # the Docker image and SSH wrapper against a throwaway SSH server (needs Docker)
```

Vite writes only `web/dist`; Go embeds that directory when it compiles, so a UI change reaches the program only after `make build` (or `make ui` followed by a Go build). `npm --prefix web run check` is the direct type-check command used by `make ui-check`. In the development zip, `test.sh` and `rebuild.sh` run `npm ci --offline` against the shipped npm cache before checking or building the UI.

Every pull request to `main` runs `make test`, the log tests with the race detector, and `make e2e` in five parallel browser jobs on GitHub. Run `make docker-e2e` yourself; the Docker and SSH-wrapper check is not part of pull-request CI.

`make test-only TESTS="TestNight TestEventLog"` runs Go tests whose names begin with those words, and `make test-race` does the same with the race detector. `make test` runs top-level tests in separate processes, one per CPU by default; `JOBS=1` runs them serially, and `make test-changed` runs up to 60 tests reached from declarations changed since `origin/main`, 5 times with the race detector. A new log event needs an entry in `events.go`, a test that causes it, and a place in the code that writes it; `make event-docs` then writes [EVENTS.md](docs/EVENTS.md) again, and `make test` fails until all four agree.

`make e2e` runs every browser test of `scripts/e2e-shards.cjs` with the Playwright and Chromium of `make chromium`; `NIGHTAGENT_PLAYWRIGHT` and `NIGHTAGENT_CHROMIUM` name others. The browser parts of the Activity page, `scripts/e2e-logs-*.cjs`, run several at a time; `make e2e-logs PART=night` runs one, here the whole night against the real service. `make e2e-sources` runs the browser test of the prompt sources; set `NIGHTAGENT_SOURCES_SHOTS` to a folder to have it save pictures of the pages at 1280 and 390 pixels.

<details>
<summary><b>Project layout</b></summary>

<br>

| Path | What lives there |
| --- | --- |
| `main.go` | Command line and commands |
| `engine.go`, `engine_*.go` | Run state and recovery; starting runs (`engine_start.go`), dispatch and step changes (`engine_dispatch.go`), pause, retry and cancel (`engine_control.go`) |
| `runner.go`, `runner_*.go` | The harness process and usage limits; attempts (`runner_attempt.go`), their end and retries (`runner_complete.go`) |
| `output_note.go`, `output_note_api.go`, `output_check.go`, `output_own.go`, `output_record.go`, `output_count.go`, `output_line.go` | The output folder (`harness.output_dir`, or `output_dir` of a prompt): the note that names it (`harness.output_note`) and its rules, with the API that edits the note (`/api/output-note`); the folder of its own for each prompt, the count of its files, and the line in the answer and the report; the checks at the start, at a save and before a session |
| `harness.go`, `harnessoutput.go` | The harness command, presets and reading its output |
| `prompts.go` | Prompt names and front matter |
| `source*.go`, `s3*.go`, `server_sources*.go` | Prompt sources: settings, shared folders and S3 storage, collecting at a start, claims, copies of answers, and the API |
| `recurring*.go` | Schedules: definitions, dates, scripts, files, state, dispatch and API |
| `projects*.go`, `server_projects.go`, `events_projects.go` | Projects: the named folders in `results/.projects/projects.json` and their API |
| `report.go`, `report_*.go` | Summaries and HTML reports; making a report (`report_make.go`), calls to the vLLM server (`report_model.go`) |
| `events.go`, `eventslogs.go` | Every log event: name, level, meaning, fields and hints; and the `session.*` rows that the Activity page makes from sessions |
| `eventlog_*.go`, `scrub.go` | The log: records, files, rotation, removal, repeats, the journal, and hiding secrets |
| `steplog.go` | Step output with the time of each line, its limit and its removal |
| `service.go` | `serve` and `run-now`: start and stop in order, with their records |
| `logsapi.go`, `logsread*.go`, `logsdigest*.go`, `logsdownload*.go`, `logschat*.go` | The server side of the Activity page: `/api/logs`, reading a range of records and sessions, the short form of a session line, downloads and the ZIP, and one call of the chat |
| `server.go`, `webassets.go` | HTTP API, live events and the embedded UI |
| `config.go` | Defaults, YAML and environment overrides |
| `pages.go` | Reports, Claude's HTML pages, raw output and the status poll |
| `claudesetup.go`, `settingsmerge.go` | `claude-setup` |
| `claudeimport.go`, `claudesources.go` | `claude-import` and the Claude settings check in `doctor` |
| `web/` | The Svelte 5 and Tailwind CSS v4 UI. Vite builds `web/src/` into `web/dist/`, which Go embeds in the binary |
| `web/vendor/sqljs-1.17.0/` | The still-vendored SQLite source and WebAssembly for the Logs worker. Monaco 0.58.0 is a locked npm dependency; their licences are in `LICENSES/` |
| `templates/` | Night note, continue prompt, Claude settings, summary prompts, report template the instructions of the chat (`logs-chat.txt`) and of the Settings assistant (`settings_assistant.txt`) |
| `themes/` | The [themes](docs/THEMES.md) of the pages, one CSS file each |
| `scripts/` | Release, toolchain and browser-test scripts |
| `testdata/` | Fake Claude, fake vLLM, recorded harness output, the offline smoke test, and the night that the tests of the Activity page read (`testdata/logs`, see `make-night.py` there) |
| `remote/` | `nightagent-ssh`, which runs the harness on another machine, and its Docker end-to-end test |
| `Dockerfile`, `docker/`, `docker-compose.yml` | The Docker image, its default configuration and a Compose example |
| `vendor/` | Vendored Go dependencies |

</details>

## Documentation

| Guide | What's inside |
| --- | --- |
| [Configuration](docs/CONFIG.md) | Every option, prompt front matter, commands and templates |
| [Themes](docs/THEMES.md) | Switch the look of the pages, change a theme or make your own |
| [Prompt sources](docs/SOURCES.md) | Prompts from shared folders, copies of answers, and keeping your sources when the VM is rebuilt |
| [S3 sources](docs/SOURCES-S3.md) | Prompts from a bucket: settings, permissions, claims and lifecycle rules |
| [Operations](docs/OPERATIONS.md) | Install, upgrade, Claude settings and troubleshooting on an offline RHEL VM |
| [Logs](docs/LOGS.md) | The Activity page, SQL and the chat, where the log files are, how to find last night's errors, and what is hidden |
| [Events](docs/EVENTS.md) | Every event of the log, with its fields and what to do |
| [Migration](docs/MIGRATION.md) | A guide for an AI model that moves an installed 0.1.1 to this release |
| [Docker and SSH](docs/DOCKER.md) | The Docker image, running the harness on another machine over SSH, and how files come back |
| [Connect an AI session](docs/MCP.md) | The MCP server: tokens, tools, being told of events, hooks and security |
| [HTTP API](docs/API.md) | The endpoints behind the web UI |
| [Decisions](docs/DECISIONS.md) | Why NightAgent works the way it does |
| [Changelog](CHANGELOG.md) | What changed in each release |

<br>

<div align="center">
<sub>Space Grotesk, Inter and JetBrains Mono are bundled under the SIL Open Font License. Third-party licenses are in <a href="LICENSES">LICENSES</a>.</sub>
<br>
<sub>Made for long nights and short mornings. 🌙</sub>
</div>
