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
      EVIDENCE: 2026-12-18, exit 0 after the merge of main
- [x] An HTML answer from Claude is served as a page that cannot reach the API or the network
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeHTMLPage' 2>&1 | grep -q '^--- PASS: TestClaudeHTMLPage'
      EVIDENCE: 2026-12-18, exit 0 after the merge of main

## Claude settings

- [x] Importing settings adds what is missing, changes nothing that is there, leaves a service with its
      own gateway or token alone, names what that service lacks, and never prints a value
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeImport' 2>&1 | grep -q '^--- PASS: TestClaudeImport'
      EVIDENCE: 2026-12-18, exit 0 after the merge of main
- [x] claude-setup refuses settings nobody asked for and never adds a deny for a rule the user allows
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestClaudeSetupRefusesExtras' 2>&1 | grep -q '^--- PASS: TestClaudeSetupRefusesExtras'
      EVIDENCE: 2026-12-18, exit 0 after the merge of main
- [x] doctor names a settings file Claude cannot read and a certificate that is not there
      CHECK: make test GO="${GO:-go}" TESTARGS='-run TestDoctorClaudeSettings' 2>&1 | grep -q '^--- PASS: TestDoctorClaudeSettings'
      EVIDENCE: 2026-12-18, exit 0 after the merge of main
- [x] On the Lima VM: a fresh install, an upgrade of an edited unit and a sudo claude-setup all leave
      the real Claude CLI talking to the operator's gateway from the systemd service.
      CHECK: sh .plan/response-pages/gates/check-vm-install.sh
      EVIDENCE: 2026-12-18, exit 0 after the merge of main, VM nightagent-pages (Ubuntu 24.04, systemd 255)
- [x] Every other way to install, upgrade, switch accounts or uninstall keeps or reports the settings,
      and leaves a service that works and the operator's files as they are
      CHECK: sh .plan/response-pages/gates/check-install-paths.sh
      EVIDENCE: 2026-12-18, exit 0 after the merge of main, node:24-slim; on centos:7 only before the merge

## The app

- [x] The whole test suite passes
      CHECK: make test GO="${GO:-go}" 2>&1 | grep -q '^ok'
      EVIDENCE: 2026-12-18, exit 0 after the merge of main
- [x] In the browser: polling keeps focus, views do not blank, drafts survive, reports and pages open
      inside the app, nothing overflows on a phone, no external request
      CHECK: NIGHTAGENT_SCREENSHOTS="$(mktemp -d)" make e2e GO="${GO:-go}"
      EVIDENCE: 2026-12-18, exit 0 after the merge of main
- [x] On the Lima VM, the packaged release passes the offline smoke test and serves its pages
      CHECK: sh .plan/response-pages/gates/check-vm-app.sh
      EVIDENCE: 2026-12-18, exit 0 after the merge of main, VM nightagent-pages (Ubuntu 24.04, systemd 255)

## After the fourth review pass

The fourth pass left four medium and seven low findings, none high. The user then asked to merge `main`
(the configurable harness) into this branch. All eleven findings were fixed on top of that merge, each
with a test or an install scenario, and a fifth pass was allowed for the result.

Kept on purpose:
- A service `settings.json` that is not valid JSON also stops the import of variables. The installer says so.
- A run folder that is a symlink is followed, and Raw output is offered for a done step with an empty
  answer. Both work this way on `main`.

## Open after the fifth review pass

The fifth pass ran on 718327c. It needs production changes, so these wait for a decision. The gates above
pass, but none of them covers these cases.

High:
- A launcher that is a Node script counts as plain Claude, whatever it is called. The installer can then put
  the operator's token or gateway over the launcher's. Reproduced with the real CLI.

Medium:
- The printed `sudo chown` is wrong when the service's `settings.json` is the operator's own file, through a
  link or `CLAUDE_CONFIG_DIR`. Following it locks the operator out.
- A service `settings.json` that others can read stays readable after a token is copied into it. Reproduced.
- A gateway that only the operator's own `claude` wrapper or alias sets is not noticed. The token is copied alone.
- In Settings, the result of Test harness is lost when the view is left or saved during the test. Worked before.

Low, installer:
- The "cannot run claude by name" note appears for Codex set by a variable, and not for a block-style command.
- `--import-claude` copies to a service that runs another harness. The docs say it does not.
- A unit that names another `-config` file is judged by the default one.
- A repeated installation does not name missing `AWS_*` variables.
- A `~/.claude` folder of root stops the whole import, after "Copied" was printed.
- The documented `doctor` command can miss a `claude` outside sudo's own `PATH`.

Low, app:
- Back to a step page can land up to 210 px too high, because the log is still empty.
- A link inside a framed report can open the next view at an old scroll position.
- Clicking the menu link of the open view makes the next save jump to the top.
- Enter on Next, Previous or a viewer tab drops the keyboard focus.
- Settings stays on its error page after one failed load.
