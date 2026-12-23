# Security policy

## Reporting a vulnerability

Please report it privately, so it can be fixed before it is public. Do not open a public issue.

1. Open the **Security** tab of this repository.
2. Choose **Report a vulnerability** (GitHub's private vulnerability reporting), or go to the [report form](https://github.com/MatanelGordon/nightagent/security/advisories/new).
3. Say what you found, the version, and the steps to reproduce it. Leave real tokens and passwords out.

You get an answer through the same advisory. A fix is released as soon as it is ready, and the advisory credits you if you wish.

## Supported versions

Only the latest release gets security fixes.

## What is checked here

Every pull request to `main` runs a secret scan (gitleaks, from a workflow that GitHub runs as `main` has it, with the scanner and allowlist of `main`, not of the pull request), a Go vulnerability check (govulncheck) and CodeQL for Go and JavaScript. Dependabot proposes updates to actions and dependencies every week.

## If you find a secret in the repository

Treat it as leaked. Revoke it with its provider first, then report it as above.
