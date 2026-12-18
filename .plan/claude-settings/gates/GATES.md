# Gates: merge Claude settings through a Claude session

Request: the setup broke the user's `~/.claude/settings.json` (it had more configuration).
NightAgent must start a Claude session that merges NightAgent's wanted settings into the
user's current ones instead of overwriting them.

- [x] A Claude session proposes the merge; NightAgent writes it with the wanted keys added and every existing key kept
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupMergesThroughClaude' 2>&1 | grep -q '^--- PASS: TestClaudeSetupMergesThroughClaude'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] A proposal that drops or changes any existing value is refused and the file stays byte-identical with no backup
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupRefusesLoss' 2>&1 | grep -q '^--- PASS: TestClaudeSetupRefusesLoss'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] A conflicting user value is kept and reported; a wanted key Claude leaves out without a reason is refused
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupConflictsAndSkips' 2>&1 | grep -q '^--- PASS: TestClaudeSetupConflictsAndSkips'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] Settings that already contain every wanted value start no Claude session and stay unchanged
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupAlreadySatisfied' 2>&1 | grep -q '^--- PASS: TestClaudeSetupAlreadySatisfied'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] Invalid existing JSON stops the command before any Claude session or write
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupInvalidExisting' 2>&1 | grep -q '^--- PASS: TestClaudeSetupInvalidExisting'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] Secret values never reach the prompt and come back unchanged in the written file
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupRedactsSecrets' 2>&1 | grep -q '^--- PASS: TestClaudeSetupRedactsSecrets'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] Dry run prints the merge and writes nothing
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupDryRun' 2>&1 | grep -q '^--- PASS: TestClaudeSetupDryRun'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] A symlinked settings file stays a symlink; a backup sits beside the real file
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupSymlink' 2>&1 | grep -q '^--- PASS: TestClaudeSetupSymlink'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] A file edited while Claude was merging is left alone
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupConcurrentEdit' 2>&1 | grep -q '^--- PASS: TestClaudeSetupConcurrentEdit'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] A missing settings file is created, and CLAUDE_CONFIG_DIR picks the target
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupTarget' 2>&1 | grep -q '^--- PASS: TestClaudeSetupTarget'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] The installer and uninstaller never write the operator's Claude settings
      CHECK: sh .plan/response-pages/gates/check-vm-install.sh
      EVIDENCE: 2026-12-18, changed with .plan/response-pages: the installer now fills the service
      account's settings, and the check compares the operator's file before and after each install
- [x] The built binary runs claude-setup end to end with a stand-in Claude (dry run, apply, rerun is a no-op)
      CHECK: sh .plan/claude-settings/gates/cli-smoke.sh build/nightagent
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] The whole test suite passes
      CHECK: make test GO="${GO:-go}" 2>&1 | tail -3 | grep -q '^ok'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [ ] Docs, example config, doctor and changelog describe claude-setup and its two template keys
      CHECK: for f in docs/OPERATIONS.md docs/README.md CHANGELOG.md main.go install.sh; do grep -q claude-setup "$f" || exit 1; done; for f in nightagent.example.yaml docs/CONFIG.md main.go; do grep -q settings_wanted "$f" && grep -q settings_prompt "$f" || exit 1; done
      OPEN: 2026-12-18, install.sh lost its hint to run claude-setup, see .plan/response-pages/gates/GATES.md
- [x] The release zip carries version 0.1.1 and both new templates
      CHECK: unzip -l dist/nightagent-0.1.1.zip | grep -q 'templates/claude-settings.json' && unzip -l dist/nightagent-0.1.1.zip | grep -q 'templates/claude-settings-merge.txt'
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
- [x] On the Linux VM, the packaged binary passes the same smoke test after an offline install
      CHECK: sh .plan/claude-settings/gates/check-vm.sh
      EVIDENCE: 2026-12-15, gate-check exit 0 against the final 0.1.1 build
