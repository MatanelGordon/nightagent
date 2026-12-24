# NightAgent

NightAgent is a headless service for running coding-agent prompt files overnight. It runs Claude Code by default, and [Codex, Copilot, Pi or your own command](CONFIG.md#choose-a-harness) if you prefer. Put Markdown files in a shared inbox, then check progress and read reports from a browser on another machine. The web UI, scripts, and fonts ship in the release and load from the VM.

## Install on the Linux VM

```sh
unzip nightagent-0.2.0.zip
sudo ./install.sh
sudoedit /opt/nightagent/config/nightagent.yaml /opt/nightagent/config/nightagent.env
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml claude-setup -dry-run
sudo -u nightagent -H env PATH=/usr/local/bin:/usr/bin:/bin /opt/nightagent/bin/nightagent -environment /opt/nightagent/config/nightagent.env -config /opt/nightagent/config/nightagent.yaml doctor
sudo systemctl start nightagent
```

From Windows or another workstation, open `http://VM_HOST:8080/` or substitute the configured port and base path. The VM needs no desktop. If `unzip` is unavailable, extract the zip on Windows and transfer the complete directory.

If you run Claude Code, the installer copies the settings and variables that already work for you to the `nightagent` account. Check them with `doctor`, or install with `--user ACCOUNT` to run the service as an account whose Claude works. For another harness, set up its provider and credentials for that account. Check the provider's limit messages against `budget.patterns`. Set `VLLM_URL`, `VLLM_MODEL`, and optionally `VLLM_TOKEN` in `nightagent.env`. Add prompts to `/opt/nightagent/config/share/inbox` or use the Prompts page. NightAgent records its work and every error in `/opt/nightagent/config/share/logs`, and the **Logs** page of the app lets you filter, query and ask about it, see [Logs](LOGS.md). For prompts that repeat on their own timetable, see [Recurring prompts](CONFIG.md#recurring-prompts).

The installer never changes your own `settings.json`, and never replaces a value the service account already has. See [Operations](OPERATIONS.md#keep-claude-working-in-a-closed-network). `claude-setup` asks Claude to merge NightAgent's wanted settings into yours and writes the result only if every existing value survived and nothing unexpected was added. Run it without `-dry-run` to apply. See [Operations](OPERATIONS.md#merge-nightagents-claude-settings).

## Inside the zip

Static Linux x86-64 and ARM64 binaries, the Node 24 program for both, service and standalone installers, complete vendored Go source and embedded UI, which carries SQLite and the Monaco editor for the Logs page, templates, example prompts, Go 1.26.11 toolchain archives for both architectures, and checksums. The prebuilt NightAgent runs independently of Go, RPMs, Node, and Python packages. Only JavaScript schedules use Node. The installer adds the included one when the host has no working Node. NightAgent runs no Git: it works for the whole machine, in `harness.workdir` or the `workdir` of a prompt. The release carries no Claude and no vLLM: the harness and the model server come from your network.

- [Configuration](CONFIG.md)
- [Prompt sources](SOURCES.md): shared folders and [S3 storage](SOURCES-S3.md) with waiting prompts
- [Operations and troubleshooting](OPERATIONS.md)
- [Logs](LOGS.md): the Logs page, SQL and the chat, where NightAgent's own log is and how to read it, and [every event](EVENTS.md) in it
- [Migrate an installed 0.1.1](MIGRATION.md), written for an AI model
- [HTTP API](API.md)
- [Implementation decisions](DECISIONS.md)

## Change the code and rebuild

The extracted release can change NightAgent on the machine itself, without a network. `src/` is the complete source, and the release carries the Go and the Node it needs. Work from the extracted folder on Linux:

```sh
cp -R src src.orig            # once, before the first change: diff -r src.orig src shows it later
sh ./test.sh                  # the tests of the source, as make test runs them
sh ./test.sh TestNight        # only the Go tests whose names begin with these words
sh ./rebuild.sh               # compiles src/ to src/build/nightagent
sudo sh ./install.sh --program src/build/nightagent
sudo systemctl restart nightagent
```

1. Edit the files in `src/`, and only there: the installer checks every other file of the release against `SHA256SUMS`. Add a suffix to `const version` in `src/config.go`, such as `"0.2.0-local1"`. `nightagent version` and the `service.started` record of the log then show which program runs.
2. Run `sh ./test.sh`. It builds a fake Claude and a fake vLLM from the source in `src/testdata`, runs the Go tests against them, then checks the syntax of the page's JavaScript. It needs no Git.
3. Run `sh ./rebuild.sh`. It compiles `src/` to `src/build/nightagent`.
4. Run `install.sh --program src/build/nightagent` with the options of your first installation: `--user ACCOUNT` if you chose one, or `--prefix DIR --no-systemd` for an installation without systemd. The installer runs the new program once as the account of the service, never as root, and refuses it unless it answers as NightAgent. It keeps your settings and the share, as an update does. Then restart the service.

To go back to the released program, run `install.sh` again without `--program`, then restart the service.

`--program` takes only the program from `src/`. The pages of the app are built into it, so changes in `src/web/` arrive with it. The templates are read from `/opt/nightagent/config/templates/`, and the installer adds only the ones that are missing there: copy a changed template there yourself, as the account of the service. Change the systemd unit with `sudo systemctl edit nightagent`.

Two tests compare files that are written from the code. After a change to the events of the log, `TestEventDocs` fails until `docs/EVENTS.md` is written again. After a change to what the Logs page reads, `TestLogRangeFixture` fails until `testdata/logs/range.jsonl` is written again. Write a file again only for a change you meant, with the test's name:

```sh
sh ./dev.sh go test -mod=vendor -count=1 -run '^TestEventDocs$' . -args -update
```

`sh ./dev.sh COMMAND` runs any command in `src/` with the same tools first on the PATH, such as `sh ./dev.sh gofmt -l .`, `sh ./dev.sh go vet ./...` or `sh ./dev.sh node --check web/app.js`. It keeps the Go caches and temporary files in `src/build/`.

The browser tests, `make e2e`, need Playwright and Chromium, which the release does not carry, and the race detector needs a C compiler.

All three scripts check the included Go archive, install Go under `toolchain/installed/`, and build with vendored dependencies and CGO disabled. They use standard Linux shell utilities, including `tar`, `gzip`, and `sha256sum`. They require no package repositories, network access, root account, Make, C compiler, or system Go installation. Only the installation of the service needs `sudo`.

Run `sh ./install-go.sh` to install only the toolchain. The installer prints the path to the Go executable. You can also supply a different installation directory as its first argument. Official archives and their upstream checksums are listed on the [Go releases page](https://go.dev/dl/).

The prebuilt Linux binaries were compiled with Go 1.26.11, whose documented Linux kernel floor is 3.2. Verify the actual kernel and CLI dependencies with the target VM before enabling production prompts. [Go minimum requirements](https://go.dev/wiki/MinimumRequirements)

`make test` runs unit and simulated integration tests. `make e2e` uses Playwright Core and a local Chromium binary. Set `NIGHTAGENT_PLAYWRIGHT` to a local Playwright Core module path and `NIGHTAGENT_CHROMIUM` to a compatible browser if needed. The suite writes desktop and phone screenshots to `docs/screenshots` or `NIGHTAGENT_SCREENSHOTS`. `make offline-check` verifies the distributable and runs the packaged smoke test on Linux.

The release was cross-built on macOS. Its unit and in-process HTTP integration tests cover run recovery, reports, and SSE. Playwright covers the browser workflow at desktop and phone widths and checks for external requests. The bundle includes Space Grotesk for headings, Inter for body text, and JetBrains Mono for paths and logs. The licences of these and of SQLite and Monaco are in `LICENSES/`.
