#!/usr/bin/env python3
"""Writes the night of testdata/logs from the story below:

  night/          a copy of a share after one night: logs/, and results/<run>/.state/
                  with run.json, the step logs <step>.log and their <step>.times
  range.jsonl     the answer of GET api/logs/range?from=2026-12-18T08:00&to=2026-12-19T08:00&app=1
  overview.txt    the overview of section 9.5 of the specification for that range

Run it from the root of the repository: python3 testdata/logs/make-night.py
It reads events.go for the fields of each event and testdata/harness for the
shapes of the session lines. TestFixtureNight checks what it wrote; no test runs
this script. Standard library only.
"""

import hashlib
import json
import os
import re
import shutil
import sys
from datetime import datetime, timedelta, timezone

ROOT = os.getcwd()
OUT = os.path.join(ROOT, "testdata", "logs")
NIGHT = os.path.join(OUT, "night")
UTC = timezone.utc
LOCAL = timezone(timedelta(hours=2))  # Asia/Jerusalem in December
ZONE_NAME = "Asia/Jerusalem"
VERSION = "0.1.1"
SHARE = "/srv/nightagent/share"
REPO = "/srv/nightagent/repos/shop"
HOME = "/var/lib/nightagent"
MODEL = "qwen3-coder-30b"
RANGE_FROM = "2026-12-18 08:00:00.000"
RANGE_TO = "2026-12-19 08:00:00.000"
NOW = "2026-12-19 08:12"

# ---------------------------------------------------------------- registry


def read_registry():
    """Level and field names, in order, of every event of events.go."""
    text = open(os.path.join(ROOT, "events.go"), encoding="utf-8").read()
    events = {}
    for chunk in text.split("define(eventDef{")[1:]:
        name = re.search(r'Name: "([^"]+)"', chunk).group(1)
        level = re.search(r'Level: "([^"]+)"', chunk).group(1)
        folds = "Folds: true" in chunk.split("Fields")[0]
        names = [f for f in re.findall(r'field\("([^"]+)"', chunk)]
        fields = [(f.rstrip("?"), f.endswith("?")) for f in names]
        if level in ("warn", "error") and "err" not in [f for f, _ in fields]:
            fields.append(("err", False))
        events[name] = {"level": level, "fields": fields, "folds": folds}
    return events


REGISTRY = read_registry()

# ---------------------------------------------------------------- time


def T(text):
    """A local time like '12-18 17:00:03.214' as UTC."""
    if text.count(":") == 1:
        text += ":00"
    if "." not in text:
        text += ".000"
    return datetime.strptime("2026-" + text, "%Y-%m-%d %H:%M:%S.%f").replace(tzinfo=LOCAL).astimezone(UTC)


def stamp(t):
    """A time as a record writes it: UTC in milliseconds."""
    return t.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.") + "%03dZ" % (t.microsecond // 1000)


EPOCH = datetime(1970, 1, 1, tzinfo=UTC)


def ms(t):
    return (t - EPOCH) // timedelta(milliseconds=1)


def whole(t):
    """Times are kept in milliseconds, as the log and the .times files keep them."""
    return t.replace(microsecond=t.microsecond // 1000 * 1000)


def nanos(t, salt):
    """time.Now() in run.json: the local time with nanoseconds, as Go writes it."""
    digits = int(hashlib.sha256(salt.encode()).hexdigest()[:8], 16) % 1000000
    fraction = ("%03d%06d" % (t.microsecond // 1000, digits)).rstrip("0")
    return t.astimezone(LOCAL).strftime("%Y-%m-%dT%H:%M:%S") + ("." + fraction if fraction else "") + "+02:00"


def go_time(t, salt="", utc=False, exact=False):
    if t is None:
        return "0001-01-01T00:00:00Z"
    if utc:
        text = t.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3].rstrip("0").rstrip(".")
        return text + "Z"
    if exact:
        return t.astimezone(LOCAL).strftime("%Y-%m-%dT%H:%M:%S") + "+02:00"
    return nanos(t, salt)


def clock(t):
    return t.astimezone(LOCAL).strftime("%H:%M:%S")


def uid(*parts):
    h = hashlib.sha256("/".join(str(p) for p in parts).encode()).hexdigest()
    return "%s-%s-4%s-a%s-%s" % (h[:8], h[8:12], h[13:16], h[17:20], h[20:32])


def sha(*parts, n=40):
    return hashlib.sha1("/".join(str(p) for p in parts).encode()).hexdigest()[:n]


def enc(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"))


# ---------------------------------------------------------------- records

RECORDS = []
SRC = {
    "service.started": "service.go:71", "service.stopped": "service.go:269", "service.failed": "service.go:267",
    "server.problem": "service.go:96", "request.failed": "service.go:116", "request.handled": "server.go:74",
    "settings.changed": "server.go:332", "run.started": "engine.go:499", "run.nothing_to_start": "engine.go:336",
    "run.not_started": "engine.go:350", "run.finished": "engine.go:688", "run.paused": "engine.go:882",
    "run.resumed": "engine.go:885", "run.recovered": "engine.go:214", "run.state_failed": "engine.go:228",
    "run.overview_failed": "report.go:775", "step.session_lost": "runner.go:372", "step.diff_failed": "runner.go:413",
    "step.log_failed": "steplog.go:149", "step.log_full": "steplog.go:108", "worktree.created": "runner.go:694",
    "worktree.cleaned": "runner.go:747", "worktree.kept": "runner.go:750", "git.command": "runner.go:638",
    "prompt.saved": "server.go:500", "prompt.deleted": "server.go:454", "prompt.reordered": "server.go:249",
    "prompt.save_failed": "server.go:518", "prompt.kept": "engine.go:427", "report.ready": "report.go:619",
    "report.failed": "report.go:607", "report.incomplete": "report.go:621", "report.requeued": "engine.go:851",
    "model.called": "report.go:124", "model.test_passed": "server.go:746", "model.test_failed": "server.go:741",
    "harness.test_passed": "server.go:725", "harness.test_failed": "server.go:716",
    "schedule.waiting": "recurring_dispatch.go:455", "schedule.missed": "engine.go:361",
    "schedule.skipped": "recurring_dispatch.go:479", "schedule.evaluated": "recurring_dispatch.go:406",
    "schedule.eval_failed": "recurring_dispatch.go:427", "schedule.changed": "recurring_dispatch.go:290",
    "schedule.invalid": "recurring_dispatch.go:225", "schedule.save_failed": "recurring_api.go:287",
    "schedule.save_unfinished": "recurring_files.go:319", "schedule.state_repaired": "recurring_dispatch.go:146",
    "schedule.state_damaged": "recurring_dispatch.go:121", "schedule.state_failed": "engine.go:738",
    "schedule.suspended": "recurring_dispatch.go:353", "schedule.resumed": "recurring_dispatch.go:240",
    "schedule.unavailable": "service.go:41", "log.remove_failed": "eventlog_remove.go:63",
    "log.write_resumed": "eventlog_tick.go:25",
}
STEP_SRC = "engine.go:577"  # transition writes every record of a step's state
LEVEL = {"debug": 3, "info": 2, "warn": 1, "error": 0}


def value(v):
    """A field as the file gets it: times in the record layout, maps sorted."""
    if isinstance(v, datetime):
        return stamp(v)
    if isinstance(v, dict):
        return {k: value(v[k]) for k in sorted(v)}
    if isinstance(v, list):
        return [value(x) for x in v]
    return v


def emit(t, event, message, data=None, run="", step="", schedule="", src=None):
    t = whole(t)
    d = REGISTRY[event]
    data = dict(data or {})
    names = [f for f, _ in d["fields"]]
    for key in data:
        assert key in names, (event, key)
    for name, optional in d["fields"]:
        assert optional or name in data, (event, name)
    message = " ".join(message.split())
    assert 0 < len(message) <= 300, message
    record = {"time": t, "level": d["level"], "event": event, "run": run, "step": step, "schedule": schedule,
              "message": message, "src": src or SRC.get(event, STEP_SRC),
              "data": {name: value(data[name]) for name in names if name in data}, "repeats": 0}
    record["seq"] = len(RECORDS)
    RECORDS.append(record)
    return record


def journal_only(record):
    """The record could not be written to the file."""
    record["missed"] = True


def fold_summary(t, latest, repeats, since, until):
    record = dict(latest, time=t, repeats=repeats, since=since, until=until, seq=len(RECORDS))
    record.pop("missed", None)
    RECORDS.append(record)


DEBUG = []  # (from, to): logs.level is debug between these two records


def written():
    """The records of the files, in the order the log wrote them."""
    out = []
    for r in sorted(RECORDS, key=lambda r: (r["time"], r["seq"])):
        if r.get("missed"):
            continue
        level = "debug" if any(a <= r["time"] < b for a, b in DEBUG) else "info"
        if r["event"].startswith("service.") or r["event"].startswith("log.write_") or LEVEL[r["level"]] <= LEVEL[level]:
            out.append(r)
    return out


def record_line(r):
    line = '{"time":%s,"level":%s,"event":%s' % (enc(stamp(r["time"])), enc(r["level"]), enc(r["event"]))
    for key in ("run", "step", "schedule"):
        if r[key]:
            line += ',"%s":%s' % (key, enc(r[key]))
    line += ',"message":%s,"src":%s' % (enc(r["message"]), enc(r["src"]))
    if r["data"]:
        line += ',"data":' + enc(r["data"])
    if r["repeats"]:
        line += ',"repeats":%d,"since":%s,"until":%s' % (r["repeats"], enc(stamp(r["since"])), enc(stamp(r["until"])))
    return line + "}"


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


# ---------------------------------------------------------------- session lines


def sample(name):
    with open(os.path.join(ROOT, "testdata", "harness", name), encoding="utf-8") as f:
        return [json.loads(line) for line in f]


CLAUDE = sample("claude-tools.jsonl")
CLAUDE_LIMIT = sample("claude-limit.jsonl")
COPILOT = sample("copilot-tools.jsonl")
PI = sample("pi-tools.jsonl")


def iso(t):
    return stamp(t)


def spread(t0, t1, actions):
    """Runs each action at an even step between t0 and t1."""
    n = len(actions)
    for i, action in enumerate(actions):
        action(t0 + (t1 - t0) * (i / max(n - 1, 1)))


def attempt_line(r, p, t, resuming):
    """The first line of an attempt names the moment it was launched, written once its worktree is ready."""
    launched = [e["at"] for e in p.events if e["status"] == "running"][-1]
    assert launched <= t
    steplog(r, p, t, "[NightAgent] attempt at %s (resuming: %s)" % (launched.astimezone(LOCAL).strftime("%Y-%m-%dT%H:%M:%S+02:00"), "true" if resuming else "false"))


class Claude:
    model = "claude-sonnet-4-6"

    def __init__(self, r, p, cwd):
        self.r, self.p, self.cwd, self.n = r, p, cwd, 0

    def put(self, t, line):
        steplog(self.r, self.p, t, enc(line) if not isinstance(line, str) else line)

    def init(self, t, sid):
        line = json.loads(json.dumps(CLAUDE[0]))
        dashed = self.cwd.replace("/", "-")
        line.update({"cwd": self.cwd, "session_id": sid, "model": self.model, "uuid": uid(sid, t, "init"),
                     "memory_paths": {"auto": HOME + "/.claude/projects/" + dashed + "/memory/"}, "original_cwd": self.cwd,
                     "messaging_socket_path": "/tmp/cc-socks/%d.sock" % (4000 + int(sha(sid, t, n=4), 16) % 5000),
                     "written_at": iso(t)})
        self.put(t, line)

    def text(self, t, sid, text):
        line = json.loads(json.dumps(CLAUDE[4]))
        line["message"].update({"id": "msg_" + sha(sid, t, n=24), "model": self.model, "content": [{"type": "text", "text": text}],
                                "usage": {"input_tokens": 3, "output_tokens": 180}})
        line.update({"session_id": sid, "uuid": uid(sid, t, "text"), "timestamp": iso(t)})
        self.put(t, line)

    def tool(self, t, sid, name, tool_input, result, is_error=False, gap=2.0):
        self.n += 1
        call = "toolu_" + sha(sid, self.n, t, n=24)
        use = json.loads(json.dumps(CLAUDE[1]))
        use["message"].update({"id": "msg_" + sha(sid, t, "use", n=24), "model": self.model,
                               "content": [{"type": "tool_use", "id": call, "name": name, "input": tool_input}],
                               "usage": {"input_tokens": 3, "output_tokens": 95}})
        use.update({"session_id": sid, "uuid": uid(sid, t, "use"), "timestamp": iso(t)})
        self.put(t, use)
        done = t + timedelta(seconds=gap)
        answer = json.loads(json.dumps(CLAUDE[9] if is_error else CLAUDE[3]))
        part = {"tool_use_id": call, "type": "tool_result", "content": result, "is_error": is_error}
        answer["message"]["content"] = [part]
        answer.update({"session_id": sid, "uuid": uid(sid, t, "result"), "timestamp": iso(done)})
        if is_error:
            answer["tool_use_result"] = "Error: " + result
        elif name == "Bash":
            answer["tool_use_result"] = {"stdout": result, "stderr": "", "interrupted": False, "isImage": False, "noOutputExpected": False}
        elif name == "Read":
            answer["tool_use_result"] = {"type": "text", "file": {"filePath": tool_input["file_path"], "numLines": result.count("\n") + 1, "startLine": 1, "totalLines": result.count("\n") + 1}}
        else:
            answer["tool_use_result"] = {"filePath": tool_input["file_path"], "type": "update" if name == "Edit" else "create"}
        answer["tool_result_meta"] = [{"id": call, "permission_decision": {"decision": "accept", "source": "config", "reason_type": "mode"}}]
        self.put(done, answer)

    def result(self, t, sid, text, turns, cost, seconds):
        line = json.loads(json.dumps(CLAUDE[5]))
        line.update({"session_id": sid, "result": text, "num_turns": turns, "total_cost_usd": cost, "duration_ms": int(seconds * 1000),
                     "duration_api_ms": int(seconds * 700), "uuid": uid(sid, t, "end"), "written_at": iso(t),
                     "modelUsage": {}, "model_usage_since_last_result": {}})
        line["usage"].update({"input_tokens": 41 * turns, "output_tokens": 310 * turns, "cache_read_input_tokens": 9200 * turns})
        self.put(t, line)

    def max_turns(self, t, sid, turns, cost, seconds):
        self.put(t, {"type": "result", "subtype": "error_max_turns", "duration_ms": int(seconds * 1000), "duration_api_ms": int(seconds * 650),
                     "is_error": True, "num_turns": turns, "stop_reason": "tool_use", "session_id": sid, "total_cost_usd": cost,
                     "usage": {"input_tokens": 37 * turns, "cache_read_input_tokens": 8800 * turns, "output_tokens": 240 * turns},
                     "permission_denials": [], "errors": [], "uuid": uid(sid, t, "max")})

    def limit(self, t, sid, resets):
        init = dict(CLAUDE_LIMIT[0], cwd=self.cwd, session_id=sid, model=self.model)
        self.put(t, init)
        end = json.loads(json.dumps(CLAUDE_LIMIT[1]))
        end.update({"session_id": sid, "result": "You've hit your 5-hour limit · resets %s (Asia/Jerusalem)" % resets, "duration_ms": 512})
        self.put(t + timedelta(milliseconds=512), end)


class Codex:
    def __init__(self, r, p):
        self.r, self.p, self.item = r, p, 0

    def put(self, t, line):
        steplog(self.r, self.p, t, enc(line))

    def start(self, t, thread):
        self.item = 0
        self.put(t, {"type": "thread.started", "thread_id": thread})
        self.put(t + timedelta(milliseconds=40), {"type": "turn.started"})

    def next_id(self):
        self.item += 1
        return "item_%d" % (self.item - 1)

    def reasoning(self, t, text):
        self.put(t, {"type": "item.completed", "item": {"id": self.next_id(), "type": "reasoning", "text": text}})

    def command(self, t, command, output, code=0, gap=3.0):
        item = self.next_id()
        line = "/bin/bash -lc %s" % ("'" + command + "'")
        self.put(t, {"type": "item.started", "item": {"id": item, "type": "command_execution", "command": line, "aggregated_output": "", "exit_code": None, "status": "in_progress"}})
        self.put(t + timedelta(seconds=gap), {"type": "item.completed", "item": {"id": item, "type": "command_execution", "command": line, "aggregated_output": output,
                                                                                  "exit_code": code, "status": "completed" if code == 0 else "failed"}})

    def change(self, t, paths):
        self.put(t, {"type": "item.completed", "item": {"id": self.next_id(), "type": "file_change", "changes": [{"path": p, "kind": k} for p, k in paths], "status": "completed"}})

    def say(self, t, text):
        self.put(t, {"type": "item.completed", "item": {"id": self.next_id(), "type": "agent_message", "text": text}})

    def end(self, t, prompt, cached, output):
        self.put(t, {"type": "turn.completed", "usage": {"input_tokens": prompt, "cached_input_tokens": cached, "cache_write_input_tokens": 0, "output_tokens": output, "reasoning_output_tokens": output // 3}})


class Copilot:
    model = "gpt-5.2"

    def __init__(self, r, p, cwd):
        self.r, self.p, self.cwd, self.last, self.turn = r, p, cwd, None, 0

    def put(self, t, kind, data, ephemeral=False):
        line = {"type": kind, "data": data}
        if ephemeral:
            line["ephemeral"] = True
        ident = uid(self.p.name, kind, t)
        line.update({"id": ident, "timestamp": iso(t), "parentId": self.last})
        self.last = ident
        steplog(self.r, self.p, t, enc(line))

    def start(self, t, sid, prompt, resume=False):
        if resume:
            self.put(t, "session.resume", {"sessionId": sid, "resumeTime": iso(t), "eventCount": 41, "selectedModel": self.model, "context": {"cwd": self.cwd}})
        else:
            data = json.loads(json.dumps(COPILOT[0]["data"]))
            data.update({"sessionId": sid, "startTime": iso(t), "selectedModel": self.model, "context": {"cwd": self.cwd}})
            self.put(t, "session.start", data)
        self.put(t + timedelta(milliseconds=60), "user.message", {"content": prompt, "messageId": uid(sid, t, "user"), "hasSubmittedTask": True, "delivery": "idle", "turnId": str(self.turn)})

    def bash(self, t, sid, command, output, code=0, gap=4.0):
        call = "call_" + sha(sid, t, command, n=24)
        self.put(t, "assistant.turn_start", {"turnId": str(self.turn), "agentMode": "interactive"})
        self.put(t + timedelta(milliseconds=900), "assistant.message", {"messageId": uid(sid, t, "msg"), "model": self.model, "content": "",
                 "toolRequests": [{"toolCallId": call, "name": "bash", "arguments": {"command": command, "description": command.split()[0]}, "type": "function", "toolTitle": "Running command"}],
                 "outputTokens": 64, "turnId": str(self.turn)})
        self.put(t + timedelta(milliseconds=950), "tool.execution_start", {"toolCallId": call, "toolName": "bash", "toolTitle": "Running command", "arguments": {"command": command, "description": command.split()[0]}, "model": self.model, "turnId": str(self.turn)})
        content = output + "\n<shellId: 0 completed with exit code %d>" % code
        done = t + timedelta(seconds=gap)
        self.put(done, "tool.execution_complete", {"toolCallId": call, "success": True, "model": self.model, "result": {"content": content, "detailedContent": content, "structuredContent": {"shellId": "0"}},
                 "turnId": str(self.turn), "shellExecution": {"exitCode": code}})
        self.put(done + timedelta(milliseconds=30), "assistant.turn_end", {"turnId": str(self.turn)})
        self.turn += 1

    def say(self, t, sid, text):
        self.put(t, "assistant.turn_start", {"turnId": str(self.turn), "agentMode": "interactive"})
        self.put(t + timedelta(seconds=2), "assistant.message", {"messageId": uid(sid, t, "say"), "model": self.model, "content": text, "toolRequests": [], "outputTokens": 410, "turnId": str(self.turn)})
        self.put(t + timedelta(seconds=2, milliseconds=40), "assistant.turn_end", {"turnId": str(self.turn)})
        self.turn += 1

    def end(self, t, sid, seconds, added, removed, files):
        steplog(self.r, self.p, t, enc({"type": "result", "timestamp": iso(t), "sessionId": sid, "exitCode": 0,
                                        "usage": {"premiumRequests": 1, "totalApiDurationMs": int(seconds * 600), "sessionDurationMs": int(seconds * 1000),
                                                  "codeChanges": {"linesAdded": added, "linesRemoved": removed, "filesModified": files}}}))


class Pi:
    model = "qwen3-coder-30b"

    def __init__(self, r, p, cwd):
        self.r, self.p, self.cwd, self.messages = r, p, cwd, []

    def put(self, t, line):
        steplog(self.r, self.p, t, enc(line))

    def start(self, t, sid, prompt):
        self.put(t, {"type": "session", "version": 3, "id": sid, "timestamp": iso(t), "cwd": self.cwd})
        self.put(t, {"type": "agent_start"})
        self.put(t, {"type": "turn_start"})
        system = {"role": "system", "content": "", "sections": {"preamble": PI[3]["message"]["sections"]["preamble"]}, "timestamp": ms(t)}
        user = {"role": "user", "content": [{"type": "text", "text": prompt}], "timestamp": ms(t)}
        self.put(t + timedelta(milliseconds=5), {"type": "message_end", "message": system})
        self.put(t + timedelta(milliseconds=6), {"type": "message_end", "message": user})
        self.messages = [user]

    def assistant(self, content, t, stop):
        return {"role": "assistant", "content": content, "api": "openai-completions", "provider": "vllm", "model": self.model,
                "usage": {"input": 5200, "output": 140, "cacheRead": 0, "cacheWrite": 0, "totalTokens": 5340}, "stopReason": stop,
                "timestamp": ms(t), "responseId": "chatcmpl-" + sha(self.p.name, t, n=16), "durationMs": 2300}

    def tool(self, t, name, arguments, output, is_error=False, gap=2.0):
        call = "call_" + sha(self.p.name, t, n=20)
        message = self.assistant([{"type": "toolCall", "id": call, "name": name, "arguments": arguments}], t, "toolUse")
        self.put(t, {"type": "message_end", "message": message})
        self.put(t + timedelta(milliseconds=20), {"type": "tool_execution_start", "toolCallId": call, "toolName": name, "args": arguments})
        done = t + timedelta(seconds=gap)
        text = output + ("\n\n\nCommand exited with code 1" if is_error else "")
        self.put(done, {"type": "tool_execution_end", "toolCallId": call, "toolName": name, "result": {"content": [{"type": "text", "text": text}]}, "isError": is_error, "durationMs": int(gap * 1000)})
        result = {"role": "toolResult", "toolCallId": call, "toolName": name, "content": [{"type": "text", "text": text}], "isError": is_error, "durationMs": int(gap * 1000), "timestamp": ms(done)}
        self.put(done + timedelta(milliseconds=3), {"type": "message_end", "message": result})
        self.messages += [message, result]

    def say(self, t, text):
        message = self.assistant([{"type": "text", "text": text}], t, "stop")
        self.put(t, {"type": "message_end", "message": message})
        self.messages.append(message)

    def end(self, t):
        self.put(t, {"type": "agent_end", "messages": self.messages})
        self.put(t + timedelta(milliseconds=4), {"type": "agent_settled", "aborted": False})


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


NOTE = ("You are running unattended overnight. Do not ask questions. Commit your work to the current branch. "
        "End with a ## Summary section covering what you did, why, and anything left undone or uncertain.")


def claude_work(c, sid, t0, t1, tools, summary, turns, cost):
    """A Claude Code session that runs the tools and ends with its summary."""
    actions = [lambda t: c.init(t, sid)]
    for tool in tools:
        if isinstance(tool, str):
            actions.append(lambda t, text=tool: c.text(t, sid, text))
        else:
            actions.append(lambda t, tool=tool: c.tool(t, sid, *tool))
    actions.append(lambda t: c.text(t, sid, summary))
    spread(t0, t1 - timedelta(seconds=3), actions)
    c.result(t1, sid, summary, turns, cost, (t1 - t0).total_seconds())


def codex_work(x, thread, t0, t1, items, summary, usage):
    x.start(t0, thread)
    actions = []
    for item in items:
        kind = item[0]
        if kind == "think":
            actions.append(lambda t, item=item: x.reasoning(t, item[1]))
        elif kind == "run":
            actions.append(lambda t, item=item: x.command(t, *item[1:]))
        else:
            actions.append(lambda t, item=item: x.change(t, item[1]))
    spread(t0 + timedelta(seconds=4), t1 - timedelta(seconds=8), actions)
    x.say(t1 - timedelta(seconds=2), summary)
    x.end(t1, *usage)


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


# ---------------------------------------------------------------- files


def write_text(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(text)


def write_logs(records):
    """Writes the records into files that start at local midnight; returns the rows."""
    rows, current, lines, offset = [], None, [], 0

    def flush():
        if current:
            write_text(os.path.join(NIGHT, "logs", "nightagent-%s.jsonl" % current), "".join(line + "\n" for line in lines))

    for r in records:
        day = r["time"].astimezone(LOCAL).date()
        if current is None or day != current_day:
            flush()
            current = r["time"].astimezone(UTC).strftime("%Y%m%dT%H%M%S.") + "%03dZ" % (r["time"].microsecond // 1000)
            current_day, lines, offset = day, [], 0
        line = record_line(r)
        lines.append(line)
        rows.append((r, current, offset, line))
        offset += len(line.encode("utf-8")) + 1
    flush()
    return rows


def write_runs():
    for r in RUNS.values():
        folder = os.path.join(NIGHT, "results", r.id, ".state")
        write_text(os.path.join(folder, "run.json"), go_run_json(r))
        for p in r.steps:
            lines = LOGS.get((r.id, p.name))
            if not lines:
                continue
            log, times, offset, last = [], [], 0, 0
            for t, line in lines:
                assert "\n" not in line
                last = max(last, ms(t))
                log.append(line + "\n")
                times.append("%d %d\n" % (offset, last))
                offset += len(line.encode("utf-8")) + 1
            write_text(os.path.join(folder, p.name + ".log"), "".join(log))
            write_text(os.path.join(folder, p.name + ".times"), "".join(times))


def session_state(r, p):
    if not LOGS.get((r.id, p.name)):
        return "none"
    return p.output["state"] if p.output else "kept"


def compact(pairs):
    """Leaves out empty keys, as the range does."""
    return {k: v for k, v in pairs if v not in ("", 0, None, False)}


def write_range(rows):
    runs = sorted(RUNS.values(), key=lambda r: r.started)
    state = {"runs": [], "steps": []}
    for r in runs:
        done = sum(p.status == "done" for p in r.steps)
        failed = sum(p.status == "failed" for p in r.steps)
        state["runs"].append(compact([("run", r.id), ("schedule", r.origin["schedule_id"] if r.origin else ""), ("started", ms(r.started)),
                                      ("finished", ms(r.finished) if r.finished else 0), ("paused", r.paused), ("steps", len(r.steps)),
                                      ("done", done), ("failed", failed), ("other", len(r.steps) - done - failed)]))
        for p in r.steps:
            note = p.events[-1]["note"] if p.events else ""
            state["steps"].append(compact([("run", r.id), ("step", p.name), ("chain", p.chain), ("status", p.status), ("attempts", p.attempts),
                                           ("waits", p.waits), ("started", ms(p.started) if p.started else 0), ("finished", ms(p.finished) if p.finished else 0),
                                           ("harness", p.harness), ("branch", p.branch), ("report", p.report), ("note", note), ("session", session_state(r, p))]))
    out = [enc({"state": state})]
    for r, part, offset, line in rows:
        row = '{"ref":%s,"ts":%d,"level":%s,"event":%s' % (enc("a:%s:%d" % (part, offset)), ms(r["time"]), enc(r["level"]), enc(r["event"]))
        for key in ("run", "step", "schedule"):
            if r[key]:
                row += ',"%s":%s' % (key, enc(r[key]))
        row += ',"message":%s,"src":%s' % (enc(r["message"]), enc(r["src"]))
        if r["data"]:
            row += ',"data":' + enc(r["data"])
        if r["repeats"]:
            row += ',"repeats":%d' % r["repeats"]
        out.append(row + ',"bytes":%d}' % len(line.encode("utf-8")))
    last = rows[-1]
    out.append(enc({"end": True, "rows": len(rows), "damaged": 0, "last": ["a:%s:%d" % (last[1], last[2])]}))
    write_text(os.path.join(OUT, "range.jsonl"), "".join(line + "\n" for line in out))


def hhmm(t, day):
    local = t.astimezone(LOCAL)
    return local.strftime("%H:%M") if local.date() >= day else local.strftime("%Y-%m-%d %H:%M")


def write_overview(rows):
    start = T(RANGE_FROM[5:])
    levels, events = {}, {}
    for r, _, _, _ in rows:
        levels[r["level"]] = levels.get(r["level"], 0) + 1
        events[r["event"]] = events.get(r["event"], 0) + 1
    steps = ["%s/%s" % (r.id, p.name) for r in sorted(RUNS.values(), key=lambda r: r.started) for p in r.steps if LOGS.get((r.id, p.name))]
    lines = ["RANGE %s to %s %s, now %s" % (RANGE_FROM[:16], RANGE_TO[:16], ZONE_NAME, NOW),
             "COMPLETE yes",
             "SESSIONS LOADED none; steps in the range: " + ", ".join(steps),
             "LEVELS " + ", ".join("%s %d" % (level, levels[level]) for level in ("error", "warn", "info", "debug") if level in levels),
             "EVENTS " + ", ".join("%s %d" % (name, n) for name, n in sorted(events.items(), key=lambda item: (-item[1], item[0])))]
    for r in sorted(RUNS.values(), key=lambda r: r.started):
        counts = {}
        for p in r.steps:
            counts[p.status] = counts.get(p.status, 0) + 1
        parts = ["%d step%s" % (len(r.steps), "" if len(r.steps) == 1 else "s"), "%d done" % counts.get("done", 0), "%d failed" % counts.get("failed", 0)]
        parts += ["%d %s" % (n, state) for state, n in sorted(counts.items()) if state not in ("done", "failed")]
        lines.append("RUNS %s: %s, %s to %s" % (r.id, ", ".join(parts), hhmm(r.started, start.astimezone(LOCAL).date()), hhmm(r.finished, start.astimezone(LOCAL).date())))
    for i, (r, _, _, _) in enumerate(rows):
        if r["event"] == "step.failed":
            lines.append("FAILED [#%d] %s %s after %d attempts: %s" % (i + 1, r["step"], hhmm(r["time"], start.astimezone(LOCAL).date()), r["data"]["attempts"], r["data"]["err"]))
    write_text(os.path.join(OUT, "overview.txt"), "\n".join(lines) + "\n")


def main():
    if not os.path.exists(os.path.join(ROOT, "events.go")):
        sys.exit("run this from the root of the repository")
    morning()
    night = nightly()
    deps_update()
    hotfix()
    report_again(night)
    completion = 640
    prompt = 48210 - sum(TOKENS) - completion
    assert 2500 < prompt < 5000, prompt
    report(night, night.step("03b-docs.md"), T("12-19 07:40:13.004"), T("12-19 07:41:52.318"), 4, prompt, completion, debug=True)
    debug_window(T("12-19 07:06:02.118"), T("12-19 07:46:10.507"), MORNING, [(T("12-19 07:11:58"), T("12-19 07:12:08"))], 24)
    assert sum(TOKENS) == 48210
    records = written()
    for a, b in zip(records, records[1:]):
        assert a["time"] <= b["time"], (a, b)
    lo, hi = T(RANGE_FROM[5:]), T(RANGE_TO[5:])
    assert lo <= records[0]["time"] and records[-1]["time"] < hi
    if os.path.exists(NIGHT):
        shutil.rmtree(NIGHT)
    rows = write_logs(records)
    write_runs()
    write_range(rows)
    write_overview(rows)
    problems = sum(r["level"] in ("warn", "error") for r in records)
    print("%d records, %d problems, %d runs, %d step logs" % (len(records), problems, len(RUNS), len(LOGS)))


if __name__ == "__main__":
    main()
