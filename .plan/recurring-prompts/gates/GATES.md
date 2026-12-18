# Gates: recurring prompts

Request: implement recurring prompts from the plan on a separate branch and worktree, keep
existing behavior intact, keep the code simple, cover it with unit tests, and open a PR.
Added later: a schedule whose own run is still working skips the dates that arrive meanwhile.

Run from the repository root after `make build fixtures`. Set `GO` to choose a toolchain.
IDs in parentheses are rows of the plan's acceptance matrix.

- [ ] Every test that existed before this change still passes, unmodified
      CHECK: git diff --quiet 4ddbad0 -- nightagent_test.go claudesetup_test.go && sh .plan/recurring-prompts/gates/run-tests.sh '^Test([^R]|Report)'
- [ ] Definitions are parsed strictly and bad ones name the field (F3, F4)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringDefinition'
- [ ] Daily, weekly, cron and interval times match exact UTC instants, DST included (T1-T5)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringTime'
- [ ] Scripts run in an isolated, time and memory bounded child (J1, J2)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringScript'
- [ ] Only safe folders are read, and a save is all or nothing across a crash (F1, F2, F5, D6)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringFiles'
- [ ] Cursor transitions follow the plan's lifecycle table (D4, D7, J3)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringState'
- [ ] One run per occurrence, inbox first, downtime coalesces, own overlaps are skipped, crashes do not repeat (D1-D6)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringDispatch'
- [ ] The HTTP API enforces tags, validation, paging and redaction (A1-A4)
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurringAPI'
- [ ] Switches, folder overlap, validate, doctor and diagnostics cover recurring prompts
      CHECK: sh .plan/recurring-prompts/gates/run-tests.sh '^TestRecurring(Config|Checks)'
- [ ] No data races in the recurring paths
      CHECK: "${GO:-go}" test -mod=vendor -race -count=1 -run '^TestRecurring' .
- [ ] The browser flow creates, edits, runs and disables schedules on desktop and phone (A1, U1, U2)
      CHECK: node scripts/e2e.cjs
- [ ] The module still builds with the Go version named in go.mod, with no network
      CHECK: grep -q "^go 1.21$" go.mod && CGO_ENABLED=0 GOOS=linux GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go build -mod=vendor -o /dev/null .
- [ ] Every vendored dependency has its license in LICENSES
      CHECK: for name in goja regexp2 sourcemap pprof go-text; do test -s "LICENSES/$name.txt" || exit 1; done
