"""Part of make-night.py: the day around the night. The morning and afternoon of
12-18 before the nightly run, then the recurring prompt and the hotfix after it.
"""

from night_harness import *  # noqa: F401,F403 -- the story shares one set of helpers and its state
from night_nightly import changes


# ---------------------------------------------------------------- the day before the night


def morning():
    """08:31 to 16:50: a start after a power cut, the operator sets up the night."""
    # The service stopped without a word at 16:10:31 on 12-17, just after
    # issue-triage was admitted, and the share came back slowly the next morning.
    r0 = Run("2026-12-17_1610", T("12-17 16:10:00.412"), ["prompt.md"],
             origin=origin("issue-triage", "Issue triage", revision("issue-triage"), T("12-17 16:10"), T("12-17 16:10:00.412"), "Every day at 16:10"),
             stop=T("12-18 07:30"))
    p0 = r0.steps[0]
    emit(T("12-18 08:31:07.398"), "schedule.missed", "NightAgent was not running at 17:00 on 2026-12-17, so that nightly run was left out",
         {"due_at": T("12-17 17:00"), "last_record_at": T("12-17 16:10:00.418"), "err": "NightAgent was not running at 17:00"})
    emit(T("12-18 08:31:07.412"), "service.started", "NightAgent %s listening on [::]:8080" % VERSION,
         {"version": VERSION, "mode": "serve", "address": "[::]:8080", "previous_stop": "unclean", "runs": 24})
    emit(T("12-18 08:31:07.431"), "schedule.unavailable", "Recurring prompts are off until NightAgent is restarted: open %s/scheduled/.state: input/output error" % SHARE,
         {"err": "open %s/scheduled/.state: input/output error" % SHARE})
    transition(r0, p0, "not_started", T("12-18 08:31:07.655"), "Past configured stop time", "step.not_started",
               "prompt did not start, because the stop time of the run came first", {"chain": "a", "stop_at": r0.stop, "err": "stop time reached"})
    finished(r0, T("12-18 08:31:07.656"))
    emit(T("12-18 08:31:08.120"), "log.removed", "Removed 2 old log files", {"kind": "records", "files": 2, "bytes": 6815232, "because": "age"}, src="eventlog_remove.go:56")
    old = "%s/logs/nightagent-20261116T150002.871Z.jsonl" % SHARE
    emit(T("12-18 08:31:08.121"), "log.remove_failed", "1 old log files could not be removed",
         {"kind": "records", "files": 1, "paths": [old], "err": "remove %s: permission denied" % old})
    emit(T("12-18 08:31:08.402"), "log.removed", "The output of 4 old steps was removed, 8 files after 7 days",
         {"kind": "sessions", "files": 8, "bytes": 41203118, "because": "age"}, src="steplog.go:196")

    settings(T("12-18 08:36:12.540"), [("logs.step_max_mb", 200, 5)])
    emit(T("12-18 08:44:03.118"), "model.test_failed", "The test of the model %s failed: model endpoint /v1/chat/completions returned HTTP 401: Invalid token" % MODEL,
         {"model": MODEL, "status": 401, "duration_ms": 212, "err": "model endpoint /v1/chat/completions returned HTTP 401: Invalid token"})
    settings(T("12-18 08:45:51.733"), [("report.token", "[hidden]", "[hidden]")])
    emit(T("12-18 08:46:02.904"), "model.test_passed", "The test of the model %s worked" % MODEL, {"model": MODEL, "duration_ms": 1840})

    emit(T("12-18 08:52:30.415"), "service.stopped", "NightAgent stopped", {"mode": "serve", "reason": "signal", "uptime_s": 1283})
    emit(T("12-18 08:52:31.598"), "service.started", "NightAgent %s listening on [::]:8080" % VERSION,
         {"version": VERSION, "mode": "serve", "address": "[::]:8080", "previous_stop": "clean", "runs": 24})
    state = "%s/scheduled/.state/inbox-digest.json" % SHARE
    emit(T("12-18 08:52:31.702"), "schedule.state_damaged", "The saved state of the schedule inbox-digest cannot be read, so it does not run: unexpected end of JSON input",
         {"file": state, "err": "unexpected end of JSON input"}, schedule="inbox-digest")
    emit(T("12-18 08:52:31.706"), "schedule.state_repaired", "The saved state of the schedule issue-triage did not know its run 2026-12-17_1610 and was corrected",
         {"last_run": "2026-12-17_1610", "err": "the state was older than the last run"}, schedule="issue-triage")
    emit(T("12-18 08:52:33.911"), "schedule.eval_failed", "The next date of weekly-audit could not be worked out: The script did not finish within 2s.",
         {"for": "next_run", "effect": "blocked", "code": "script_timeout", "type": "script", "revision": revision("weekly-audit"), "duration_ms": 2004,
          "err": "The script did not finish within 2s."}, schedule="weekly-audit")

    emit(T("12-18 09:02:15.330"), "run.nothing_to_start", "Nothing was started, because the inbox has no prompt to run", {"trigger": "manual"})
    # The operator runs the triage that the power cut left out.
    transition(r0, p0, "queued", T("12-18 09:05:31.208"), "Requeued by operator", "step.requeued", "prompt is queued again for a retry", {"action": "retry"})
    r0.finished, r0.stop = None, None
    p0.report = ""
    started(r0, p0, T("12-18 09:05:31.460"))
    worktree_created(r0, "a", T("12-18 09:05:32.118"))
    triage(r0, p0, T("12-18 09:05:32.300"), T("12-18 09:31:02.700"))
    done(r0, p0, T("12-18 09:31:02.700"), 2934, ["4be81d0 docs: triage the open issues of the week"], 1, "38\t0\tTRIAGE.md")
    finished(r0, T("12-18 09:31:02.912"))
    report(r0, p0, T("12-18 09:31:03.140"), T("12-18 09:32:20.508"), 3, 2600, 388)
    emit(T("12-18 09:14:40.552"), "schedule.changed", "The schedule issue-triage was disabled",
         {"change": "disabled", "revision": revision("issue-triage-off"), "type": "daily"}, schedule="issue-triage", src="recurring_dispatch.go:290")

    saves = [("09:21:04.118", "01a-tests.md", True, 1204), ("09:23:40.502", "02a-refactor.md", True, 1877), ("09:26:12.930", "03a-cleanup.md", True, 640),
             ("09:27:55.211", "01b-deps.md", True, 902), ("09:29:31.774", "02b-types.md", True, 1311), ("09:38:44.063", "03b-documentation.md", True, 2410),
             ("09:40:10.385", "01c-lint.md", True, 733), ("09:42:31.940", "02c-changelog.md", True, 815), ("09:43:50.217", "03c-api.md", True, 1642),
             ("09:45:02.661", "04c-release-notes.md", True, 1020)]
    for at, name, created, size in saves:
        emit(T("12-18 " + at), "prompt.saved", "The prompt %s was saved" % name, {"file": name, "created": created, "bytes": size})
    emit(T("12-18 09:47:20.381"), "prompt.reordered", "The prompts 02c-changelog.md and 03c-api.md changed places", {"first": "02c-changelog.md", "second": "03c-api.md"})
    emit(T("12-18 09:49:30.807"), "prompt.saved", "The prompt 03b-docs.md was saved", {"file": "03b-docs.md", "was": "03b-documentation.md", "created": False, "bytes": 2410})
    denied = "open %s/inbox/01c-lint.md: permission denied" % SHARE
    emit(T("12-18 09:53:02.440"), "request.failed", "GET /api/prompts/01c-lint.md failed: " + denied, {"method": "GET", "path": "/api/prompts/01c-lint.md", "status": 500, "err": denied})
    emit(T("12-18 09:53:40.118"), "prompt.save_failed", "The prompt 01c-lint.md could not be changed (save): " + denied, {"file": "01c-lint.md", "action": "save", "err": denied})
    emit(T("12-18 09:56:05.902"), "prompt.saved", "The prompt 01c-lint.md was saved", {"file": "01c-lint.md", "created": False, "bytes": 801})
    emit(T("12-18 09:58:30.271"), "prompt.saved", "The prompt 05a-notes.md was saved", {"file": "05a-notes.md", "created": True, "bytes": 212})
    emit(T("12-18 09:59:12.650"), "prompt.deleted", "The prompt 05a-notes.md was deleted", {"file": "05a-notes.md"})

    unsaved = "%s/scheduled/.transactions/weekly-audit.new" % SHARE
    emit(T("12-18 10:19:44.270"), "schedule.save_failed", "The schedule weekly-audit could not be saved: rename %s %s/scheduled/weekly-audit: permission denied" % (unsaved, SHARE),
         {"err": "rename %s %s/scheduled/weekly-audit: permission denied" % (unsaved, SHARE)}, schedule="weekly-audit")
    emit(T("12-18 10:24:10.118"), "schedule.evaluated", "The script of release-check gave its next date, 2026-12-21T05:00:00Z",
         {"for": "save", "next_at": T("12-21 07:00"), "duration_ms": 37, "revision": revision("release-check"), "used": True}, schedule="release-check")
    emit(T("12-18 10:24:15.402"), "schedule.changed", "The schedule release-check was added", {"change": "added", "revision": revision("release-check"), "type": "script"}, schedule="release-check")
    emit(T("12-18 10:58:20.811"), "schedule.invalid", "The entry weekly-audit copy of the scheduled folder cannot be used: Use a folder named with lowercase letters, digits and dashes.",
         {"code": "unsafe_definition", "file": "weekly-audit copy", "err": "Use a folder named with lowercase letters, digits and dashes."})
    emit(T("12-18 11:05:12.640"), "harness.test_failed", 'The test of the harness pi failed: exec: "pi": executable file not found in $PATH',
         {"harness": "pi", "duration_ms": 4, "err": 'exec: "pi": executable file not found in $PATH'})
    emit(T("12-18 11:31:40.920"), "harness.test_passed", "The test of the harness codex worked", {"harness": "codex", "duration_ms": 9412})
    emit(T("12-18 12:24:02.333"), "harness.test_passed", "The test of the harness copilot worked", {"harness": "copilot", "duration_ms": 11250})
    switch_harness(T("12-18 12:25:30.150"), "claude", "copilot")

    # A small run by hand, which the restart at 12:40 interrupts.
    r1 = Run("2026-12-18_1231", T("12-18 12:31:10.214"), ["01a-readme.md"], stop=STOP)
    p1 = r1.steps[0]
    run_started(r1, T("12-18 12:31:10.214"), "manual")
    started(r1, p1, T("12-18 12:31:10.601"))
    worktree_created(r1, "a", T("12-18 12:31:11.305"))
    readme(r1, p1)
    settings(T("12-18 12:37:02.508"), [("server.base_path", "", "/nightagent")], restart=True)
    transition(r1, p1, "queued", T("12-18 12:40:05.211"), "Interrupted by service shutdown", "step.interrupted",
               "01a-readme was interrupted by the stop of NightAgent and runs again after the start", {"attempt": 1, "err": "NightAgent stopped during the attempt"})
    emit(T("12-18 12:40:05.380"), "service.stopped", "NightAgent stopped", {"mode": "serve", "reason": "signal", "uptime_s": 13653})
    emit(T("12-18 12:40:06.052"), "service.failed", "NightAgent stopped because of an error: listen tcp 0.0.0.0:8080: bind: address already in use",
         {"phase": "start", "err": "listen tcp 0.0.0.0:8080: bind: address already in use"})
    emit(T("12-18 12:40:11.233"), "service.started", "NightAgent %s listening on [::]:8080/nightagent" % VERSION,
         {"version": VERSION, "mode": "serve", "address": "[::]:8080", "previous_stop": "failed", "runs": 25})
    emit(T("12-18 12:40:11.318"), "schedule.save_unfinished",
         "An interrupted save of the schedule weekly-audit could not be finished or cleaned up: remove %s/next.js: permission denied" % unsaved,
         {"folder": unsaved, "err": "remove %s/next.js: permission denied" % unsaved}, schedule="weekly-audit")
    started(r1, p1, T("12-18 12:40:11.622"))
    readme_again(r1, p1)
    done(r1, p1, T("12-18 12:52:40.118"), 1630, ["c03f9a2 docs: describe the cart API in the README"], 1, "24\t6\tREADME.md")
    finished(r1, T("12-18 12:52:40.369"))
    report(r1, p1, T("12-18 12:52:40.601"), T("12-18 12:53:58.442"), 3, 2100, 352)

    emit(T("12-18 14:12:09.881"), "server.problem", "The web server had an internal error: http: superfluous response.WriteHeader call from main.(*answerWriter).WriteHeader (service.go:126)",
         {"err": "http: superfluous response.WriteHeader call from main.(*answerWriter).WriteHeader (service.go:126)"})
    for at, name, size in (("15:40:22.517", "02a-refactor.md", 1990), ("16:05:47.093", "03b-docs.md", 2533), ("16:22:13.448", "04c-release-notes.md", 1088)):
        emit(T("12-18 " + at), "prompt.saved", "The prompt %s was saved" % name, {"file": name, "created": False, "bytes": size})
    emit(T("12-18 16:44:30.702"), "harness.test_passed", "The test of the harness claude worked", {"harness": "claude", "duration_ms": 8120})
    switch_harness(T("12-18 16:48:02.311"), "copilot", "claude")


# ---------------------------------------------------------------- the sessions of the day


def triage(r, p, t0, t1):
    attempt_line(r, p, t0, False)
    cwd = worktree(r.id, "a")
    sid = uid("triage", r.id)
    p.session = sid
    c = Claude(r, p, cwd)
    claude_work(c, sid, t0 + timedelta(seconds=1), t1 - timedelta(seconds=1), [
        "I'll look at the open issues in the issues folder first.",
        ("Bash", {"command": "ls issues", "description": "List open issues"}, "0409-coupon-rounding.md\n0411-empty-cart-crash.md\n0412-cart-total.md\n0415-slow-checkout.md"),
        ("Read", {"file_path": cwd + "/issues/0412-cart-total.md"}, "# Cart total is off by one cent\n\nWith three items at 0.10 the total shows 0.31."),
        ("Read", {"file_path": cwd + "/issues/0411-empty-cart-crash.md"}, "# Checkout crashes with an empty cart\n\nTypeError: Cannot read properties of undefined (reading 'price')"),
        ("Write", {"file_path": cwd + "/TRIAGE.md", "content": "# Triage\n\n1. 0411 crash, high\n2. 0412 rounding, high\n3. 0409 coupons, medium\n4. 0415 speed, low\n"}, "File created successfully at: " + cwd + "/TRIAGE.md"),
        ("Bash", {"command": "git add TRIAGE.md && git commit -m 'docs: triage the open issues of the week'", "description": "Commit the triage"}, "[night/2026-12-17_1610/chain-a 4be81d0] docs: triage the open issues of the week\n 1 file changed, 38 insertions(+)"),
    ], "## Summary\n\nTriaged four open issues into TRIAGE.md, ordered by impact: the empty-cart crash and the cent rounding first.", 9, 0.4120)
    p.start_commit = sha("start", r.id)


def readme(r, p):
    cwd = worktree(r.id, "a")
    sid = uid("readme", r.id)
    p.session = sid
    t0 = T("12-18 12:31:12.402")
    attempt_line(r, p, t0, False)
    c = Copilot(r, p, cwd)
    c.start(t0 + timedelta(seconds=1), sid, NOTE + "\n\nDescribe the public API of src/cart.js in README.md.")
    c.bash(T("12-18 12:31:31.118"), sid, "sed -n '1,60p' README.md", "# Shop\n\nA small shop for the tests of the team.\n\n## Run\n\nnpm start")
    c.bash(T("12-18 12:33:02.640"), sid, "grep -n 'export' src/cart.js", "3:export function addItem(cart, item) {\n19:export function total(cart) {\n41:export function clear(cart) {")
    c.say(T("12-18 12:36:40.007"), sid, "I have the three exported functions. Next I write the section for the README.")
    steplog(r, p, T("12-18 12:40:05.240"), "[NightAgent] context canceled")
    p.start_commit = sha("start", r.id)


def readme_again(r, p):
    cwd = worktree(r.id, "a")
    sid = p.session
    t0 = T("12-18 12:40:12.050")
    attempt_line(r, p, t0, True)
    c = Copilot(r, p, cwd)
    c.turn = 3
    c.start(t0 + timedelta(seconds=1), sid, "Continue where you stopped. The service was restarted.", resume=True)
    c.bash(T("12-18 12:42:20.311"), sid, "git diff --stat", "")
    c.bash(T("12-18 12:47:58.902"), sid, "git add README.md && git commit -m 'docs: describe the cart API in the README'",
           "[night/2026-12-18_1231/chain-a c03f9a2] docs: describe the cart API in the README\n 1 file changed, 24 insertions(+), 6 deletions(-)")
    c.say(T("12-18 12:52:31.440"), sid, "## Summary\n\nREADME.md now has an API section for addItem, total and clear, with one example each.")
    c.end(T("12-18 12:52:39.870"), sid, 748, 24, 6, ["README.md"])


# ---------------------------------------------------------------- after the night


def deps_update():
    """The recurring prompt that waited for the night, filled the share, and stopped the work."""
    due = T("12-18 22:00")
    r = Run("2026-12-18_2320", T("12-18 23:20:10.611"), ["prompt.md"],
            origin=origin("deps-update", "Dependency update", revision("deps-update"), due, T("12-18 23:20:10.611"), "Cron 0 0,22 * * *"), stop=STOP)
    p = r.steps[0]
    emit(T("12-18 23:20:10.402"), "schedule.triggered", "The recurring prompt deps-update starts its run of 2026-12-18T20:00:00Z",
         {"kind": "recurring", "due_at": due, "late_s": 4810, "revision": revision("deps-update")}, schedule="deps-update", src="recurring_dispatch.go:526")
    run_started(r, T("12-18 23:20:10.611"), "recurring", schedule="deps-update")
    emit(T("12-18 23:20:10.702"), "worktree.cleaned", "3 old worktrees were removed", {"removed": 3})
    kept = [{"path": worktree("2026-12-10_1700", c), "git": "worktree",
             "err": "git worktree: exit status 128: fatal: '%s' contains modified or untracked files, use --force to delete it" % worktree("2026-12-10_1700", c)} for c in ("b", "c")]
    emit(T("12-18 23:20:10.703"), "worktree.kept", "2 old worktrees could not be removed", {"count": 2, "kept": kept, "err": kept[0]["err"]})
    started(r, p, T("12-18 23:20:10.904"))
    worktree_created(r, "a", T("12-18 23:20:11.512"))
    p.start_commit = sha("start", r.id)
    x = Codex(r, p)
    thread = uid("deps-update")
    p.session = thread
    attempt_line(r, p, T("12-18 23:20:11.730"), False)
    x.start(T("12-18 23:20:12.402"), thread)
    x.reasoning(T("12-18 23:20:19.118"), "**Checking which dependencies are behind**")
    x.command(T("12-18 23:20:25.330"), "npm outdated", "Package  Current  Wanted  Latest\neslint    9.16.0  9.17.0  9.17.0\nexpress   4.21.1  4.21.2  4.21.2\n", 1)
    x.command(T("12-18 23:22:40.207"), "npm install eslint@9.17.0 express@4.21.2", "changed 9 packages, and audited 214 packages in 4s\n\nfound 0 vulnerabilities\n", 0, gap=7)
    x.command(T("12-18 23:31:02.911"), "npm test", "> shop@1.4.0 test\n> node --test\n\n# tests 14\n# pass 14\n# fail 0\n", 0, gap=12)
    x.command(T("12-18 23:44:51.640"), "git commit -am \"chore: update eslint and express\"", "[night/2026-12-18_2320/chain-a 8d13c70] chore: update eslint and express\n 2 files changed, 22 insertions(+), 19 deletions(-)\n", 0)
    item = x.next_id()
    line = "/bin/bash -lc 'npm ls --all --json'"
    x.put(T("12-18 23:51:02.118"), {"type": "item.started", "item": {"id": item, "type": "command_execution", "command": line, "aggregated_output": "", "exit_code": None, "status": "in_progress"}})
    # Its result is one line of 6 MB, more than the 5 MB this attempt may add.
    steplog(r, p, T("12-18 23:51:07.201"), "[NightAgent] This attempt reached the limit of 5 MB for its output, so the rest of it is not stored.")
    emit(T("12-18 23:51:07.204"), "step.log_full", "prompt reached the limit of 5 MB for the output of one attempt, so the rest of it is not stored",
         {"limit_mb": 5, "err": "limit of 5 MB reached"}, run=r.id, step=p.name)
    emit(T("12-19 00:00:00.214"), "schedule.skipped", "The date 2026-12-18T22:00:00Z of deps-update was left out, because its run %s was still working" % r.id,
         {"due_at": T("12-19 00:00"), "previous_run": r.id}, schedule="deps-update")
    end = T("12-19 00:38:44.312")
    p.output = {"state": "cut", "at": go_time(end, utc=True)[:-1] + sha("cut", n=6).translate(str.maketrans("abcdef", "123456")) + "Z", "limit_mb": 5}
    done(r, p, end, 2988, ["8d13c70 chore: update eslint and express"], 2, "2\t2\tpackage.json\n20\t17\tpackage-lock.json")
    finished(r, T("12-19 00:38:44.611"))
    cut = "the session was cut at its limit of 5 MB per attempt"
    report(r, p, T("12-19 00:38:44.802"), T("12-19 00:40:12.106"), 4, 2800, 501, missing=["session_cut"], why=cut)
    state = "%s/results/%s/.state/run.json" % (SHARE, r.id)
    emit(T("12-19 00:40:12.207"), "run.state_failed", "The state of run %s could not be saved, so NightAgent starts no more work until it is restarted" % r.id,
         {"file": state, "err": "save %s: write: no space left on device" % state}, run=r.id)
    index = "%s/responses/%s/index.html" % (SHARE, r.id)
    journal_only(emit(T("12-19 00:40:12.214"), "run.overview_failed", "The overview page of run %s could not be written" % r.id,
                      {"file": index, "err": "save %s: write: no space left on device" % index}, run=r.id))
    # In the morning the operator frees space, then restarts as the hint says.
    emit(T("12-19 07:05:21.233"), "log.write_resumed", "The log can be written again; 1 records are only in the system journal",
         {"missed": 1, "since_at": T("12-19 00:40:12.214"), "err": "write %s/logs/nightagent-20261218T220000.214Z.jsonl: no space left on device" % SHARE})
    emit(T("12-19 07:12:03.518"), "service.stopped", "NightAgent stopped", {"mode": "serve", "reason": "signal", "uptime_s": 66712})
    p.report = "queued"
    emit(T("12-19 07:12:04.790"), "run.recovered", "Run %s was interrupted by a stop, and 0 steps and 1 reports are queued again" % r.id,
         {"reports": ["prompt.md"], "err": "the service stopped during the run"}, run=r.id)
    emit(T("12-19 07:12:04.812"), "service.started", "NightAgent %s listening on [::]:8080/nightagent" % VERSION,
         {"version": VERSION, "mode": "serve", "address": "[::]:8080", "previous_stop": "clean", "runs": 27})
    report(r, p, T("12-19 07:12:05.330"), T("12-19 07:13:31.604"), 4, 2850, 498, missing=["session_cut"], why=cut, debug=True)


MORNING = ["/nightagent/api/runs", "/nightagent/api/runs/2026-12-18_2320", "/nightagent/api/runs/2026-12-18_1700/02a-refactor.md",
           "/nightagent/api/runs/2026-12-18_1700", "/nightagent/api/settings", "/nightagent/api/prompts", "/nightagent/api/runs/2026-12-19_0724"]


def hotfix():
    """A run by hand just before the stop time, with pi."""
    switch_harness(T("12-19 07:20:15.402"), "codex", "pi")
    request(T("12-19 07:20:15.440"), "PUT", "/nightagent/api/settings", 200, 41)
    r = Run("2026-12-19_0724", T("12-19 07:24:31.207"), ["01a-hotfix.md", "01b-notes.md"], stop=STOP)
    a, b = r.steps
    run_started(r, T("12-19 07:24:31.207"), "manual")
    request(T("12-19 07:24:31.251"), "POST", "/nightagent/api/runs", 201, 62)
    started(r, a, T("12-19 07:24:31.502"))
    started(r, b, T("12-19 07:24:31.503"))
    for i, chain in enumerate("ab"):
        git(T("12-19 07:24:31.911") + timedelta(milliseconds=207 * i), "worktree", 176 + 9 * i)
        worktree_created(r, chain, T("12-19 07:24:32.104") + timedelta(milliseconds=207 * i))
        git(T("12-19 07:24:32.150") + timedelta(milliseconds=207 * i), "rev-parse", 6)
    a.start_commit, b.start_commit = sha("start", r.id, "a"), sha("start", r.id, "b")
    notes_pi = Pi(r, b, worktree(r.id, "b"))
    b.session = uid("hotfix-notes")
    attempt_line(r, b, T("12-19 07:24:32.840"), False)
    notes_pi.start(T("12-19 07:24:33.502"), b.session, "Write the notes of the morning stand-up into NOTES.md.")
    transition(r, b, "canceled", T("12-19 07:24:50.118"), "Canceled by operator", "step.canceled", "01b-notes was canceled by the operator", {"was": "running"})
    request(T("12-19 07:24:50.151"), "POST", "/nightagent/api/runs/2026-12-19_0724/01b-notes.md/cancel", 200, 33)
    steplog(r, b, T("12-19 07:24:50.180"), "[NightAgent] context canceled")
    changes(r, b, T("12-19 07:24:50.211"), 2)
    b.report = "queued"
    report(r, b, T("12-19 07:24:50.402"), T("12-19 07:25:31.007"), 3, 1702, 231, debug=True)

    cwd = worktree(r.id, "a")
    pi = Pi(r, a, cwd)
    a.session = uid("hotfix")
    attempt_line(r, a, T("12-19 07:24:32.710"), False)
    pi.start(T("12-19 07:24:33.408"), a.session, "Checkout crashes with an empty cart (issue 0411). Fix it with a test.")
    pi.tool(T("12-19 07:24:41.230"), "bash", {"command": "node -e \"require('./src/checkout').checkout({ items: [] })\""},
            "TypeError: Cannot read properties of undefined (reading 'price')\n    at checkout (src/checkout.js:9:27)", True)
    pi.tool(T("12-19 07:26:02.911"), "edit", {"path": "src/checkout.js", "oldText": "const first = cart.items[0].price;", "newText": "if (cart.items.length === 0) return { total: 0, items: [] };\n  const first = cart.items[0].price;"},
            "Successfully replaced text in src/checkout.js.")
    pi.tool(T("12-19 07:29:40.118"), "bash", {"command": "npm test"}, "> shop@1.4.0 test\n> node --test\n\n# tests 15\n# pass 15\n# fail 0", gap=11)
    pi.tool(T("12-19 07:31:55.602"), "bash", {"command": "git commit -am 'fix: checkout with an empty cart'"},
            "[night/2026-12-19_0724/chain-a b7e2c19] fix: checkout with an empty cart\n 1 file changed, 2 insertions(+)")
    pi.say(T("12-19 07:32:58.330"), "## Summary\n\ncheckout() returns an empty order for an empty cart instead of crashing (issue 0411).")
    pi.end(T("12-19 07:33:01.940"))
    changes(r, a, T("12-19 07:33:01.982"), 3)
    done(r, a, T("12-19 07:33:02.412"), 1188, ["b7e2c19 fix: checkout with an empty cart"], 1, "2\t0\tsrc/checkout.js")
    finished(r, T("12-19 07:33:02.705"))
    report(r, a, T("12-19 07:33:03.004"), T("12-19 07:34:20.218"), 3, 2207, 290, debug=True)
    return r


def report_again(r):
    p = r.step("03b-docs.md")
    p.report = "queued"
    emit(T("12-19 07:40:12.602"), "report.requeued", "The operator asked for a new report of 03b-docs", run=r.id, step=p.name)
    request(T("12-19 07:40:12.640"), "POST", "/nightagent/api/runs/2026-12-18_1700/03b-docs.md/report", 200, 28)
