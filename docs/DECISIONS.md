# Decisions

- The handoff's Nocturne name is replaced by NightAgent, including the YAML filename, executable, service, and environment prefix.
- Go serves an embedded HTML, CSS and JavaScript UI. Go and the repo's vendored YAML module are sufficient for an offline rebuild. Node and Playwright are used for browser developer tests.
- A atomic JSON state snapshot and advisory single-writer lock protect the local run state. Claude sessions belong to the service account, so keep its home persistent. A recovered step is at-least-once when no session ID was emitted.
- Budget and ordinary retry waits hold a chain slot. Pause prevents new attempts and permits existing subprocesses to finish. Automatic starts are considered once in the configured local minute. The earlier occurrence wins during a repeated DST time, and the first valid minute is used after a gap.
- In `move` mode, the service removes matching originals after the archive and run record commit. A concurrent change to inbox contents is retained when detected. `keep` and `copy` both retain originals because every run writes an independent snapshot.
- Git branches use the full run ID in the default branch format to avoid collisions. Clean worktrees are removed by retention; branches remain. The default pre-push hook protects standard Git pushes in managed worktrees. The host can enforce repository permissions when stronger guarantees are required.
- NightAgent uses a direct vLLM HTTP client without ambient HTTP proxy settings or redirects. Claude has its own network configuration. Git and Claude are installed and maintained by the VM operator.
- Claude Code settings are merged, never replaced. `claude-setup` lets a Claude session propose the merge so it can handle overlaps such as broader permission rules, while NightAgent refuses any proposal that drops or changes an existing value, backs up the file, and writes atomically. The installer does not touch `~/.claude`.
- Systemd is the service target. The package supports standalone installation for restricted accounts and on-VM checks. No package-manager install is part of the NightAgent installation.
