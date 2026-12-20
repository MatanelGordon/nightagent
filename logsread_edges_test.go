package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Files the service may not read, a damaged line before the range, and step
// names that are no safe names.

// logReadTestLocked makes files unreadable for the test, and readable again after it.
func logReadTestLocked(t *testing.T, paths ...string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	for _, path := range paths {
		must(t, os.Chmod(path, 0))
		path := path
		t.Cleanup(func() { os.Chmod(path, 0600) })
	}
}

// TestLogRangeUnreadable: a log file, a step log or its times that belong to
// another user, as a run-now as root leaves them (specification 14). The
// range, the size and the ZIP leave them out and say so, and never fail.
func TestLogRangeUnreadable(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	other := where{Run: place.Run, Step: "02a-docs.md"}
	night := logReadTestRun(place.Run, place.Step, other.Step)
	e, s := logReadTestEngine(t, night)
	first := logReadTestFile(t, s, logReadTestDay, logReadTestRecord(logReadTestDay, "run.started", where{Run: night.ID}, "by root", nil))
	second := logReadTestDay.Add(time.Hour)
	write(t, filepath.Join(s.folder("logs"), logFileName(second, 1)), logReadTestRecord(second, "run.finished", where{Run: night.ID}, "by the service", nil))
	locked := logReadTestSession(t, s, place, []string{"root's line"}, []int64{logReadTestDay.Add(time.Minute).UnixMilli()}, time.Time{})
	untimed := logReadTestSession(t, s, other, []string{"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)", "line without its time"}, []int64{logReadTestDay.UnixMilli(), logReadTestDay.Add(time.Minute).UnixMilli()}, logReadTestDay.Add(2*time.Minute))
	answer := filepath.Join(s.folder("results"), night.ID, "02a-docs.md")
	write(t, answer, "the docs\n")
	logReadTestLocked(t, first, locked, timesPath(untimed), answer)

	q := logQuery{From: logReadTestDay.Add(-time.Hour), App: true, AllSteps: true}
	_, rows, end := logReadTestRange(t, e, q)
	if got := logReadTestMessages(rows); got != "Attempt 1 began, with a new session line without its time by the service" {
		t.Errorf("rows %q", got)
	}
	if len(rows) == 3 && rows[1].Exact == nil {
		t.Errorf("a line whose times cannot be read has an exact time: %+v", rows[1])
	}
	for _, want := range []string{"1 log file could not be read: permission denied", "1 session could not be read: permission denied"} {
		if !strings.Contains(end.Note, want) {
			t.Errorf("the note %q lacks %q", end.Note, want)
		}
	}
	size, err := e.logSize(q)
	if err != nil {
		t.Fatalf("the size fails: %v", err)
	}
	if size.Sources[0].Bytes == 0 || size.Sources[0].Bytes > int64(len(logReadTestRecord(second, "run.finished", where{Run: night.ID}, "by the service", nil))) {
		t.Errorf("the size of the records %+v", size.Sources[0])
	}

	response := logDownloadTestGet(t, e, logQuery{Run: night.ID})
	if response.Code != 200 {
		t.Fatalf("the ZIP gave %d: %s", response.Code, response.Body)
	}
	files := logDownloadTestZip(t, response)
	readme := files[night.ID+"/README.txt"]
	for _, want := range []string{"records.jsonl: 1 log file could not be read: permission denied", "01a-tests.md: its session could not be read: permission denied", "02a-docs.md: the times of its session are not readable: permission denied", "02a-docs.md: its answer is not readable: permission denied"} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.txt lacks %q:\n%s", want, readme)
		}
	}
	if !strings.Contains(files[night.ID+"/records.jsonl"], "by the service") {
		t.Errorf("records.jsonl %q", files[night.ID+"/records.jsonl"])
	}
}

// TestLogRangeDamagedBefore counts a damaged line only inside the range: the
// reader starts a little before it, where a damaged line is none of its own.
func TestLogRangeDamagedBefore(t *testing.T) {
	e, s := logReadTestEngine(t)
	logReadTestFile(t, s, logReadTestDay,
		logReadTestRecord(logReadTestDay, "run.started", where{}, "before", nil),
		"{half a record\n",
		logReadTestRecord(logReadTestDay.Add(time.Hour), "run.finished", where{}, "inside", nil),
		"{half a record inside\n",
		logReadTestRecord(logReadTestDay.Add(2*time.Hour), "run.finished", where{}, "after", nil))
	_, rows, end := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(30 * time.Minute), To: logReadTestDay.Add(90 * time.Minute), App: true})
	if logReadTestMessages(rows) != "inside" || end.Damaged != 1 {
		t.Fatalf("rows %q, damaged %d", logReadTestMessages(rows), end.Damaged)
	}
}

// TestLogRangeStepNames: a run.json on the share can name a step anything. A
// name that is no safe name becomes no path: not in a range, not in the full
// text of a row and not in the ZIP, whose README.txt names it.
func TestLogRangeStepNames(t *testing.T) {
	night := &run{ID: "2026-12-18_1700", Started: logReadTestDay, Steps: []*step{{Name: "../../outside.md", Status: "done", Attempts: 1}, {Name: "01a-tests.md", Status: "done", Attempts: 1}}}
	e, s := logReadTestEngine(t, night)
	outside := filepath.Join(filepath.Dir(s.folder("results")), "outside.md")
	write(t, outside, "a file outside the results folder\n")
	must(t, os.MkdirAll(filepath.Join(s.folder("results"), night.ID, ".state"), 0750))
	write(t, filepath.Join(s.folder("results"), night.ID, ".state", "../../outside.md.log"), "outside line\n")
	logReadTestSession(t, s, where{Run: night.ID, Step: "01a-tests.md"}, []string{"inside line"}, []int64{logReadTestDay.UnixMilli()}, time.Time{})

	state, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), AllSteps: true})
	if logReadTestMessages(rows) != "inside line" {
		t.Errorf("rows %q", logReadTestMessages(rows))
	}
	for _, step := range state.Steps {
		if step.Step == "../../outside.md" && step.Session != "none" {
			t.Errorf("the state looked at the step log of an unsafe name: %+v", step)
		}
	}
	if _, err := e.logRawSessionFile(logRef{Run: night.ID, Step: "../../outside.md"}); err == nil {
		t.Error("the full text of a step with an unsafe name was read")
	}

	files := logDownloadTestZip(t, logDownloadTestGet(t, e, logQuery{Run: night.ID}))
	for name, text := range files {
		if strings.Contains(name, "..") || strings.Contains(text, "outside") && name != night.ID+"/README.txt" && name != night.ID+"/run.json" {
			t.Errorf("the ZIP has %q: %q", name, text)
		}
	}
	if readme := files[night.ID+"/README.txt"]; !strings.Contains(readme, `"../../outside.md": its name is not a safe file name, so its files were left out`) {
		t.Errorf("README.txt:\n%s", readme)
	}
}

// TestLogRangeNames hides a secret in the names of a record and of the state
// as the log does (minNameSecret): a short value of the settings, such as a
// password 1700, is no part of a run, step or schedule that NightAgent made or
// checked, but it is hidden in texts.
func TestLogRangeNames(t *testing.T) {
	events.mu.Lock()
	saved := events.secrets
	events.secrets = map[string]bool{"1700": true}
	for secret := range saved {
		events.secrets[secret] = true
	}
	events.rebuild()
	events.mu.Unlock()
	t.Cleanup(func() {
		events.mu.Lock()
		events.secrets = saved
		events.rebuild()
		events.mu.Unlock()
	})
	place := where{Run: "2026-12-18_1700", Step: "1700-review.md", Schedule: "daily 1700"}
	night := logReadTestRun(place.Run, place.Step)
	night.Origin = &origin{ScheduleID: place.Schedule}
	night.Steps[0].Events = []event{{At: logReadTestDay, Status: "failed", Note: "the password is 1700"}}
	e, s := logReadTestEngine(t, night)
	logReadTestFile(t, s, logReadTestDay, logReadTestRecord(logReadTestDay, "run.paused", place, "Run 2026-12-18_1700 paused", nil))
	state, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), App: true})
	if len(rows) != 1 || rows[0].Run != place.Run || rows[0].Step != place.Step || rows[0].Schedule != place.Schedule || rows[0].Message != "Run 2026-12-18_[hidden] paused" {
		t.Errorf("the row %+v", rows)
	}
	if state.Runs[0].Schedule != place.Schedule || state.Steps[0].Note != "the password is [hidden]" {
		t.Errorf("the state %+v %+v", state.Runs, state.Steps)
	}
	names := `"run":"2026-12-18_1700","step":"1700-review.md","schedule":"daily 1700","message":"Run 2026-12-18_[hidden] paused"`
	if line, err := e.logRaw(rows[0].Ref, "line", 0, logsRawMax); err != nil || !strings.Contains(line.Text, names) {
		t.Errorf("the original line %q, %v", line.Text, err)
	}
	files := logDownloadTestZip(t, logDownloadTestGet(t, e, logQuery{Run: night.ID}))
	if records := files[night.ID+"/records.jsonl"]; !strings.Contains(records, names) {
		t.Errorf("records.jsonl %q", records)
	}
}

// TestLogRangeLongOutside: a session line above 32 MB counts as damaged only
// inside the range: not before from, where the reader reads for its state,
// not at or after to, and not before the row of an after.
func TestLogRangeLongOutside(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	at := func(d time.Duration) int64 { return logReadTestDay.Add(d).UnixMilli() }
	path := logReadTestSession(t, s, place, []string{"before", strings.Repeat("y", logReadMaxLine+1), "inside"},
		[]int64{at(0), at(time.Second), at(time.Hour)}, time.Time{})
	for _, c := range []struct {
		name     string
		q        logQuery
		rows     string
		damaged  int
		forget   bool
		followed bool
	}{
		{name: "the whole session", q: logQuery{From: logReadTestDay.Add(-time.Hour)}, rows: "before inside", damaged: 1},
		{name: "a range after it", q: logQuery{From: logReadTestDay.Add(30 * time.Minute)}, rows: "inside"},
		{name: "a range before it", q: logQuery{From: logReadTestDay.Add(-time.Hour), To: logReadTestDay.Add(time.Millisecond)}, rows: "before"},
		{name: "Follow behind a row after it", q: logQuery{From: logReadTestDay.Add(30 * time.Minute)}, followed: true},
		{name: "Follow after a restart", q: logQuery{From: logReadTestDay.Add(30 * time.Minute)}, followed: true, forget: true},
	} {
		c.q.Steps = []where{place}
		if c.followed {
			_, _, end := logReadTestRange(t, e, c.q)
			c.q.After = logReadTestAfter(t, end)
			logReadTestAppend(t, path, at(2*time.Hour), "new")
			c.rows = "new"
		}
		if c.forget {
			logReadTestForget()
		}
		_, rows, end := logReadTestRange(t, e, c.q)
		if logReadTestMessages(rows) != c.rows || end.Damaged != c.damaged {
			t.Errorf("%s: rows %q, damaged %d; want %q and %d", c.name, logReadTestMessages(rows), end.Damaged, c.rows, c.damaged)
		}
	}
}
