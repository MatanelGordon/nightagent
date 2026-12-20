# Gates: recurring prompts

Request: implement recurring prompts from the plan on a separate branch and worktree, keep
existing behavior intact, keep the code simple, cover it with unit tests, and open a PR.
Added later: a schedule whose own run is still working skips the dates that arrive meanwhile.
Added later: a command to add, list, enable and disable schedules from a terminal.
Changed later: JavaScript schedules run with Node instead of an embedded interpreter.

Run from the repository root after `make build fixtures dist`. Set `GO` to choose a toolchain.
IDs in parentheses are rows of the plan's acceptance matrix.

- [x] Every test that existed before this change still passes, unmodified
      CHECK: git diff --quiet origin/main -- $(git ls-tree --name-only origin/main | grep _test.go) && sh .plan/recurring-prompts/gates/run-tests.sh '^Test' '^TestRecurring'
      EVIDENCE: 2026-12-19, exit 0, 57 tests, the test files identical to main
- [x] Definitions are parsed strictly and bad ones name the field (F3, F4)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringDefinition'
      EVIDENCE: 2026-12-19, exit 0
- [x] Daily, weekly, cron and interval times match exact UTC instants, DST included (T1-T5)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringTime'
      EVIDENCE: 2026-12-19, exit 0
- [x] Scripts run with Node, with limits on time, memory and output and without the service's variables (J1, J2)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringScript'
      EVIDENCE: 2026-12-19, exit 0
- [x] Only safe folders are read, and a save is all or nothing across a crash (F1, F2, F5, D6)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringFiles'
      EVIDENCE: 2026-12-19, exit 0
- [x] Cursor transitions follow the plan's lifecycle table (D4, D7, J3)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringState'
      EVIDENCE: 2026-12-19, exit 0
- [x] One run per occurrence, inbox first, downtime coalesces, own overlaps are skipped, crashes do not repeat (D1-D6)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringDispatch'
      EVIDENCE: 2026-12-19, exit 0, includes a real service killed at five moments
- [x] The HTTP API enforces tags, validation, paging and redaction (A1-A4)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringAPI'
      EVIDENCE: 2026-12-19, exit 0
- [x] The schedule command adds, lists, enables and disables schedules, and refuses bad input
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringCommand'
      EVIDENCE: 2026-12-19, exit 0, 93.0% of the command file; root and the service account also tried by hand in a Linux container
- [x] Switches, folder overlap, validate, doctor and diagnostics cover recurring prompts
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurring(Config|Checks)'
      EVIDENCE: 2026-12-19, exit 0
- [x] No data races in the recurring paths
      CHECK: "${GO:-go}" test -mod=vendor -race -count=1 -run '^TestRecurring' .
      EVIDENCE: 2026-12-19, exit 0, 0 races, and none in the older tests either
- [x] The browser flow creates, edits, runs and disables schedules on desktop and phone (A1, U1, U2)
      CHECK: node scripts/e2e.cjs
      EVIDENCE: 2026-12-19, exit 0, 27 screenshots, no external requests
- [x] The module still builds with the Go version named in go.mod, with no network
      CHECK: grep -q "^go 1.21$" go.mod && CGO_ENABLED=0 GOOS=linux GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go build -mod=vendor -o /dev/null .
      EVIDENCE: 2026-12-19, exit 0, Go 1.21.1
- [x] No new dependency is vendored, and the package carries the Node programs for Linux with their license
      CHECK: git diff --quiet origin/main -- vendor go.mod go.sum LICENSES && unzip -l "dist/nightagent-$(sed -n 's/^const version = "\(.*\)"$/\1/p' config.go).zip" | awk '$4 ~ /^bin\/node-linux-(amd64|arm64)$/ && $1 > 50000000 || $4 == "LICENSES/node.txt" {n++} END {exit n != 3}'
      EVIDENCE: 2026-12-19, exit 0
