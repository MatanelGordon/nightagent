"""Part of make-night.py: writes the files, the log by local days, run.json with
the step logs and their .times, and the overview of the range.
"""

from night_runs import *  # noqa: F401,F403 -- the story shares one set of helpers and its state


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
