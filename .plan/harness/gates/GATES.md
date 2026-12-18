# Gates: choose the harness and its flags

Request: "add a way to activate claude and allow adding it additional flags like
--dangerously-skip-permissions that will be added to invoking it. Let me control what kind of
harness I want you to run, like if I want to switch to pi or codex or copilot. It doesn't
require a specific setting for each one, but more of controlling what is the command you're
running and how it is made. Separate worktree and branch, open a PR, test everything on a Lima VM."

Design: one `harness` section holds the whole command as data (`command`, `resume_command`,
`resume_args`, `extra_args`). No per-harness setting exists. NightAgent recognises the output of
Claude Code, Codex, Copilot and Pi by the shape of each line, and takes plain text from anything else.

Run `make dist` first. The VM gates refuse a release zip that was built from other files.
`check-real-copilot.sh` is optional and not a gate: it uses the Copilot account signed in on the machine.

- [x] Extra flags reach the harness on new and resumed sessions, at `{extra_args}` or at the end
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestHarnessCommand' 2>&1 | grep -q '^--- PASS: TestHarnessCommand'
      EVIDENCE: 2026-12-18, exit 0
- [x] Recorded Claude, Codex, Copilot and Pi output gives the right session, answer and failure; plain text works too
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestHarnessOutput' 2>&1 | grep -q '^--- PASS: TestHarnessOutput'
      EVIDENCE: 2026-12-18, exit 0
- [x] A limited run waits, then resumes the same session through `resume_command`
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestHarnessLimitAndResume' 2>&1 | grep -q '^--- PASS: TestHarnessLimitAndResume'
      EVIDENCE: 2026-12-18, exit 0
- [x] Switching harness while a step waits starts a new session instead of resuming a foreign one
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestHarnessSwitchStartsFresh' 2>&1 | grep -q '^--- PASS: TestHarnessSwitchStartsFresh'
      EVIDENCE: 2026-12-18, exit 0
- [x] Existing `claude.command` style YAML, environment variables and API calls keep working
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestLegacyClaudeSettings' 2>&1 | grep -q '^--- PASS: TestLegacyClaudeSettings' && make build GO="${GO:-go}" >/dev/null && sh .plan/claude-settings/gates/cli-smoke.sh build/nightagent
      EVIDENCE: 2026-12-18, exit 0
- [x] A malformed harness command is refused with the setting's name
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestHarnessValidation' 2>&1 | grep -q '^--- PASS: TestHarnessValidation'
      EVIDENCE: 2026-12-18, exit 0
- [x] The recipes in docs/CONFIG.md are the presets the Settings page fills in
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestHarnessPresetsMatchDocs' 2>&1 | grep -q '^--- PASS: TestHarnessPresetsMatchDocs'
      EVIDENCE: 2026-12-18, exit 0
- [x] The whole test suite passes
      CHECK: make test GO="${GO:-go}" 2>&1 | grep -q '^ok'
      EVIDENCE: 2026-12-18, exit 0, 37 tests on macOS arm64
- [x] In the browser, a preset fills the form, typed flags are saved, and phone layouts do not overflow
      CHECK: sh .plan/harness/gates/e2e.sh
      EVIDENCE: 2026-12-18, exit 0, 16 screenshots, no external requests
- [x] On the Lima VM, the packaged binary runs the real Claude Code, Codex, Copilot and Pi: flags, limit, resume, commit, report; without its flag no commit appears
      CHECK: sh .plan/harness/gates/check-vm.sh
      EVIDENCE: 2026-12-18, exit 0, Claude Code 2.1.352, Codex 0.179.0, Copilot 1.0.129, Pi 1.10.0 on Ubuntu 24.04 arm64, mock provider
- [x] On the Lima VM, the installed systemd service switches from Claude Code to Codex through Settings and runs a prompt
      CHECK: sh .plan/harness/gates/check-vm-service.sh
      EVIDENCE: 2026-12-18, exit 0, Ubuntu 24.04 arm64, Codex 0.179.0, mock provider
- [x] On the Lima VM, the offline smoke test, an unchanged 0.1.1 configuration and the whole Go suite pass without a network
      CHECK: sh .plan/harness/gates/check-vm-offline.sh
      EVIDENCE: 2026-12-18, exit 0, Ubuntu 24.04 arm64, network namespace without a route, Go 1.26.11
- [x] Shipped docs and examples use the new section name
      CHECK: ls README.md docs/CONFIG.md nightagent.example.yaml web/app.js systemd install.sh >/dev/null && ! grep -rnE 'claude\.(command|resume_args|extra_args|workdir|model|timeout|night_note|continue_prompt)' README.md docs nightagent.example.yaml web systemd install.sh | grep -v 'Earlier releases'
      EVIDENCE: 2026-12-18, exit 0
