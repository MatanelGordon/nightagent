#!/usr/bin/env python3
"""Writes the night of testdata/logs from the story below:

  night/          a copy of a share after one night: logs/, and results/<run>/.state/
                  with run.json, the step logs <step>.log and their <step>.times
  overview.txt    the overview of section 9.5 of the specification for the range
                  from=2026-12-18T08:00&to=2026-12-19T08:00

range.jsonl, the answer of GET api/logs/range for that range with every session
of the night, comes from the reader, not from this script. After a change here:
go test -mod=vendor -count=1 -run '^TestLogRangeFixture$' . -args -update

Run it from the root of the repository: python3 testdata/logs/make-night.py
It reads events.go for the fields of each event and testdata/harness for the
shapes of the session lines. TestFixtureNight checks what it wrote; no test runs
this script. Standard library only. The parts beside it:

  night_records.py   constants, the registry, times and NightAgent's records
  night_runs.py      runs, steps, step logs, run.json and the records about them
  night_harness.py   the session lines of the four harnesses
  night_day.py       the day before the night and the morning after it
  night_nightly.py   the nightly run
  night_files.py     writes the files
"""

import os
import shutil
import sys

sys.dont_write_bytecode = True  # no __pycache__ beside the fixtures

# The parts read events.go and testdata/harness as they load.
if not os.path.exists(os.path.join(os.getcwd(), "events.go")):
    sys.exit("run this from the root of the repository")

from night_records import NIGHT, RANGE_FROM, RANGE_TO, T, written  # noqa: E402
from night_runs import LOGS, RUNS, TOKENS, report  # noqa: E402
from night_nightly import debug_window, nightly  # noqa: E402
from night_day import MORNING, deps_update, hotfix, morning, report_again  # noqa: E402
from night_files import write_logs, write_overview, write_runs  # noqa: E402


def main():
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
    write_overview(rows)
    problems = sum(r["level"] in ("warn", "error") for r in records)
    print("%d records, %d problems, %d runs, %d step logs" % (len(records), problems, len(RUNS), len(LOGS)))


if __name__ == "__main__":
    main()
