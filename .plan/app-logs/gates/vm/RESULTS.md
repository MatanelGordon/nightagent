# VM checks of tests.md section 6: results

Checks 1 to 6 "by hand" of [tests.md](../../tests.md#6-by-hand), and `make offline-check` on Linux, run as scripts in this folder on 2026-12-19 between 05:52 and 06:10 UTC. The lines below are from the last run of each script; `<repo>` stands for the checkout and `<operator>` for the Lima user.

| Check | Result |
| --- | --- |
| Release build (`make dist`) | PASS |
| Offline: `check-dist.sh` and `offline-check.sh` of the release, no network | PASS |
| 1. Install over 0.1.1 with MIGRATION.md, then roll back | PASS |
| 2. A night: journal and newest log file tell the same story | PASS |
| 3. Log folder read-only during a run, then writable | PASS |
| 4. Share full during a run, then freed | PASS |
| 5. `kill -9` during a step | PASS |
| 6. `run-now` as root, then the service | **FAIL**, see [F1](#f1-the-service-does-not-start-after-run-now-as-root). The log part holds once the service can start |

## Versions

| What | Version |
| --- | --- |
| NightAgent | 0.2.0, branch `sa/vm-check` at `f7171c3` (feat/app-logs, "chore: call this release 0.2.0") |
| Release zip | `dist/nightagent-0.2.0.zip`, sha256 `34796bff88b4948397b1485ddddc48f57f7acd1d96217a5d30be8a1a84540da3`, Linux binaries built with Go 1.26.11 |
| Older release | `release/nightagent-0.1.1.zip` (Git LFS), sha256 `426a7d8d78971fbe428d0ae9c71a354eb8152b992e21567d1becbc44d6084972`; MIGRATION.md step 1 calls it `NEW`, so it is the last of the three 0.1.1 zips |
| VM | Lima 0.22.0, VM `nightagent-logs`: Ubuntu 24.04 LTS arm64, kernel 6.8.0-31-generic, systemd 255.4, ext4 root, Python 3.12.3, jq 1.7, curl 8.5.0. No `unzip`, `zip` or `make`, and none was installed |

## How to run them

From the repository root, after `make dist` with Go 1.26.11:

```sh
sh .plan/app-logs/gates/vm/offline.sh
sh .plan/app-logs/gates/vm/1-migration.sh   # and 2-night, 3-read-only, 4-full, 5-kill, 6-root-run-now
```

`lib.sh` is the shared helper. It is sourced on the Mac and sent with the check into the VM. Each check refuses a VM that already has `/opt/nightagent`, a `nightagent` user or unit, and removes on exit the service, the user, its home, mounts, the transient `fake-vllm` unit, `/root/nightagent-migration` and its work folder. `NIGHTAGENT_VM` names another VM. `NIGHTAGENT_VM_KEEP=1` leaves the installation for a look; `cleanup.sh` removes it. The service listens on 127.0.0.1:18471, `fake-vllm` on 18491. The harness is `fake-claude` from the release.

## Release build

```sh
make dist GO=<go1.26.11>/bin/go NIGHTAGENT_GO_ARCHIVES=<main worktree>/build/toolchains
python3 .plan/harness/gates/release-zip.py
```

PASS. `release-zip.py` accepts the zip: both binaries name go1.26.11, and the packed sources match the checkout. The Go on the PATH is 1.27.5, so `GO` names the cached 1.26.11 toolchain.

## Offline

`sh .plan/app-logs/gates/vm/offline.sh`: PASS.

The network is cut off the way `check-vm-offline.sh` does it: `sudo unshare --net`, only `lo` up, and the check fails if there is a default route or `proxy.golang.org` answers. Inside, as the Lima user, it unpacks the release and runs the release's own `src/scripts/check-dist.sh` against it, which is what `make offline-check` runs after `make dist`. That script ends with `testdata/offline-check.sh`. The VM has no `unzip`, so a small Python `unzip` on the PATH stands in for it and keeps file modes.

```text
network: only lo (1 link), no default route, proxy.golang.org unreachable
Archive checksums, executable bits, and static Linux binaries verified.
Licences of SQLite and Monaco, and the vendored files of the Logs page, verified.
INFO service.started NightAgent 0.2.0 started for run-now, without the service · version=0.2.0 mode=run-now address="" previous_stop=none runs=0
INFO run.finished run=2026-12-19_0804 Run 2026-12-19_0804 finished: 3 done, 1 failed · done=3 failed=1 skipped=1 canceled=0 not_started=0 duration_s=1
Offline install, repeat installation, doctor, simulated night, its log and its range on the Logs page, report fonts, HTTP health, report pages, and a recurring prompt passed.
PASS offline: check-dist.sh and offline-check.sh of the release passed without a network
```

## Check 1: install over 0.1.1 and go back

`sh .plan/app-logs/gates/vm/1-migration.sh`: PASS.

This check installs `release/nightagent-0.1.1.zip` with its installer as the systemd service. It writes a settings file of its own (`fake-claude`, no schedule, port 18471, a comment line) and makes one run. Then it runs the `sh` blocks of `docs/MIGRATION.md`, read from the file at run time, and changes only what the guide marks: the zip paths in step 1 and `ZIP` in step 6. The blocks run as the operator, through their own `sudo`, in this order: 1, 1, 2, 3, 4, 5, 5, 6, 7, 8 (look, then build), 9, 11, then Roll back. The guide's questions were answered like this. Step 5: keep the old step output, so `NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0`. Step 7: `OPTIONS` stays empty, so the installer looks and copies nothing for a stand-in harness. Step 8: the file already has `harness:`, so the move is skipped; the guide's block says so itself. Step 10: no new options.

```text
installed: NightAgent 0.1.1
run of 0.1.1: 2026-12-19_0609 1a-before.md done attempts=1 waits=0
block 1-0:  Linux aarch64 / sudo works / User=nightagent / LoadState=loaded / ActiveState=active / UnitFileState=enabled
block 1-1:  NEW <repo>/release/nightagent-0.1.1.zip
            NEW <repo>/dist/nightagent-0.2.0.zip
block 3-0:  --- release that is installed (older ones print neither word)
            -environment
            claude-import
block 4-0:  {"harness":"fake-claude","latency_ms":0,"result":"## Summary\n\nThe simulated task completed successfully."}  HTTP 200
block 5-0:  NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0
block 6-0:  OK harness executable (fake-claude) … OK logs writable … (no FAIL)
block 7-0:    Nothing was copied: the service already has its own harness.command.
            active
            {"status":"ok"}  HTTP 200
            {"harness":"fake-claude",…}  HTTP 200
            settings untouched
            nightagent.env unchanged
installed: NightAgent 0.2.0
service.started of 0.2.0: {"time":"2026-12-19T06:09:47.702Z","level":"info","event":"service.started","message":"NightAgent 0.2.0 listening on 127.0.0.1:18471","src":"service.go:72","data":{"version":"0.2.0","mode":"serve","address":"127.0.0.1:18471","previous_stop":"none","runs":1}}
block 8-2:  Already moved. Skip the rest of step 8, unless you edit a copy by hand.
block 9-0:  same as the new release
block 11-0: active / enabled / "writable":true / no ERROR in the journal since the last start
0.2.0 still has run 2026-12-19_0609
block rollback-0: active  HTTP 200
installed after the rollback: NightAgent 0.1.1
NRestarts=0  ActiveState=active   (6 s after the rollback)
0.1.1 still has run 2026-12-19_0609
PASS check 1
```

0.1.1 starts with `NIGHTAGENT_LOGS_STEP_KEEP_DAYS=0` in its environment and with `share/logs` on the share, as the guide says. See [F2](#f2-migrationmd-does-not-know-the-011-that-is-in-release) for what the guide says about this source release.

## Check 2: a night, journal and file

`sh .plan/app-logs/gates/vm/2-night.sh`: PASS.

This check installs 0.2.0 with a schedule for every day two minutes ahead (UTC), the five prompts of the release's `testdata/sample-night` and `fake-vllm` for the reports. The schedule starts the night, the run ends with the reports of the four steps that ran, and the service is stopped. Then the lines of `journalctl -u nightagent` since the start are compared with the records of the newest log file, one by one in order. Each pair must have the same level, event, run, step, schedule and message, and the same field names in the same order. Lines of systemd itself (`_PID` 1) are left out; no other line came from the process.

```text
installed: NightAgent 0.2.0; the night starts at 06:07 UTC
step: 1a-budget.md done attempts=3 waits=2 / 2a-follow-up.md done / 1b-fail.md failed attempts=2 / 2b-skipped.md skipped / 1c-long.md done
log folder: nightagent-20261219T060511.581Z.jsonl nightagent:nightagent 640 8118
events: service.started, prompt.saved x5, schedule.triggered, run.started, step.started x7, step.retrying, step.waiting x2, step.failed, step.skipped, step.done x3, report.ready x4, run.finished, service.stopped
story: matched=29 journal_only=0 file_only=0 not_records=0
journal first: INFO service.started NightAgent 0.2.0 listening on 127.0.0.1:18471 · version=0.2.0 mode=serve address=127.0.0.1:18471 previous_stop=none runs=0
journal last:  INFO service.stopped NightAgent stopped · mode=serve reason=signal uptime_s=112
PASS check 2
```

## Check 3: log folder read-only

`sh .plan/app-logs/gates/vm/3-read-only.sh`: PASS.

"Read-only" is `chattr +i` on `share/logs` and its files, set during step 1a of a chain 1a → 2a → 3a. It was chosen because it stops root too, also through a file that is already open: ext4 refuses the write with EPERM. A read-only bind mount over the folder would not stop writes through the file the service already has open. The check proves that root can neither open the file for writing nor make a file there. It removes the flag once step 2a has started. The check then counts the journal lines that are missing from the files and compares that number with `missed`.

```text
read-only from 06:07:07:
    ----i---------e------- /opt/nightagent/config/share/logs
    ----i---------e------- /opt/nightagent/config/share/logs/nightagent-20261219T060706.979Z.jsonl
    root can neither open the log file for writing nor make a file in the folder
writable again from 06:07:19
step: 1a-first.md done / 2a-second.md done / 3a-third.md done
journal-only INFO step.done run=2026-12-19_0607 step=1a-first.md …
journal-only ERROR log.write_failed The log cannot be written, so records go to the system journal only: write …/nightagent-20261219T060706.979Z.jsonl: operation not permitted …
journal-only INFO step.started run=2026-12-19_0607 step=2a-second.md …
journal-only INFO report.ready run=2026-12-19_0607 step=1a-first.md …
journal: log.write_failed x1, log.write_resumed x1; files: log.write_resumed x1 with missed=3; records only in the journal: 3; only in the files: 0
journal: WARN log.write_resumed The log can be written again; 3 records are only in the system journal · missed=3 since_at=2026-12-19T06:07:17.048Z err="write …: operation not permitted"
in the files after log.write_resumed: step.done step.started step.done report.ready run.finished report.ready
PASS check 3
```

## Check 4: share full

`sh .plan/app-logs/gates/vm/4-full.sh`: PASS.

The share is a 16 MB tmpfs mounted on `config/share` before the first start, so the inbox, results and log folder are all on it. While step 1a sleeps (`[SLEEP:45s]`), `dd` fills it. The log level is `debug`, so each `GET /api/settings` writes a `request.handled` record without writing to the share in any other way. The check asks until `log.write_failed` appears, asks five times more, then deletes the file, all before 1a wakes. So the run's own state is never written while the share is full; this check does not cover what a run does when its state cannot be saved.

```text
mount: /opt/nightagent/config/share nightagent-vmcheck-share tmpfs rw,relatime,size=16384k,mode=750,uid=999,gid=988,inode64
full from 06:07:42:   16M     0 100%
asked GET /api/settings 11 times until log.write_failed, then 5 more
room again from 06:07:42:   28K   16M   1%
step: 1a-first.md done / 2a-second.md done
journal-only DEBUG request.handled GET /api/settings answered 200 …   (6 of them)
journal-only ERROR log.write_failed … write …/nightagent-20261219T060740.810Z.jsonl: no space left on device …
journal: log.write_failed x1, log.write_resumed x1; files: log.write_resumed x1 with missed=6; records only in the journal: 6; only in the files: 0
journal: WARN log.write_resumed The log can be written again; 6 records are only in the system journal · missed=6 since_at=2026-12-19T06:07:42.578Z err="write …: no space left on device"
in the files after log.write_resumed: step.done step.started step.done run.finished model.called … report.ready
PASS check 4
```

The records of the first ten requests still fitted into the last memory page of the file. That is why the failure came at request 11.

## Check 5: kill -9 during a step

`sh .plan/app-logs/gates/vm/5-kill.sh`: PASS.

Chain 1a `[SLEEP:20s]` → 2a. Three seconds into 1a, `kill -9` hits the main PID, and systemd starts the service again after `RestartSec`.

```text
kill -9 25082 at 06:08:33, during step 1a
step: 1a-sleep.md done attempts=2 waits=0 / 2a-after.md done attempts=1
{"time":"2026-12-19T06:08:30.275Z","event":"service.started","data":{…"previous_stop":"none","runs":0}}
{"time":"2026-12-19T06:08:30.310Z","event":"step.started","step":"1a-sleep.md","data":{"chain":"a","attempt":1,"harness":"fake-claude","resuming":false}}
{"time":"2026-12-19T06:08:38.900Z","event":"run.recovered","data":{"steps":["1a-sleep.md"],"err":"the service stopped during the run"}}
{"time":"2026-12-19T06:08:38.918Z","event":"service.started","data":{…"previous_stop":"unclean","runs":1}}
{"time":"2026-12-19T06:08:39.176Z","event":"step.started","step":"1a-sleep.md","data":{"chain":"a","attempt":2,"harness":"fake-claude","resuming":true}}
{"time":"2026-12-19T06:08:59.217Z","event":"step.done","step":"1a-sleep.md","data":{"duration_s":28,"attempts":2,…}}
{"time":"2026-12-19T06:08:59.255Z","event":"run.finished","data":{"done":2,"failed":0,…}}
NRestarts=1
step log: [NightAgent] attempt at 2026-12-19T08:08:30+02:00 (resuming: false)
step log: [NightAgent] attempt at 2026-12-19T08:08:39+02:00 (resuming: true)
PASS check 5
```

`run.recovered` comes before `service.started`, because recovery runs while the state is loaded, before the port opens. Nothing in the specification fixes that order.

## Check 6: run-now as root, then the service

`sh .plan/app-logs/gates/vm/6-root-run-now.sh`: **FAIL** (exit 1).

The service runs one prompt and is stopped. Then a prompt goes into the inbox and `nightagent run-now` runs as root. Then the service is started. There are two cases:

- **Case A:** the service wrote a log file today. Root's `run-now` continues that file, which stays `nightagent:nightagent`.
- **Case B:** the service's files were renamed to yesterday's names, because the time in the name counts. Root's `run-now` then makes a file of its own, `root:root 640`, which is the case that spec row "A log file belongs to another user" describes.

**In both cases the service does not start.** It restarts every 5 seconds with `service.failed`, because it cannot read the run state that root wrote (F1). The check then gives the files that root made outside the log folder back to `nightagent` and restarts the service, as an operator would. After that the log part holds: in case B, the very first failed start had already begun a new file of the service's own, and root's file stays byte for byte as it was.

```text
case A: the log folder after run-now as root:
    nightagent-20261219T060903.033Z.jsonl nightagent:nightagent 640 3943
    run-now continued the newest file of the service, which stays nightagent:nightagent
case A: FINDING: the service does not start after run-now as root (activating, NRestarts=2):
    journal:       3 ERROR service.failed NightAgent could not start: open /opt/nightagent/config/share/results/2026-12-19_0609-2/.state/run.json: permission denied · phase=start err="open …/run.json: permission denied"
    made by root: drwx------ root:root archive/2026-12-19_0609-2
    made by root: drwxr-x--- root:root results/2026-12-19_0609-2  (and .state/ with run.json, .log, .times at -rw------- root:root)
    made by root: drwxr-x--- root:root responses/2026-12-19_0609-2
case A: started after those files went to nightagent; the log folder was not touched
case A: the service writes nightagent-20261219T060903.033Z.jsonl, owned by nightagent
case B: the files of the service, renamed to yesterday: nightagent-20261218T060903.033Z.jsonl nightagent:nightagent
case B: run-now as root wrote nightagent-20261219T060919.193Z.jsonl, owned by root:root
case B: FINDING: the service does not start after run-now as root (activating, NRestarts=2):
    journal:       3 ERROR service.failed NightAgent could not start: open …/results/2026-12-19_0609-3/.state/run.json: permission denied …
case B: started after those files went to nightagent; the log folder was not touched
case B: the service writes nightagent-20261219T060920.535Z.jsonl, owned by nightagent
    nightagent-20261218T060903.033Z.jsonl nightagent:nightagent 640 5476
    nightagent-20261219T060919.193Z.jsonl root:root 640 1897
    nightagent-20261219T060920.535Z.jsonl nightagent:nightagent 640 1347
    root's file is unchanged
FAIL check 6: the service did not start after run-now as root (case A B) until root's run files went back to nightagent; after that it wrote to a file of its own and left root's file alone
```

## Findings

### F1. The service does not start after run-now as root

- **Where:** at the start of the service, `engine.recover` in `engine.go` (the `os.ReadFile(e.statePath(…))` loop, about line 157). It returns any error other than "not found", and the start then fails with `service.failed phase=start`.
- **How to make it happen:** install the service, then stop it. Put a prompt in the inbox and run `sudo /opt/nightagent/bin/nightagent -config /opt/nightagent/config/nightagent.yaml run-now` from `/opt/nightagent/config`. Start the service; `6-root-run-now.sh` does exactly this.
- **What happens:** root's run writes `results/<run>/.state/run.json` as `root:root 0600` (`atomic(…, 0600)` in `engine.go`), together with root-owned `archive/<run>`, `results/<run>` and `responses/<run>`. The service account cannot read the file, so every start fails. systemd tries again every 5 seconds and never reaches its start limit, so the service stays down. Each failed start adds one `service.failed` record to the log file, one every 5.3 seconds, about 16,000 a day.
- **Likely cause:** run state files written by root with mode 0600, and a start that treats one unreadable run as fatal. The code dates from the first commit, so it is older than the logs feature. MIGRATION.md rule 3 says never to run the binary as root, but tests.md check 6 expects the service to start after such a run. The log part of the check, that the service never writes into root's file, holds once the run files belong to the service account again.

### F2. MIGRATION.md does not know the 0.1.1 that is in `release/`

- **Where:** `docs/MIGRATION.md`, the introduction, step 1 and the table of step 3.
- **How to make it happen:** follow the guide from `release/nightagent-0.1.1.zip` (check 1).
- **What happens:** the introduction names the old and the middle 0.1.1 as starting points; the 0.1.1 that ships in `release/` is the third, "new" one. Step 1 prints `NEW` for both that zip and 0.2.0, but says "`NEW` is the release to install". Step 3 prints `-environment` and `claude-import` for the installed 0.1.1. Its table reads that as "The new binary is already on disk from an earlier attempt" and points to a rollback note saying the backup "cannot bring back the old release by itself". Here that is wrong: the backup of step 5 held 0.1.1, and the Roll back block restored it unchanged. A model that follows the guide word for word may stop, or ask for another zip. Every block of the guide worked as written; only the explanations are off.
- **Likely cause:** the guide was written while the new release was still called 0.1.1. The 0.2.0 version and the 0.1.1 in `release/` were not added to the name trap and to step 3.

### Notes (not findings)

- 0.1.1 has no `GET /api/runs/{run}`, so the checks read runs from `/api/status`.
- The journal keeps lines from earlier installations, and step 11 of the guide prints its last 20 lines. In the last run of check 1 that included the `service.failed` lines of check 6. The guide asks for no ERROR "since the last start", and check 1 checks exactly that.
- After the runs quoted here, `vm_cleanup` also started to remove work folders that a run with `NIGHTAGENT_VM_KEEP=1` left behind. `3-read-only.sh` and `5-kill.sh` passed again with that change.
- Nothing is left in the VM: every check ended with `CLEANUP: no service, user, mount or file of the check is left`. A final look found no `/opt/nightagent`, no `nightagent` user, group or unit, no mount, no loop device and no work folder.

## Rerun on the final release (2026-12-21)

After review round 2, the merge of pull request 2's latest (Node for schedules) and the rewrite of docs/MIGRATION.md for 0.2.0, `make dist` with Go 1.26.11 built `dist/nightagent-0.2.0.zip` (250 MB, with Node) and two checks ran again in the VM:

- `offline.sh`: PASS — check-dist.sh and offline-check.sh of the release passed without a network ("Offline install, repeat installation, doctor, simulated night, its log and its range on the Logs page, report fonts, HTTP health, report pages, and a recurring prompt passed.").
- `1-migration.sh`: PASS — 0.1.1 → 0.2.0 by MIGRATION.md (`service.started … version=0.2.0 … previous_stop=none runs=1`) and back to 0.1.1; the service started each time. The script's edit of the `ZIP=` line now matches the guide's `nightagent-0.2.0.zip`.

Checks 2 to 5 were not run again: their code (the log writer, the journal, the share handling) did not change after their first run apart from review fixes covered by `make test` and `make test-race`. Check 6 still fails for the reason above, which is older than this work.

## Changing the code on the machine (2026-12-21)

The operator asked for the release to carry the tools to change its code on the machine. `check-dist.sh` gained a part that proves this on the zip. `offline.sh` ran it in the VM with the network cut off, last on zip `02f32c9aed75` (after the browser-test fix, which ships in `src/`): `sh test.sh` (the whole Go suite in 96 s with the release's Go and Node, then the JavaScript syntax check); `sh test.sh TestNight`; a name that fits no test fails; `sh dev.sh go vet ./...`; a change of `const version` to `0.2.0-changed`, `rebuild.sh`, and `install.sh --program src/build/nightagent` (`Installed NightAgent 0.2.0-changed from … in place of the released program`). Then four refused files: a text file, a script without `#!` that prints `NightAgent 9.9`, Node, and the x86-64 NightAgent. The VM has no x86-64 emulation registered in `binfmt_misc`, so that case ran. Each exits 2 and leaves the installed program as it was. A changed `templates/final.txt` is refused by the checksums. The way back runs while `src/` is still changed and puts back the released program byte for byte. The rest of the offline check followed.

Two runs before the final one failed and led to fixes: the installer's checksums covered `src/` (`./src/config.go: FAILED`), and `TestRecurringScriptFailures` failed once on timing (`reviews/tweak-claude.md`, last section).

PASS offline 02f32c9aed75: check-dist.sh and offline-check.sh of the release passed without a network

## After main took pull requests 2 and 4 (2026-12-21)

GitHub squash-merged pull requests 4 and 2 into main. This branch merged #2's last commit (2ab72b7, which holds #4's fix to `install.sh --no-systemd --prefix`) and then main by content: main's tree is exactly that commit's tree. `make dist` with Go 1.26.11 built the zip again, so its `install.sh` has #4's fix. The VM checks now name release 0.1.1 only for the migration check (`need_old_zip`).

PASS offline 9f67ca7decba: check-dist.sh and offline-check.sh of the release passed without a network

## Without stand-ins for Claude and vLLM (2026-12-21)

The operator runs their own model server and Claude, so the release no longer ships `fake-claude` and `fake-vllm`, and the installer no longer installs them. `offline-check.sh` builds them from the release's source with `dev.sh` and checks that the installer put neither in `bin/`; `check-dist.sh` fails when the zip carries either outside `src/`. The run below is on the zip of `feat/release-dev-tools` after the merge of #5's update (main with #2 and #4).

PASS offline 322edfc8bd7f: check-dist.sh and offline-check.sh of the release passed without a network
