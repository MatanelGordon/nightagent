"""Part of make-night.py: the nightly run of 12-18, ten steps in three chains.
"""

from night_harness import *  # noqa: F401,F403 -- the story shares one set of helpers and its state


# ---------------------------------------------------------------- the night

NIGHT_STEPS = ["01a-tests.md", "01b-deps.md", "01c-lint.md", "02a-refactor.md", "02b-types.md", "02c-api.md",
               "03a-cleanup.md", "03b-docs.md", "03c-changelog.md", "04c-release-notes.md"]
BROWSING = ["/nightagent/api/prompts", "/nightagent/api/runs/2026-12-18_1700", "/nightagent/api/settings", "/nightagent/api/schedules",
            "/nightagent/api/runs/2026-12-18_1700/01a-tests.md", "/nightagent/api/runs/2026-12-18_1700/01b-deps.md", "/nightagent/api/runs"]


def debug_window(start, stop, paths, quiet, pace):
    """The operator turns on debug to watch, browses the pages, and turns it off again.
    quiet are (from, to) when no page was asked for."""
    DEBUG.append((start, stop))
    settings(start, [("logs.level", "info", "debug")])
    request(start + timedelta(milliseconds=9), "PUT", "/nightagent/api/settings", 200, 31)
    t, i = start + timedelta(seconds=27, milliseconds=715), 0
    while t < stop - timedelta(seconds=20):
        if not any(a <= t <= b for a, b in quiet):
            request(t, "GET", paths[(i * 5 + i // 3) % len(paths)], 200, 4 + (i * 7) % 23)
        i += 1
        t += timedelta(seconds=pace + (i * 13) % 17, milliseconds=(i * 211) % 1000)
    settings(stop, [("logs.level", "debug", "info")])


def nightly():
    r = Run("2026-12-18_1700", T("12-18 17:00:03.391"), NIGHT_STEPS, stop=STOP)
    s = r.step
    # The share stalls for a few seconds at 17:00.
    emit(T("12-18 17:00:01.402"), "schedule.suspended", "Recurring prompts are suspended. The scheduled folder cannot be read. open %s/scheduled: input/output error" % SHARE,
         {"reason": "folder", "err": "open %s/scheduled: input/output error" % SHARE})
    emit(T("12-18 17:00:03.214"), "schedule.triggered", "The nightly run of 17:00 starts", {"kind": "nightly", "due_at": T("12-18 17:00"), "late_s": 3})
    run_started(r, T("12-18 17:00:03.391"), "schedule")
    index = "%s/responses/%s/index.html" % (SHARE, r.id)
    emit(T("12-18 17:00:03.399"), "run.overview_failed", "The overview page of run %s could not be written" % r.id,
         {"file": index, "err": "save %s: write: input/output error" % index}, run=r.id)
    inbox = "%s/inbox/04c-release-notes.md" % SHARE
    emit(T("12-18 17:00:03.402"), "prompt.kept", "04c-release-notes.md stayed in the inbox, so it runs again next time",
         {"file": "04c-release-notes.md", "why": "unreadable", "err": "read %s: input/output error" % inbox}, run=r.id)
    marker = "%s/results/.last-schedule" % SHARE
    emit(T("12-18 17:00:03.405"), "schedule.state_failed", "NightAgent could not read or write when the nightly run was last started",
         {"file": marker, "err": "save %s: write: input/output error" % marker})
    for i, chain in enumerate(("a", "b")):
        p = s("01%s-%s.md" % (chain, "tests" if chain == "a" else "deps"))
        started(r, p, T("12-18 17:00:03.661") + timedelta(milliseconds=i))
        git(T("12-18 17:00:03.902") + timedelta(milliseconds=230 * i), "worktree", 188 + 21 * i)
        worktree_created(r, chain, T("12-18 17:00:04.093") + timedelta(milliseconds=230 * i))
        git(T("12-18 17:00:04.111") + timedelta(milliseconds=230 * i), "rev-parse", 6)
        p.start_commit = sha("start", r.id, chain)
    emit(T("12-18 17:00:06.512"), "schedule.resumed", "Recurring prompts start again", {"suspended_s": 5})

    tests(r, s("01a-tests.md"))
    deps(r, s("01b-deps.md"))
    p = s("02b-types.md")
    started(r, p, T("12-18 17:24:50.312"))
    git(T("12-18 17:24:50.902"), "rev-parse", 7)
    p.start_commit = sha("start", r.id, "b2")
    report(r, s("01b-deps.md"), T("12-18 17:24:50.520"), T("12-18 17:26:12.077"), 5, 2600, 402, debug=True)
    p = s("02a-refactor.md")
    started(r, p, T("12-18 17:41:27.640"))
    git(T("12-18 17:41:28.204"), "rev-parse", 6)
    p.start_commit = sha("start", r.id, "a2")
    report(r, s("01a-tests.md"), T("12-18 17:41:27.811"), T("12-18 17:42:51.302"), 5, 2900, 455, debug=True)
    debug_window(T("12-18 16:50:12.402"), T("12-18 17:45:30.210"), BROWSING, [(T("12-18 16:59:58"), T("12-18 17:00:07"))], 19)  # the share stalled

    types(r, s("02b-types.md"))
    p = s("03b-docs.md")
    started(r, p, T("12-18 18:03:31.502"))
    report(r, s("02b-types.md"), T("12-18 18:03:31.720"), T("12-18 18:05:02.946"), 3, 2400, 377)
    refactor(r, s("02a-refactor.md"))
    emit(T("12-18 18:30:44.118"), "run.not_started", "The run was not started, because another run is active",
         {"trigger": "manual", "reason": "run_active", "err": "a run is already active"})
    transition(r, s("03a-cleanup.md"), "skipped", T("12-18 19:22:05.702"), "Earlier step in this chain failed or was canceled", "step.skipped",
               "03a-cleanup was skipped, because 02a-refactor did not finish", {"chain": "a", "because": "02a-refactor.md"})
    p = s("01c-lint.md")
    started(r, p, T("12-18 19:22:05.703"))
    worktree_created(r, "c", T("12-18 19:22:06.311"))
    p.start_commit = sha("start", r.id, "c")
    report(r, s("02a-refactor.md"), T("12-18 19:22:06.020"), T("12-18 19:24:40.550"), 4, 2900, 512)
    docs(r, s("03b-docs.md"))
    report(r, s("03b-docs.md"), T("12-18 19:55:32.210"), T("12-18 19:57:20.880"), 4, 2950, 698, missing=["summary"],
           why="the model did not give the summary in its form, so the report shows the plain text")
    lint(r, s("01c-lint.md"))
    p = s("02c-api.md")
    started(r, p, T("12-18 19:58:40.412"))
    report(r, s("01c-lint.md"), T("12-18 19:58:40.630"), T("12-18 19:59:55.204"), 3, 2654, 341)
    emit(T("12-18 20:14:02.710"), "run.paused", "The operator paused run " + r.id, run=r.id)
    r.paused = True
    emit(T("12-18 20:16:40.105"), "run.resumed", "The operator resumed run " + r.id, run=r.id)
    r.paused = False
    api(r, s("02c-api.md"))
    switch_harness(T("12-18 21:06:30.604"), "claude", "codex")
    p = s("03c-changelog.md")
    started(r, p, T("12-18 21:09:58.412"))
    model_down(r, s("02c-api.md"))
    changelog(r, s("03c-changelog.md"))
    p = s("04c-release-notes.md")
    started(r, p, T("12-18 21:52:20.711"))
    report(r, s("03c-changelog.md"), T("12-18 21:52:20.930"), T("12-18 21:53:41.118"), 3, 2300, 366)
    emit(T("12-18 22:00:00.104"), "schedule.waiting", "The schedule deps-update is due and waits for the run " + r.id,
         {"due_at": T("12-18 22:00"), "active_run": r.id}, schedule="deps-update")
    notes(r, s("04c-release-notes.md"))
    finished(r, T("12-18 23:20:10.204"))
    report(r, s("04c-release-notes.md"), T("12-18 23:20:10.310"), T("12-18 23:21:31.009"), 3, 2400, 401)
    return r


def model_down(r, p):
    """The model server answers 503 for half an hour; report.failed folds."""
    err = "model endpoint /v1/chat/completions returned HTTP 503: Service Unavailable"
    failures = [T("12-18 21:10:12.402"), T("12-18 21:15:12.908"), T("12-18 21:20:13.311"), T("12-18 21:25:13.802"),
                T("12-18 21:30:14.207"), T("12-18 21:35:14.713"), T("12-18 21:40:15.104")]
    first, counted = None, []
    for i, t in enumerate(failures):
        retry = t + timedelta(minutes=5)
        p.report, p.report_next = "queued", retry
        record = emit(t, "report.failed", "The report of 02c-api failed and is tried again at %s: %s" % (clock(retry), err),
                      {"retry_at": retry, "calls": 2 if i == 0 else 1, "status": 503, "err": err}, run=r.id, step=p.name)
        if first is not None and t - first < timedelta(minutes=10):
            record["missed"] = True  # counted, not written
            counted.append(record)
            continue
        if counted:
            # The ten minutes are over: the latest repeat first, then this one.
            fold_summary(t, counted[-1], len(counted), counted[0]["time"], counted[-1]["time"])
            record["seq"] = len(RECORDS)
            RECORDS.remove(record)
            RECORDS.append(record)
        first, counted = t, []
    report(r, p, T("12-18 21:45:15.310"), T("12-18 21:46:40.512"), 4, 2700, 466)


# ---------------------------------------------------------------- the sessions of the night

LIMIT_ERR = "success\nYou've hit your 5-hour limit · resets 5:10pm (Asia/Jerusalem)\n429\n\"usage_limit_reached\""
LIMIT_REPORTED = "the harness reported: You've hit your 5-hour limit · resets 5:10pm (Asia/Jerusalem)"


def changes(r, p, t, count):
    """The Git commands that read what an attempt changed: log, and diff twice when there is a diff."""
    for i, command in enumerate(["log", "diff", "diff"][:count]):
        git(t + timedelta(milliseconds=90 * i), command, 9 + 5 * i)


def wait(r, p, t, retry_at_minutes=5):
    p.waits += 1
    p.next = t + timedelta(minutes=retry_at_minutes)
    transition(r, p, "waiting_for_budget", t, "Provider limit reached", "step.waiting",
               "%s hit a usage limit and tries again at %s" % (p.title(), clock(p.next)),
               {"exit_code": 1, "waits": p.waits, "retry_at": p.next, "err": LIMIT_ERR})


def tests(r, p):
    cwd = worktree(r.id, "a")
    c = Claude(r, p, cwd)
    first, second = uid("tests", 1), uid("tests", 2)
    attempt_line(r, p, T("12-18 17:00:04.305"), False)
    p.session = first
    c.limit(T("12-18 17:00:05.611"), first, "5:10pm")
    steplog(r, p, T("12-18 17:00:06.140"), "[NightAgent] " + LIMIT_REPORTED)
    changes(r, p, T("12-18 17:00:06.402"), 2)
    wait(r, p, T("12-18 17:00:06.911"))
    started(r, p, T("12-18 17:05:07.104"))
    attempt_line(r, p, T("12-18 17:05:07.890"), True)
    steplog(r, p, T("12-18 17:05:08.402"), "[stderr] No conversation found with session ID: " + first)
    steplog(r, p, T("12-18 17:05:08.415"), "[NightAgent] Previous session is unavailable. Starting fresh.")
    emit(T("12-18 17:05:08.420"), "step.session_lost", "01a-tests lost its saved session and starts over", {"harness": "claude", "err": "exit status 1"}, run=r.id, step=p.name)
    p.session = second
    c.limit(T("12-18 17:05:09.007"), second, "5:10pm")
    steplog(r, p, T("12-18 17:05:09.580"), "[NightAgent] " + LIMIT_REPORTED)
    changes(r, p, T("12-18 17:05:09.811"), 2)
    wait(r, p, T("12-18 17:05:10.302"))
    started(r, p, T("12-18 17:10:10.511"))
    attempt_line(r, p, T("12-18 17:10:11.240"), True)
    cart = "export function total(items) {\n  return items.reduce((sum, item) => sum + item.price * item.quantity, 0);\n}"
    claude_work(c, second, T("12-18 17:10:12.100"), T("12-18 17:41:26.402"), [
        "I'll read the cart module and the tests that exist.",
        ("Read", {"file_path": cwd + "/src/cart.js"}, cart),
        ("Bash", {"command": "ls src", "description": "List the sources"}, "api\ncart.js\ncheckout.js\ncheckout.test.js\nindex.js"),
        ("Bash", {"command": "npm test", "description": "Run the tests"}, "> shop@1.4.0 test\n> node --test\n\n# tests 6\n# pass 6\n# fail 0"),
        "src/cart.js has no tests. total() also adds cents as floats, which explains issue 0412.",
        ("Edit", {"file_path": cwd + "/src/cart.js", "old_string": "return items.reduce((sum, item) => sum + item.price * item.quantity, 0);",
                  "new_string": "return Math.round(items.reduce((sum, item) => sum + item.price * item.quantity * 100, 0)) / 100;"},
         "The file %s/src/cart.js has been updated successfully." % cwd),
        ("Write", {"file_path": cwd + "/src/cart.test.js", "content": "import test from 'node:test';\nimport assert from 'node:assert';\nimport { total } from './cart.js';\n\ntest('three items at 0.10', () => assert.equal(total([{ price: 0.1, quantity: 3 }]), 0.3));\n"},
         "File created successfully at: %s/src/cart.test.js" % cwd),
        ("Bash", {"command": "npm test", "description": "Run the tests"}, "> shop@1.4.0 test\n> node --test\n\n# tests 14\n# pass 14\n# fail 0"),
        ("Bash", {"command": "git add src/cart.js src/cart.test.js && git commit -m 'test: cover cart totals and fix rounding'", "description": "Commit"},
         "[night/2026-12-18_1700/chain-a 5d2e7a1] test: cover cart totals and fix rounding\n 2 files changed, 61 insertions(+), 2 deletions(-)"),
    ], "## Summary\n\nAdded src/cart.test.js with eight cases for total() and fixed the rounding in src/cart.js (issue 0412). All 14 tests pass.", 23, 1.8830)
    changes(r, p, T("12-18 17:41:26.912"), 3)
    done(r, p, T("12-18 17:41:27.205"), 1834, ["5d2e7a1 test: cover cart totals and fix rounding"], 2, "3\t2\tsrc/cart.js\n58\t0\tsrc/cart.test.js")


def deps(r, p):
    cwd = worktree(r.id, "b")
    c = Claude(r, p, cwd)
    sid = uid("deps")
    p.session = sid
    attempt_line(r, p, T("12-18 17:00:04.401"), False)
    before = len(LOGS[(r.id, p.name)])
    claude_work(c, sid, T("12-18 17:00:05.302"), T("12-18 17:24:48.900"), [
        "I'll check which packages are out of date.",
        ("Bash", {"command": "npm outdated", "description": "List outdated packages"},
         "Exit code 1\nPackage  Current  Wanted  Latest  Location\nexpress   4.19.2  4.21.2  4.21.2  node_modules/express\nlodash   4.17.20  4.17.21  4.17.21  node_modules/lodash", True),
        ("Bash", {"command": "npm install express@4.21.2 lodash@4.17.21", "description": "Update"}, "changed 2 packages, and audited 214 packages in 3s\n\nfound 0 vulnerabilities"),
        ("Bash", {"command": "npm test", "description": "Run the tests"}, "> shop@1.4.0 test\n> node --test\n\n# tests 6\n# pass 6\n# fail 0"),
        ("Bash", {"command": "git commit -am 'chore: update express and lodash'", "description": "Commit"},
         "[night/2026-12-18_1700/chain-b e19c4b0] chore: update express and lodash\n 2 files changed, 40 insertions(+), 33 deletions(-)"),
    ], "## Summary\n\nUpdated express to 4.21.2 and lodash to 4.17.21. The tests pass.", 11, 0.6210)
    # The share stalled while the first three lines came: they are lost.
    del LOGS[(r.id, p.name)][before:before + 3]
    changes(r, p, T("12-18 17:24:49.512"), 3)
    log = "%s/results/%s/.state/%s.log" % (SHARE, r.id, p.name)
    emit(T("12-18 17:24:49.904"), "step.log_failed", "3 lines of 01b-deps could not be written, so its session is incomplete",
         {"file": log, "lost_lines": 3, "err": "write %s: input/output error" % log}, run=r.id, step=p.name)
    done(r, p, T("12-18 17:24:50.031"), 1210, ["e19c4b0 chore: update express and lodash"], 2, "2\t2\tpackage.json\n38\t31\tpackage-lock.json")


def types(r, p):
    cwd = worktree(r.id, "b")
    c = Claude(r, p, cwd)
    sid = uid("types")
    p.session = sid
    attempt_line(r, p, T("12-18 17:24:51.206"), False)
    claude_work(c, sid, T("12-18 17:24:52.010"), T("12-18 18:03:29.700"), [
        "I'll let TypeScript check the JavaScript sources first.",
        ("Bash", {"command": "npx tsc --noEmit -p jsconfig.json", "description": "Check types"},
         "Exit code 2\nsrc/checkout.js(14,22): error TS2339: Property 'total' does not exist on type 'Cart'.", True),
        ("Write", {"file_path": cwd + "/src/types.d.ts", "content": "export interface Item { price: number; quantity: number }\nexport interface Cart { items: Item[]; total(): number }\n"},
         "File created successfully at: %s/src/types.d.ts" % cwd),
        ("Bash", {"command": "npx tsc --noEmit -p jsconfig.json", "description": "Check types"}, ""),
        ("Bash", {"command": "git add -A && git commit -m 'chore: add types for the cart'", "description": "Commit"},
         "[night/2026-12-18_1700/chain-b 77f0d13] chore: add types for the cart\n 2 files changed, 14 insertions(+), 1 deletion(-)"),
    ], "## Summary\n\nAdded src/types.d.ts for the cart and fixed the one type error in src/checkout.js.", 9, 0.5480)
    bad = sha("broken", r.id)
    emit(T("12-18 18:03:30.904"), "step.diff_failed", "The commits or the diff of 02b-types could not be read or saved; its answer is not affected",
         {"command": "log", "err": "git log: exit status 128: error: Could not read %s\nfatal: revision walk setup failed" % bad}, run=r.id, step=p.name)
    done(r, p, T("12-18 18:03:31.108"), 2410, [], 2, "13\t0\tsrc/types.d.ts\n1\t1\tsrc/checkout.js")


def refactor(r, p):
    cwd = worktree(r.id, "a")
    c = Claude(r, p, cwd)
    sid = uid("refactor")
    p.session = sid
    missing = ("Exit code 1\n> shop@1.4.0 test\n> node --test\n\nnode:internal/modules/cjs/loader:1228\n  throw err;\n  ^\n\n"
               "Error: Cannot find module './legacy-cart'\nRequire stack:\n- %s/src/checkout.js\n- %s/src/checkout.test.js\n\n# tests 1\n# pass 0\n# fail 1" % (cwd, cwd))
    attempts = [(T("12-18 17:41:28.502"), T("12-18 18:09:01.902"), T("12-18 18:09:02.410")),
                (T("12-18 18:09:18.330"), T("12-18 18:37:39.805"), T("12-18 18:37:40.208")),
                (T("12-18 18:38:11.120"), T("12-18 19:00:55.211"), T("12-18 19:00:55.604")),
                (T("12-18 19:01:56.502"), T("12-18 19:22:04.930"), T("12-18 19:22:05.404"))]
    work = [
        ["I'll move the cart logic out of src/checkout.js as the prompt asks.",
         ("Read", {"file_path": cwd + "/src/checkout.js"}, "const legacy = require('./legacy-cart');\nconst { total } = require('./cart');"),
         ("Edit", {"file_path": cwd + "/src/checkout.js", "old_string": "const { total } = require('./cart');", "new_string": "const cart = require('./cart');"},
          "The file %s/src/checkout.js has been updated successfully." % cwd),
         ("Bash", {"command": "npm test", "description": "Run the tests"}, missing, True),
         ("Bash", {"command": "grep -rn \"legacy-cart\" src", "description": "Find the old module"},
          "src/checkout.js:1:const legacy = require('./legacy-cart');\nsrc/checkout.test.js:4:const legacy = require('./legacy-cart');"),
         ("Bash", {"command": "git log --oneline -1 -- src/legacy-cart.js", "description": "When it went"}, "a91c3e2 chore: remove the old cart")],
        ["The module ./legacy-cart was removed in a91c3e2, but two files still load it.",
         ("Edit", {"file_path": cwd + "/src/checkout.js", "old_string": "const legacy = require('./legacy-cart');\n", "new_string": ""},
          "The file %s/src/checkout.js has been updated successfully." % cwd),
         ("Bash", {"command": "npm test", "description": "Run the tests"}, missing, True)],
        ["src/checkout.test.js still needs the old module for its fixtures.",
         ("Read", {"file_path": cwd + "/src/checkout.test.js"}, "const legacy = require('./legacy-cart');\nconst fixture = legacy.sampleCart();"),
         ("Bash", {"command": "git show a91c3e2^:src/legacy-cart.js | head -20", "description": "Look at the old module"}, "module.exports = { sampleCart, migrate };"),
         ("Bash", {"command": "npm test", "description": "Run the tests"}, missing, True)],
        ["I cannot restore src/legacy-cart.js without undoing a91c3e2, which the prompt forbids.",
         ("Bash", {"command": "npm test", "description": "Run the tests"}, missing, True),
         ("Bash", {"command": "npm test", "description": "Run the tests"}, missing, True)],
    ]
    for i, (t0, t1, end) in enumerate(attempts):
        if i:
            started(r, p, t0 - timedelta(milliseconds=700))
        attempt_line(r, p, t0, i > 0)
        actions = [lambda t: c.init(t, sid)]
        for tool in work[i]:
            if isinstance(tool, str):
                actions.append(lambda t, text=tool: c.text(t, sid, text))
            else:
                actions.append(lambda t, tool=tool: c.tool(t, sid, *tool))
        spread(t0 + timedelta(seconds=1), t1 - timedelta(seconds=5), actions)
        c.max_turns(t1, sid, 61, 2.1 + 0.3 * i, (t1 - t0).total_seconds())
        steplog(r, p, t1 + timedelta(milliseconds=40), "[NightAgent] the harness reported: error_max_turns")
        p.failures += 1
        f = {"phase": "run", "exit_code": 1, "last_lines": ["error_max_turns"], "err": "the harness reported: error_max_turns"}
        if i < 3:
            p.next = end + timedelta(seconds=15 * 2 ** i)
            transition(r, p, "retrying", end, "the harness reported: error_max_turns", "step.retrying",
                       "02a-refactor failed in attempt %d and is tried again at %s: the harness reported: error_max_turns" % (p.attempts, clock(p.next)),
                       dict(f, failures=p.failures, max_retries=3, retry_at=p.next))
        else:
            transition(r, p, "failed", end, "the harness reported: error_max_turns", "step.failed",
                       "02a-refactor failed after 4 attempts: the harness reported: error_max_turns",
                       dict(f, cause="attempt", attempts=4, waits=0, duration_s=int((end - p.started).total_seconds()), answer_saved=False))
            p.report = "queued"


def docs(r, p):
    cwd = worktree(r.id, "b")
    c = Claude(r, p, cwd)
    sid = uid("docs")
    p.session = sid
    attempt_line(r, p, T("12-18 18:03:32.410"), False)
    claude_work(c, sid, T("12-18 18:03:33.200"), T("12-18 19:55:30.900"), [
        "I'll see what the docs folder has.",
        ("Bash", {"command": "ls docs", "description": "List the docs"}, "api.md\ninstall.md"),
        ("Read", {"file_path": cwd + "/docs/api.md"}, "# API\n\nTODO"),
        ("Write", {"file_path": cwd + "/docs/cart.md", "content": "# The cart\n\nA cart holds items with a price and a quantity.\n"}, "File created successfully at: %s/docs/cart.md" % cwd),
        ("Write", {"file_path": cwd + "/docs/checkout.md", "content": "# Checkout\n\nCheckout turns a cart into an order.\n"}, "File created successfully at: %s/docs/checkout.md" % cwd),
        ("Edit", {"file_path": cwd + "/docs/api.md", "old_string": "TODO", "new_string": "See cart.md and checkout.md."}, "The file %s/docs/api.md has been updated successfully." % cwd),
        ("Bash", {"command": "npm run docs:check", "description": "Check the links"}, "> shop@1.4.0 docs:check\n> markdown-link-check docs/*.md\n\nchecked 9 links, 0 broken"),
        ("Bash", {"command": "git add docs && git commit -m 'docs: describe the cart and the checkout'", "description": "Commit"},
         "[night/2026-12-18_1700/chain-b 0c8d4f2] docs: describe the cart and the checkout\n 4 files changed, 212 insertions(+), 3 deletions(-)"),
    ], "## Summary\n\nWrote docs/cart.md and docs/checkout.md and linked them from docs/api.md. The link check passes.", 31, 2.4410)
    done(r, p, T("12-18 19:55:31.902"), 3122, ["0c8d4f2 docs: describe the cart and the checkout"], 4, "88\t0\tdocs/cart.md\n117\t0\tdocs/checkout.md\n2\t3\tdocs/api.md\n5\t0\tdocs/index.md")


def lint(r, p):
    cwd = worktree(r.id, "c")
    c = Claude(r, p, cwd)
    sid = uid("lint")
    p.session = sid
    attempt_line(r, p, T("12-18 19:22:06.802"), False)
    claude_work(c, sid, T("12-18 19:22:07.600"), T("12-18 19:58:39.700"), [
        ("Bash", {"command": "npx eslint src --format compact", "description": "Lint"},
         "Exit code 1\nsrc/cart.js: line 12, col 7, Warning - 'unused' is assigned a value but never used. (no-unused-vars)\nsrc/api/orders.js: line 3, col 1, Error - Unexpected var, use let or const instead. (no-var)\n\n2 problems", True),
        ("Edit", {"file_path": cwd + "/src/api/orders.js", "old_string": "var orders = [];", "new_string": "const orders = [];"}, "The file %s/src/api/orders.js has been updated successfully." % cwd),
        ("Edit", {"file_path": cwd + "/src/cart.js", "old_string": "  const unused = 0;\n", "new_string": ""}, "The file %s/src/cart.js has been updated successfully." % cwd),
        ("Bash", {"command": "npx eslint src --format compact", "description": "Lint"}, ""),
        ("Bash", {"command": "git commit -am 'style: fix the lint findings'", "description": "Commit"},
         "[night/2026-12-18_1700/chain-c 2aa7e55] style: fix the lint findings\n 2 files changed, 1 insertion(+), 2 deletions(-)"),
    ], "## Summary\n\nFixed the two lint findings in src/cart.js and src/api/orders.js. eslint is clean.", 8, 0.4020)
    done(r, p, T("12-18 19:58:40.104"), 980, ["2aa7e55 style: fix the lint findings"], 2, "0\t1\tsrc/cart.js\n1\t1\tsrc/api/orders.js")


def api(r, p):
    cwd = worktree(r.id, "c")
    c = Claude(r, p, cwd)
    sid = uid("api")
    p.session = sid
    attempt_line(r, p, T("12-18 19:58:41.300"), False)
    claude_work(c, sid, T("12-18 19:58:42.100"), T("12-18 21:09:57.600"), [
        ("Read", {"file_path": cwd + "/src/api/routes.js"}, "router.get('/orders', list);\nrouter.post('/orders', create);"),
        ("Edit", {"file_path": cwd + "/src/api/routes.js", "old_string": "router.post('/orders', create);", "new_string": "router.post('/orders', validate, create);"},
         "The file %s/src/api/routes.js has been updated successfully." % cwd),
        ("Write", {"file_path": cwd + "/src/api/routes.test.js", "content": "import test from 'node:test';\n"}, "File created successfully at: %s/src/api/routes.test.js" % cwd),
        ("Bash", {"command": "npm test", "description": "Run the tests"}, "> shop@1.4.0 test\n> node --test\n\n# tests 11\n# pass 11\n# fail 0"),
        ("Bash", {"command": "git add src/api && git commit -m 'feat: validate new orders'", "description": "Commit"},
         "[night/2026-12-18_1700/chain-c 9e04b31] feat: validate new orders\n 2 files changed, 54 insertions(+), 1 deletion(-)"),
    ], "## Summary\n\nPOST /orders now validates its body; src/api/routes.test.js covers the five rules.", 17, 1.3070)
    done(r, p, T("12-18 21:09:58.104"), 1744, ["9e04b31 feat: validate new orders"], 2, "6\t1\tsrc/api/routes.js\n48\t0\tsrc/api/routes.test.js")


def changelog(r, p):
    x = Codex(r, p)
    thread = uid("changelog")
    p.session = thread
    attempt_line(r, p, T("12-18 21:09:59.330"), False)
    codex_work(x, thread, T("12-18 21:10:00.102"), T("12-18 21:52:19.800"), [
        ("think", "**Reading the history of the night**"),
        ("run", "git log --oneline main..HEAD", "9e04b31 feat: validate new orders\n2aa7e55 style: fix the lint findings\n", 0),
        ("change", [("%s/CHANGELOG.md" % worktree(r.id, "c"), "update")]),
        ("run", "git add CHANGELOG.md && git commit -m \"docs: changelog for the night\"", "[night/2026-12-18_1700/chain-c 61b2f08] docs: changelog for the night\n 1 file changed, 9 insertions(+)\n", 0),
    ], "## Summary\n\nCHANGELOG.md has a section for the validation of orders and the lint fixes.", (48211, 41216, 1922))
    done(r, p, T("12-18 21:52:20.402"), 702, ["61b2f08 docs: changelog for the night"], 1, "9\t0\tCHANGELOG.md")


def notes(r, p):
    x = Codex(r, p)
    thread = uid("notes")
    p.session = thread
    path = "%s/docs/release-notes.md" % worktree(r.id, "c")
    attempt_line(r, p, T("12-18 21:52:21.630"), False)
    codex_work(x, thread, T("12-18 21:52:22.400"), T("12-18 23:20:09.400"), [
        ("think", "**Turning the changelog into release notes**"),
        ("run", "sed -n 1,40p CHANGELOG.md", "# Changelog\n\n## Unreleased\n\n- Validate new orders\n- Fix lint findings\n", 0),
        ("change", [(path, "add")]),
        ("run", "npx markdownlint docs/release-notes.md", "docs/release-notes.md:12 MD013/line-length Line length [Expected: 80; Actual: 112]\n", 1),
        ("change", [(path, "update")]),
        ("run", "npx markdownlint docs/release-notes.md", "", 0),
        ("run", "git add docs/release-notes.md && git commit -m \"docs: release notes for 1.5.0\"", "[night/2026-12-18_1700/chain-c 3f61a9d] docs: release notes for 1.5.0\n 1 file changed, 31 insertions(+)\n", 0),
    ], "## Summary\n\ndocs/release-notes.md describes 1.5.0 for users. markdownlint passes.", (96402, 88140, 3307))
    done(r, p, T("12-18 23:20:09.904"), 1302, ["3f61a9d docs: release notes for 1.5.0"], 1, "31\t0\tdocs/release-notes.md")
