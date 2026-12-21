# Gates: app-logs

Written before the first change. Each box is ticked only after its CHECK ran and passed.
Run from the root of the worktree: `gate-check.sh .plan/app-logs/gates/GATES.md --timeout 900`.
The browser checks need `NIGHTAGENT_PLAYWRIGHT` to name a `playwright-core` folder.

## Both parts

- [x] Every Go test and every syntax check passes
      CHECK: make test
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] The old browser test passes
      CHECK: make e2e
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] Every part of the Logs browser tests passes
      CHECK: make e2e-logs
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] No commit of this branch carries a personal name or address (pull request 2's own commits, up to 2ab72b7, and main's squash merges, up to 418db41, are not this branch's)
      CHECK: git log --format='%an|%ae|%cn|%ce' 446aee2..HEAD ^2ab72b7 ^418db41 | grep -v '^NightAgent|noreply@nightagent.invalid|NightAgent|noreply@nightagent.invalid$' | grep . ; test $? -eq 1
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass

## Part 1: the log

- [x] Every event of the registry is caused by a test, used in code and documented, and nothing logs around it (A1, A2, F12)
      CHECK: make test-only TESTS="TestEventRegistry TestFoldKey TestEveryEvent TestEventsCovered TestEventsUsed TestNoOtherLogging TestEventDocs"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] A night writes exactly the expected records in a real file, also with a read-only log folder (A3, A6)
      CHECK: make test-only TESTS="TestNight TestServiceFiles TestNightReadOnly TestEventsTogether"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] Files rotate at size and at midnight, old ones go by age and total, the one in use stays (A4)
      CHECK: make test-only TESTS="TestEventLogRotation TestEventLogMidnight TestEventLogRemoval"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] A kill in the middle of a record loses at most that record, and the next start says unclean (A5)
      CHECK: make test-only TESTS="TestEventLogKilled TestEventLogRestart TestEventLogPrevious TestServiceStop"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] The writer and the step log are free of data races
      CHECK: make test-race TESTS="TestEventLog TestStepLog"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] Known secrets are hidden before anything is written or cut (A7, part 1)
      CHECK: make test-only TESTS="TestScrub TestLastLines"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] A level change works without a restart and step_max_mb counts from the next attempt (A20)
      CHECK: make test-only TESTS="TestLogLevel TestStepLog"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] Step output is kept for a week by default, and older settings files load unchanged (Q3, A23)
      CHECK: make test-only TESTS="TestLogSettings TestLogSettingsOldFiles" && grep -Eq '^ *step_keep_days: 7' nightagent.example.yaml
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] The unit test job also runs the race detector, under the same job name
      CHECK: grep -q 'name: Unit tests' .github/workflows/tests.yml && grep -q 'test-race' .github/workflows/tests.yml
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] docs/EVENTS.md is generated from the registry and docs/LOGS.md exists
      CHECK: make test-only TESTS="TestEventDocs" && test -s docs/LOGS.md && grep -q 'step.failed' docs/EVENTS.md
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass

## Part 2: the Logs page

- [x] The range holds exactly the rows from <= time < to, in time order, across limits and continuation (A8)
      CHECK: make test-only TESTS="TestLogRange TestLogSize"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] All four harness samples give the expected session rows (A9)
      CHECK: make test-only TESTS="TestLogDigest TestToolSamples TestFixtureNight"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] Raw lines and downloads are complete and hide secrets
      CHECK: make test-only TESTS="TestLogRaw TestLogDownload TestLogSecrets"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] The API checks every parameter, limits parallel reads and keeps the page policy (A15 server side, section 12)
      CHECK: make test-only TESTS="TestLogsAPI TestVendored TestPolicy TestStaticFiles TestChatSettings"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] One chat call stays under its token limit, streams, and never sends a secret (A16, A17, A19, A7)
      CHECK: make test-only TESTS="TestLogChat"
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] New Go files reach 85 % statement coverage
      CHECK: sh .plan/app-logs/gates/coverage.sh 85
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] The release zip 0.2.0 exists and was built from this branch's code
      CHECK: test -s release/nightagent-0.2.0.zip && ! ls release/nightagent-0.1.1.zip 2>/dev/null
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass

## Changing the code on the machine

- [x] The release carries the tools to change its own code without a network, and its offline check passed on this zip in a Linux VM: the tests of the source, a change, its rebuild and installation, and the way back
      CHECK: for f in dev.sh test.sh src/dev.sh src/test.sh; do unzip -l release/nightagent-0.2.0.zip "$f" >/dev/null || exit 1; done && grep -q "^PASS offline $(shasum -a 256 release/nightagent-0.2.0.zip | cut -c 1-12):" .plan/app-logs/gates/vm/RESULTS.md
      EVIDENCE: 2026-12-21, offline.sh in the VM on zip 322edfc8bd7f, PASS (gates/vm/RESULTS.md); red first on a zip without test.sh

## Delivery

- [x] Two review rounds ran over the whole change, and the last has no open finding of high weight
      CHECK: test -s .plan/app-logs/reviews/round1.md && test -s .plan/app-logs/reviews/round2.md && test -s .plan/app-logs/reviews/round2-verify-claude.md && test -s .plan/app-logs/reviews/round2-verify-nemotron.md && ! grep -Eiq '^\| [a-z0-9-]+ \| (CRITICAL|HIGH) \|.*\| *open' .plan/app-logs/reviews/round1.md .plan/app-logs/reviews/round2.md && ! grep -Eq '^\| [a-z0-9-]+ \| (CRITICAL|HIGH) \| *NOT FIXED' .plan/app-logs/reviews/round2-verify-*.md
      EVIDENCE: 2026-12-21, gate-check.sh over this file on the final branch, pass
- [x] The pull request is open and its check "Unit tests" passed on the last commit
      CHECK: gh pr view feat/app-logs --json state,headRefOid,statusCheckRollup --jq 'select(.state=="OPEN") | .statusCheckRollup[] | select(.name=="Unit tests") | .conclusion' | grep -qx SUCCESS
      EVIDENCE: 2026-12-21, pull request #5, "Unit tests" passed in 3m8s on ee3295d (run 50720703321); re-runs on each later commit
