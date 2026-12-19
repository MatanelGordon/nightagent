# Task: worker `vm-check` — the packaged checks and the checks by hand of tests.md section 6, in a Linux VM

You are an autonomous agent. Work in the worktree `{WT}` (branch `sa/vm-check`, the final code of feat/app-logs, version {VERSION}) and in the Lima VM `nightagent-logs` (`limactl shell --workdir /tmp nightagent-logs bash …`; Ubuntu 24.04 arm64, systemd, sudo without password; your home folder on the Mac is mounted read-only in it, `/tmp/lima` is shared and writable). Do not touch the VMs `nightagent-check` and `nightagent-pages` (other sessions). Do not ask questions; choose, go on, and say what you chose.

## What to read
`.plan/app-logs/tests.md` section 6 (checks 1 to 6), `plan.md` "Definition of done" and Amendments, `docs/MIGRATION.md` (how to install over 0.1.1 and how to go back), `docs/LOGS.md`, `docs/OPERATIONS.md`, `scripts/dist.sh`, `scripts/check-dist.sh`, `testdata/offline-check.sh`, `install.sh`. Earlier VM checks of this project show how it was done before: `.plan/harness/gates/check-vm-offline.sh`, `check-vm-service.sh`, `release-zip.py`, `.plan/claude-settings/gates/check-vm.sh`.

## Steps
1. In the worktree on the Mac: `make dist` (the Linux toolchains are in `build/toolchains` of the main worktree; set `NIGHTAGENT_GO_ARCHIVES=~/Desktop/Projects/_worktrees/nightagent-logs/build/toolchains`). It writes `dist/nightagent-{VERSION}.zip`.
2. In the VM, with the network of the VM cut off for this step as `check-vm-offline.sh` does (or, if that cannot be done, say so): unzip the release and run its `scripts/check-dist.sh` equivalent and `testdata/offline-check.sh` — i.e. what `make offline-check` does, on Linux. Both must pass.
3. The checks by hand 1 to 6 of tests.md section 6, each as a script under `.plan/app-logs/gates/vm/` (one file per check, plus a small shared helper), so they can run again:
   1. Install `release/nightagent-0.1.1.zip` (in the worktree; it is a Git LFS file, already present) as a systemd service with its own settings file; then install {VERSION} over it with the steps of docs/MIGRATION.md; the service starts and writes `service.started` with `previous_stop`; then go back to 0.1.1 with the migration guide's steps; the service starts again.
   2. A night with the fake harness (`fake-claude`, `fake-vllm` from the release); `journalctl -u nightagent` and the newest file in the log folder tell the same story (same events in the same order).
   3. Make the share read-only during a run (as root `chattr +i` on the log folder or a read-only bind mount — choose one that really blocks root, since the service may run as root), then writable: the run goes on and one `log.write_resumed` record says how many were missed.
   4. Fill the share (a small loop device or tmpfs mounted as the share, filled with a file), then free it: the same.
   5. `kill -9` the service during a step (`[SLEEP:20s]` in the prompt); the next start says `previous_stop: unclean` and continues the step.
   6. `run-now` as root while the service is stopped, then start the service: the service starts a new log file instead of writing into root's.
4. Write the results to `.plan/app-logs/gates/vm/RESULTS.md`: for each check the command, PASS or FAIL with the lines that show it, and the versions. A FAIL is a finding: write where it happens, how to make it happen and what you think the cause is; do not change product code.
5. Remove every service, user, mount and file you made in the VM at the end (leave the VM running).

## Scope
You may create `.plan/app-logs/gates/vm/**` and `dist/` (ignored), and your status file `~/Desktop/Projects/_worktrees/nightagent-logs/.plan/app-logs/agents/vm-check.md`. Change no other file. Commit `.plan/app-logs/gates/vm/**` on your branch with the neutral author on the commit command only (`GIT_AUTHOR_NAME=NightAgent GIT_AUTHOR_EMAIL=noreply@nightagent.invalid GIT_COMMITTER_NAME=NightAgent GIT_COMMITTER_EMAIL=noreply@nightagent.invalid git commit …`). No names, home folders or addresses in what you commit.

## Report
Under 250 words: STATUS, each check PASS/FAIL in one line, the offline check's result, and every finding.
