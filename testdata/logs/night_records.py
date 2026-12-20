"""Part of make-night.py: the constants of the story, the registry of events.go,
times as the log writes them, and the records of NightAgent's own log.
"""

import hashlib
import json
import os
import re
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
