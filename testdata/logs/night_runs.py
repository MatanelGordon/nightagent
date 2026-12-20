"""Part of make-night.py: runs and steps with their step logs, run.json as Go
writes it, and the records that NightAgent writes about runs, steps and settings.
"""

from night_records import *  # noqa: F401,F403 -- the story shares one set of helpers and its state


# ---------------------------------------------------------------- runs and step logs

RUNS = {}
LOGS = {}  # (run, step) -> [(time, line)]
harness_now = "claude"


class Step:
    def __init__(self, run, name, chain=None, slug=None):
        self.run, self.name = run, name
        m = re.match(r"^(\d+)([a-z]?)(?:[-_ ](.+))?\.md$", name)
        self.chain = chain or (m.group(2) if m and m.group(2) else "default")
        self.slug = slug or (m.group(3) if m and m.group(3) else name[:-3])
        self.status, self.session, self.harness = "queued", "", ""
        self.attempts = self.failures = self.waits = 0
        self.started = self.finished = self.next = None
        self.events = []
        self.branch = self.commits = self.start_commit = self.diff = self.report = ""
        self.report_next = self.report_at = None
        self.digest, self.output = "", None

    def title(self):
        return self.name[:-3]


class Run:
    def __init__(self, rid, started, names, origin=None, stop=None):
        self.id, self.started, self.origin = rid, started, origin
        self.finished, self.paused = None, False
        self.stop = stop
        self.steps = [Step(rid, n) for n in names]
        for p in self.steps:
            p.events.append({"at": started, "status": "queued", "note": ""})
            if origin:
                p.chain, p.slug = "a", origin["schedule_id"]
                p.digest = sha("digest", rid, n=64)
        RUNS[rid] = self

    def step(self, name):
        return next(p for p in self.steps if p.name == name)


def transition(r, p, state, t, note="", event=None, message="", data=None):
    p.status = state
    p.events.append({"at": t, "status": state, "note": note})
    if event:
        emit(t, event, message, data, run=r.id, step=p.name)
    if state in ("done", "failed", "skipped", "not_started", "canceled"):
        p.finished, p.next = t, None
    else:
        p.finished = None


def steplog(r, p, t, line):
    t = whole(t)
    lines = LOGS.setdefault((r.id, p.name), [])
    if lines and t < lines[-1][0]:
        t = lines[-1][0]
    lines.append((t, line))


def go_run_json(r):
    def step_json(p):
        out = {"name": p.name, "chain": p.chain, "slug": p.slug, "status": p.status}
        if p.session:
            out["session"] = p.session
        if p.harness:
            out["harness"] = p.harness
        out.update({"attempts": p.attempts, "failures": p.failures, "waits": p.waits,
                    "started": go_time(p.started, r.id + p.name + "s"), "finished": go_time(p.finished, r.id + p.name + "f"),
                    "next": go_time(p.next, r.id + p.name + "n"),
                    "events": [dict({"at": go_time(e["at"], r.id + p.name + str(i)), "status": e["status"]}, **({"note": e["note"]} if e["note"] else {}))
                               for i, e in enumerate(p.events)]})
        for key, v in (("branch", p.branch), ("commits", p.commits), ("start_commit", p.start_commit), ("diff", p.diff), ("report", p.report)):
            if v:
                out[key] = v
        out["report_next"] = go_time(p.report_next, r.id + p.name + "rn")
        out["report_at"] = go_time(p.report_at, r.id + p.name + "ra")
        out["options"] = {}
        if p.digest:
            out["digest"] = p.digest
        if p.output:
            out["output"] = p.output
        return out

    out = {"id": r.id, "started": go_time(r.started, r.id + "s"), "finished": go_time(r.finished, r.id + "f"),
           "stop": go_time(r.stop, exact=True) if r.stop else go_time(None), "cutoff": go_time(None),
           "paused": r.paused, "steps": [step_json(p) for p in r.steps]}
    if r.origin:
        out["origin"] = r.origin
    text = json.dumps(out, indent=2, ensure_ascii=False)
    # Go's json escapes these three in run.json.
    return text.replace("<", "\\u003c").replace(">", "\\u003e").replace("&", "\\u0026")


# ---------------------------------------------------------------- what NightAgent writes

STOP = T("12-19 07:30")
PRESETS = {
    "claude": {"harness.command": ["claude", "-p", "--output-format", "stream-json", "--verbose", "--append-system-prompt", "{night_note}", "{extra_args}", "--", "{prompt}"],
               "harness.extra_args": ["--dangerously-skip-permissions", "--max-turns", "60"], "harness.resume_args": ["--resume", "{session_id}"], "harness.resume_command": []},
    "codex": {"harness.command": ["codex", "exec", "--json", "--skip-git-repo-check", "{extra_args}", "--", "{night_note}\n\n{prompt}"],
              "harness.extra_args": ["--dangerously-bypass-approvals-and-sandbox"], "harness.resume_args": [],
              "harness.resume_command": ["codex", "exec", "{extra_args}", "resume", "--json", "--skip-git-repo-check", "--", "{session_id}", "{prompt}"]},
    "copilot": {"harness.command": ["copilot", "-p", "{night_note}\n\n{prompt}", "--output-format", "json", "--stream", "off", "--no-ask-user", "--no-auto-update"],
                "harness.extra_args": ["--allow-all"], "harness.resume_args": ["--resume={session_id}"], "harness.resume_command": []},
    "pi": {"harness.command": ["pi", "--print", "--mode", "json", "--append-system-prompt", "{night_note}", "{extra_args}", "--", "{prompt}"],
           "harness.extra_args": [], "harness.resume_args": ["--session", "{session_id}"], "harness.resume_command": []},
}


def worktree(run, chain):
    return "%s/worktrees/%s/%s" % (SHARE, run, chain)


def settings(t, changes, restart=False):
    message = "Settings were saved: %s changed" % ", ".join(c[0] for c in changes)
    if restart:
        message += ". Some take effect after a restart"
    emit(t, "settings.changed", message, {"changes": [{"key": k, "from": a, "to": b} for k, a, b in changes], "restart_required": restart})


def switch_harness(t, old, new):
    global harness_now
    changes = [(k, PRESETS[old][k], PRESETS[new][k]) for k in sorted(PRESETS[old]) if PRESETS[old][k] != PRESETS[new][k]]
    settings(t, changes)
    harness_now = new


def request(t, method, path, status=200, took=12):
    emit(t, "request.handled", "%s %s answered %d" % (method, path, status), {"method": method, "path": path, "status": status, "duration_ms": took})


def git(t, command, took, ok=True):
    emit(t, "git.command", "git %s ran" % command, {"command": command, "duration_ms": took, "ok": ok})


def started(r, p, t, resuming=None, note=""):
    p.attempts += 1
    p.harness = harness_now
    if p.started is None:
        p.started = t
    p.next = None
    resuming = bool(p.session) if resuming is None else resuming
    message = "%s attempt %d began with %s" % (p.title(), p.attempts, harness_now)
    if resuming:
        message += ", continuing its session"
    elif note:
        message += ": " + note
    data = {"chain": p.chain, "attempt": p.attempts, "harness": harness_now, "resuming": resuming}
    if note:
        data["note"] = note
    transition(r, p, "running", t, note, "step.started", message, data)


def worktree_created(r, chain, t):
    path = worktree(r.id, chain)
    branch = "night/%s/chain-%s" % (r.id, chain)
    for p in r.steps:
        if p.chain == chain:
            p.branch = branch
    emit(t, "worktree.created", "Chain %s got the worktree %s on the branch %s" % (chain, path, branch),
         {"chain": chain, "repo": REPO, "branch": branch, "path": path}, run=r.id)


def done(r, p, t, answer, commits=None, files=None, diff=""):
    data = {"duration_s": int((t - p.started).total_seconds()), "attempts": p.attempts, "waits": p.waits, "answer_bytes": answer}
    if commits is not None:
        data["commits"], data["files_changed"] = len(commits), files
        p.commits = "\n".join(commits)
        p.diff = diff
    transition(r, p, "done", t, "", "step.done", "%s is done after %d attempts" % (p.title(), p.attempts), data)
    p.report = "queued"


def finished(r, t):
    counts = {"done": 0, "failed": 0, "skipped": 0, "canceled": 0, "not_started": 0}
    for p in r.steps:
        counts[p.status] += 1
    counts["duration_s"] = int((t - r.started).total_seconds())
    r.finished = t
    emit(t, "run.finished", "Run %s finished: %d done, %d failed" % (r.id, counts["done"], counts["failed"]), counts, run=r.id)


def run_started(r, t, trigger, schedule=""):
    chains = len({p.chain for p in r.steps})
    data = {"trigger": trigger, "steps": len(r.steps), "chains": chains}
    if r.stop:
        data["stop_at"] = r.stop
    emit(t, "run.started", "Run %s started (%s) with %d steps in %d chains" % (r.id, trigger, len(r.steps), chains), data, run=r.id, schedule=schedule)


TOKENS = []  # prompt and completion tokens of every report.ready, for fact 9


def report(r, p, t0, t1, calls, prompt, completion, missing=None, why=None, debug=False):
    if debug:  # the calls that model.called records at debug
        chats = calls - 2
        moments = [t0 + (t1 - t0) * (i + 1) / (calls + 1) for i in range(calls)]
        shares = [prompt // chats] * (chats - 1) + [prompt - prompt // chats * (chats - 1)]
        outs = [completion // chats] * (chats - 1) + [completion - completion // chats * (chats - 1)]
        for i, at in enumerate(moments):
            if i < 2:
                emit(at, "model.called", "The model server was called at /tokenize for a report",
                     {"endpoint": "/tokenize", "status": 200, "duration_ms": 41 + i, "purpose": "report"}, run=r.id, step=p.name, src="report.go:124")
            else:
                emit(at, "model.called", "The model server was called at /v1/chat/completions for a report",
                     {"endpoint": "/v1/chat/completions", "status": 200, "duration_ms": 9000 + 731 * i, "prompt_tokens": shares[i - 2], "completion_tokens": outs[i - 2], "purpose": "report"},
                     run=r.id, step=p.name)
    emit(t1, "report.ready", "The report of %s is ready after %d calls to the model" % (p.title(), calls),
         {"duration_s": int((t1 - t0).total_seconds()), "calls": calls, "prompt_tokens": prompt, "completion_tokens": completion, "model": MODEL, "estimated_tokens": False},
         run=r.id, step=p.name)
    TOKENS.append(prompt + completion)
    if missing:
        emit(t1, "report.incomplete", "The report of %s was made without its %s" % (p.title(), ", ".join(missing)), {"missing": missing, "err": why}, run=r.id, step=p.name)
    p.report, p.report_at, p.report_next = "ready", t1, None


def origin(schedule, name, revision, due, admitted, summary):
    return {"kind": "recurring", "schedule_id": schedule, "name": name, "revision": revision, "scheduled_for": go_time(due, utc=True),
            "admitted_at": go_time(admitted, utc=True), "timezone": ZONE_NAME, "scheduled_local": due.astimezone(LOCAL).strftime("%Y-%m-%dT%H:%M:%S+02:00"),
            "summary": summary, "occurrence_id": schedule + "@" + due.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")}


def revision(schedule):
    return sha("revision", schedule, n=32)
