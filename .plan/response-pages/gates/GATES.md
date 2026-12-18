# Gates: response pages, a smoother app, and Claude settings that survive an install

Request: "fix the app so it can also serve the html responses as pages. some things in the app are
not smooth, lets fix it. go to a different worktree and branch, run the app in the lima vm and see
that it works. in addition it seems that installing the app overriden some of the settings claude
needed to work in offline network for my environemnt. i want you to make sure it is fixed."
Amendment: "make sure you are not colliding with other agents working on it, generate a different
port then default".

Found on 0.1.1, before any change:
- "Night overview" links answer 404, because Go redirects `index.html` to a folder URL with no route.
- Reports open outside the app. An answer that is itself an HTML page only opens as plain text.
- The page is rebuilt on every poll, which drops focus. Views blank while loading, Close discards a
  draft, and a prompt dropped in the share does not show up.
- The service runs Claude as `nightagent`, with none of the operator's settings or shell exports.
- An upgrade replaces an edited unit, which moves the service back to that empty account.
- `sudo claude-setup` leaves `settings.json` owned by root, and accepts settings nobody asked for.

## Pages

- [x] A run's folder URL, its index.html and each report open as HTML; unsafe paths stay 404
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestResponsePages' 2>&1 | grep -q '^--- PASS: TestResponsePages'
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass
- [x] An HTML answer from Claude is served as a page that cannot reach the API or the network
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeHTMLPage' 2>&1 | grep -q '^--- PASS: TestClaudeHTMLPage'
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass

## Claude settings

- [x] Importing settings adds what is missing, changes nothing that is there, leaves a service with its
      own gateway or token alone, names what that service lacks, and never prints a value
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeImport' 2>&1 | grep -q '^--- PASS: TestClaudeImport'
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass
- [x] claude-setup refuses settings nobody asked for and never adds a deny for a rule the user allows
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupRefusesExtras' 2>&1 | grep -q '^--- PASS: TestClaudeSetupRefusesExtras'
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass
- [x] doctor names a settings file Claude cannot read and a certificate that is not there
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestDoctorClaudeSettings' 2>&1 | grep -q '^--- PASS: TestDoctorClaudeSettings'
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass
- [x] On the Lima VM: a fresh install, an upgrade of an edited unit and a sudo claude-setup all leave
      the real Claude CLI talking to the operator's gateway from the systemd service.
      CHECK: sh .plan/response-pages/gates/check-vm-install.sh
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass, VM nightagent-pages (Ubuntu 24.04, systemd 255)
- [x] Every other way to install, upgrade, switch accounts or uninstall keeps or reports the settings,
      and leaves a service that works and the operator's files as they are
      CHECK: sh .plan/response-pages/gates/check-install-paths.sh
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass, node:24-slim; also run by hand on centos:7

## The app

- [x] The whole test suite passes
      CHECK: make test GO="${GO:-go}" 2>&1 | grep -q '^ok'
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass
- [x] In the browser: polling keeps focus, views do not blank, drafts survive, reports and pages open
      inside the app, nothing overflows on a phone, no external request
      CHECK: NIGHTAGENT_SCREENSHOTS="$(mktemp -d)" make e2e GO="${GO:-go}"
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass
- [x] On the Lima VM, the packaged release passes the offline smoke test and serves its pages
      CHECK: sh .plan/response-pages/gates/check-vm-app.sh
      EVIDENCE: 2026-12-18, gate-check exit 0 on the package of the fourth review pass, VM nightagent-pages (Ubuntu 24.04, systemd 255)

## Open after the fourth review pass

Four passes is the cap, so these wait for a decision. No finding of the last pass was high.

Medium:
- `NIGHTAGENT_*` overrides in `nightagent.env` are not seen by the installer's import and folder check. A
  wrapper named in `NIGHTAGENT_CLAUDE_COMMAND` can get the operator's gateway copied over its own, and
  `NIGHTAGENT_SERVER_PASSWORD` with `username` in the YAML stops the import.
- `claude.extra_args` is not checked, so a `--settings` file with its own gateway goes unnoticed there.
- A wrapper script that sets its gateway in a way `ownText` does not know counts as a plain one.
- Back can land at an old scroll position after a view was opened by a link at the top.

Low:
- The installer no longer ends with the hint to run `claude-setup -dry-run`, as 0.1.1 did. The docs still
  describe it. This fails one gate of .plan/claude-settings.
- A root-owned copy of `settings.json` gives "permission denied" without doctor's `chown` advice.
- A repeated installation does not check certificates and key helpers again. `doctor` does.
- `CLAUDE_CODE_USE_BEDROCK` is copied, but the installer does not name the missing `AWS_*` variables.
- For a wrapper with its own gateway, the installer lists the gateway as lacking.
- `/etc/claude-code/managed-settings.d/` is not read.
- Previous and Next in the viewer lose the keyboard focus when a step in between gets its report.

Until then `install.sh --no-import-claude` keeps a service with a wrapper exactly as it is.
