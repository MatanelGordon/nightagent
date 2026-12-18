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
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass
- [x] An HTML answer from Claude is served as a page that cannot reach the API or the network
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeHTMLPage' 2>&1 | grep -q '^--- PASS: TestClaudeHTMLPage'
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass

## Claude settings

- [x] Importing settings adds what is missing, changes nothing that is there, leaves a service with its
      own gateway or token alone, names what that service lacks, and never prints a value
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeImport' 2>&1 | grep -q '^--- PASS: TestClaudeImport'
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass
- [x] claude-setup refuses settings nobody asked for and never adds a deny for a rule the user allows
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupRefusesExtras' 2>&1 | grep -q '^--- PASS: TestClaudeSetupRefusesExtras'
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass
- [x] doctor names a settings file Claude cannot read and a certificate that is not there
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestDoctorClaudeSettings' 2>&1 | grep -q '^--- PASS: TestDoctorClaudeSettings'
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass
- [x] On the Lima VM: a fresh install, an upgrade of an edited unit and a sudo claude-setup all leave
      the real Claude CLI talking to the operator's gateway from the systemd service.
      CHECK: sh .plan/response-pages/gates/check-vm-install.sh
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass, VM nightagent-pages (Ubuntu 24.04, systemd 255)
- [x] Every other way to install, upgrade, switch accounts or uninstall keeps or reports the settings,
      and leaves a service that works and the operator's files as they are
      CHECK: sh .plan/response-pages/gates/check-install-paths.sh
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass, node:24-slim; on centos:7 only before the merge

## The app

- [x] The whole test suite passes
      CHECK: make test GO="${GO:-go}" 2>&1 | grep -q '^ok'
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass
- [x] In the browser: polling keeps focus, views do not blank, drafts survive, reports and pages open
      inside the app, nothing overflows on a phone, no external request
      CHECK: NIGHTAGENT_SCREENSHOTS="$(mktemp -d)" make e2e GO="${GO:-go}"
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass
- [x] On the Lima VM, the packaged release passes the offline smoke test and serves its pages
      CHECK: sh .plan/response-pages/gates/check-vm-app.sh
      EVIDENCE: 2026-12-18, exit 0 on the code of the sixth review pass, VM nightagent-pages (Ubuntu 24.04, systemd 255)

## After the fourth review pass

The fourth pass left four medium and seven low findings, none high. The user then asked to merge `main`
(the configurable harness) into this branch. All eleven findings were fixed on top of that merge, each
with a test or an install scenario, and a fifth pass was allowed for the result.

Kept on purpose:
- A service `settings.json` that is not valid JSON also stops the import of variables. The installer says so.
- A run folder that is a symlink is followed, and Raw output is offered for a done step with an empty
  answer. Both work this way on `main`.

## Review passes five and six

The fifth pass found one high, four medium and eleven low. All sixteen are fixed, each with a test, a browser
check or an install scenario that fails without its fix. Not covered by one: the account name of a user that is
not in /etc/passwd, and an alias that sets a gateway, which only the docs mention.

The sixth pass, two fresh reviewers on the fixed code, found nothing high. Open, with a decision pending:
- Medium: words in `harness.extra_args` are read like a script. `--disallowedTools "Read(./.env)"` counts as a
  connection of the service, and the installer copies nothing. `--import-claude` copies it anyway.
- Medium: the step page scrolls sideways on a phone when a file name has a long word without a hyphen, as on `main`.
- Low: a `claude` script that loads its gateway with `export $(cat file)` is taken for plain Claude.
- Low: the result of a connection test hides the note that a restart is needed, until the page is reloaded.
