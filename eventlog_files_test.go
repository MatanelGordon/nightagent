package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestEventLogRotation: a file ends with the record that reached file_mb, and
// the next file is named after the time of its first record.
func TestEventLogRotation(t *testing.T) {
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	padding := strings.Repeat("x", 900)
	t.Run("at the size limit", func(t *testing.T) {
		l := openTestLog(t, at, func(c config) { c["logs"]["file_mb"] = 1 })
		for n := 1; n <= 2200; n++ {
			l.clock.add(time.Millisecond)
			l.emit(filler, where{}, "Filler", fields{"n": n, "text": padding})
		}
		names := l.names(t)
		if len(names) != 3 {
			t.Fatalf("files: %v", names)
		}
		next := 1
		for i, name := range names {
			path := filepath.Join(l.folder, name)
			lines := fileLines(t, path)
			first := parseRecord(t, lines[0])
			if name != logFileName(mustTime(t, first["time"].(string)), 1) {
				t.Errorf("%s begins with a record of %s", name, first["time"])
			}
			for _, line := range lines {
				if n := int(dataOf(parseRecord(t, line))["n"].(float64)); n != next {
					t.Fatalf("%s has record %d where %d belongs", name, n, next)
				}
				next++
			}
			info, err := os.Stat(path)
			must(t, err)
			last := int64(len(lines[len(lines)-1]) + 1)
			if i < len(names)-1 && (info.Size() < megabyte || info.Size()-last >= megabyte) {
				t.Errorf("%s has %d bytes, and %d without its last record", name, info.Size(), info.Size()-last)
			}
		}
	})
	t.Run("two files in one millisecond", func(t *testing.T) {
		l := openTestLog(t, at, func(c config) { c["logs"]["file_mb"] = 1 })
		for n := 1; n <= 2200; n++ {
			l.emit(filler, where{}, "Filler", fields{"n": n, "text": padding})
		}
		want := []string{"nightagent-20261218T100000.000Z.jsonl", "nightagent-20261218T100000.000Z-2.jsonl", "nightagent-20261218T100000.000Z-3.jsonl"}
		if got := l.names(t); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("files: %v", got)
		}
	})
}

// TestEventLogMidnight: a new file starts at midnight in the timezone of the
// settings, also on the days of the time change, and never an empty one.
func TestEventLogMidnight(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	must(t, err)
	local := func(month time.Month, day, hour, minute, second, ms int) time.Time {
		return time.Date(2026, month, day, hour, minute, second, ms*int(time.Millisecond), berlin)
	}
	for _, c := range []struct {
		name   string
		times  []time.Time
		starts []int // the records that begin a file
	}{
		{"winter", []time.Time{local(12, 17, 23, 59, 59, 900), local(12, 18, 0, 0, 0, 0), local(12, 18, 1, 0, 0, 0), local(12, 20, 12, 0, 0, 0)}, []int{0, 1, 3}},
		{"summer time begins", []time.Time{local(3, 28, 23, 59, 59, 900), local(3, 29, 0, 0, 0, 0), local(3, 29, 23, 59, 59, 900), local(3, 30, 0, 0, 0, 0)}, []int{0, 1, 3}},
		{"summer time ends", []time.Time{local(10, 24, 23, 59, 59, 900), local(10, 25, 0, 0, 0, 0), local(10, 25, 23, 59, 59, 900), local(10, 26, 0, 0, 0, 0)}, []int{0, 1, 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := openTestLog(t, c.times[0], func(c config) { c["schedule"]["timezone"] = "Europe/Berlin" })
			for n, at := range c.times {
				l.clock.set(at)
				l.emit(filler, where{}, "Filler", fields{"n": n})
			}
			var want []string
			for _, start := range c.starts {
				want = append(want, logFileName(c.times[start], 1))
			}
			if got := l.names(t); strings.Join(got, " ") != strings.Join(want, " ") {
				t.Errorf("files %v, want %v", got, want)
			}
		})
	}
	t.Run("another timezone in the settings", func(t *testing.T) {
		newYork, err := time.LoadLocation("America/New_York")
		must(t, err)
		start := local(12, 18, 12, 0, 0, 0)
		l := openTestLog(t, start, func(c config) { c["schedule"]["timezone"] = "Europe/Berlin" })
		l.emit(filler, where{}, "Filler", fields{"n": 0})
		l.s.values["schedule"]["timezone"] = "America/New_York"
		must(t, l.s.validate())
		l.configure(l.s)
		for n, at := range []time.Time{time.Date(2026, 12, 18, 23, 59, 0, 0, newYork), time.Date(2026, 12, 19, 0, 0, 0, 0, newYork)} {
			l.clock.set(at)
			l.emit(filler, where{}, "Filler", fields{"n": n + 1})
		}
		if got := l.names(t); len(got) != 2 || got[1] != logFileName(time.Date(2026, 12, 19, 0, 0, 0, 0, newYork), 1) {
			t.Errorf("files: %v", got)
		}
	})
}

// TestEventLogRestart: a start continues the newest file only if it is from
// today, below the limit and a file, after it cut off a half line.
func TestEventLogRestart(t *testing.T) {
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	morning := now.Add(-6 * time.Hour)
	two := []string{recordLine(morning, "service.started"), recordLine(morning.Add(time.Second), "run.paused")}
	big := make([]string, 1100)
	for i := range big {
		big[i] = strings.TrimSuffix(recordLine(morning, "run.paused"), "}") + `,"data":{"text":"` + strings.Repeat("b", 900) + `"}}`
	}
	for _, c := range []struct {
		name      string
		prepare   func(t *testing.T, folder string) string
		continued bool
		lines     int // of the old file afterwards, with the new record if it was continued
	}{
		{"from today", func(t *testing.T, folder string) string { return putLogFile(t, folder, morning, two, 0) }, true, 3},
		{"from yesterday", func(t *testing.T, folder string) string { return putLogFile(t, folder, now.Add(-24*time.Hour), two, 0) }, false, 2},
		{"above the limit", func(t *testing.T, folder string) string { return putLogFile(t, folder, morning, big, 0) }, false, 1100},
		{"half a line", func(t *testing.T, folder string) string {
			path := putLogFile(t, folder, morning, two, 0)
			appendTo(t, path, `{"time":"2026-12-18T09:00:02.000Z","level":"in`)
			return path
		}, true, 3},
		{"empty", func(t *testing.T, folder string) string { return putLogFile(t, folder, morning, nil, 0) }, true, 1},
		{"a folder", func(t *testing.T, folder string) string {
			path := filepath.Join(folder, logFileName(morning, 1))
			must(t, os.MkdirAll(filepath.Join(path, "inside"), 0750))
			return path
		}, false, -1},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testSettings(t, func(c config) { c["logs"]["file_mb"] = 1 })
			old := c.prepare(t, s.folder("logs"))
			l := newTestLog(t, s, now)
			l.open(s)
			l.emit(runResumed, where{Run: "r"}, "Resumed", nil)
			if names := l.names(t); c.continued == slices.Contains(names, logFileName(now, 1)) {
				t.Errorf("files: %v", names)
			}
			if c.lines >= 0 {
				lines := fileLines(t, old)
				if len(lines) != c.lines {
					t.Errorf("the old file has %d lines", len(lines))
				}
				for _, line := range lines {
					parseRecord(t, line)
				}
			} else if info, err := os.Stat(filepath.Join(old, "inside")); err != nil || !info.IsDir() {
				t.Error("the folder was changed")
			}
			if last := l.records(t); last[len(last)-1]["event"] != "run.resumed" {
				t.Errorf("the newest record is %v", last[len(last)-1])
			}
		})
	}
}

// TestEventLogPrevious: the last record of the newest file says how the last
// stop went, and when.
func TestEventLogPrevious(t *testing.T) {
	at := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name, want string
		end        func(l *testLog)
	}{
		{"clean", "clean", func(l *testLog) {
			l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 60})
		}},
		{"failed", "failed", func(l *testLog) {
			l.close(serviceFailed, "NightAgent stopped because of an error", fields{"phase": "running", "err": "address in use"})
		}},
		{"unclean", "unclean", func(l *testLog) { l.emit(runPaused, where{Run: "r"}, "Paused", nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testSettings(t, nil)
			first := newTestLog(t, s, at)
			first.open(s)
			first.emit(runPaused, where{Run: "r"}, "Paused", nil)
			first.clock.add(time.Minute)
			c.end(first)
			first.release()
			later := newTestLog(t, s, at.Add(time.Hour))
			if got := later.open(s); got.Stop != c.want || !got.At.Equal(at.Add(time.Minute)) {
				t.Errorf("previous: %+v", got)
			}
		})
	}
	t.Run("no file", func(t *testing.T) {
		l := newTestLog(t, testSettings(t, nil), at)
		if got := l.open(l.s); got.Stop != "none" || !got.At.IsZero() {
			t.Errorf("previous: %+v", got)
		}
		folder := newTestLog(t, testSettings(t, nil), at)
		must(t, os.MkdirAll(filepath.Join(folder.folder, logFileName(at, 1)), 0750))
		if got := folder.open(folder.s); got.Stop != "none" {
			t.Errorf("only a folder with the name of a file: %+v", got)
		}
		empty := newTestLog(t, testSettings(t, nil), at)
		putLogFile(t, empty.folder, at, nil, 0)
		if got := empty.open(empty.s); got.Stop != "unclean" {
			t.Errorf("a file without a record: %+v", got)
		}
	})
}

// TestEventLogFileGone: a file in use that is removed, a removed folder and an
// empty share each give a new file after tick.
func TestEventLogFileGone(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	l := openTestLog(t, noon, nil)
	share := l.s.path(l.s.str("folders", "share"))
	next := 0
	write := func() {
		next++
		l.clock.add(time.Second)
		l.emit(filler, where{}, "Filler", fields{"n": next})
	}
	for _, c := range []struct {
		name   string
		remove func() error
	}{
		{"the file", func() error { return os.Remove(filepath.Join(l.folder, l.names(t)[0])) }},
		{"the folder", func() error { return os.RemoveAll(l.folder) }},
		{"another folder", func() error {
			if err := os.Rename(l.folder, l.folder+".old"); err != nil {
				return err
			}
			return os.Mkdir(l.folder, 0750)
		}},
		{"everything in the share", func() error {
			items, err := os.ReadDir(share)
			for _, item := range items {
				err = errors.Join(err, os.RemoveAll(filepath.Join(share, item.Name())))
			}
			return err
		}},
	} {
		write()
		must(t, c.remove())
		write() // lost: it goes to the removed file
		l.tick(l.clock.now())
		write()
		write()
		records := l.records(t)
		if len(records) != 2 || dataOf(records[0])["n"] != float64(next-1) {
			t.Errorf("after removing %s: %v", c.name, records)
		}
	}
	// A file that comes back under the same name, such as a copy restored or
	// synced into its place, is not the one in use. It stays as it is.
	write()
	current := filepath.Join(l.folder, l.names(t)[0])
	content, err := os.ReadFile(current)
	must(t, err)
	must(t, os.WriteFile(current+".copy", content, 0640))
	must(t, os.Rename(current+".copy", current))
	l.tick(l.clock.now())
	write()
	if after, err := os.ReadFile(current); err != nil || string(after) != string(content) {
		t.Errorf("the copy was changed: %v", err)
	}
	if names := l.names(t); len(names) != 2 || len(fileLines(t, filepath.Join(l.folder, names[1]))) != 1 {
		t.Errorf("after a copy in its place: %v", names)
	}
}

// TestEventLogFileGoneBeforeWrite: a file in use that was removed since the
// last tick gets neither the folded records that are due nor the last record.
func TestEventLogFileGoneBeforeWrite(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	t.Run("folded records at tick", func(t *testing.T) {
		l := openTestLog(t, noon, nil)
		for i := 0; i < 3; i++ {
			l.clock.set(noon.Add(time.Duration(i) * time.Minute))
			l.emit(reportFailed, where{Run: "r", Step: "s"}, "The report failed", fields{"retry_at": noon, "calls": 1, "status": 500, "err": "KV cache full"})
		}
		must(t, os.Remove(filepath.Join(l.folder, l.names(t)[0])))
		l.clock.set(noon.Add(10 * time.Minute))
		l.tick(l.clock.now())
		if records := l.records(t); len(records) != 1 || records[0]["repeats"] != 2.0 {
			t.Errorf("records after the tick: %v", records)
		}
	})
	t.Run("the last record at close", func(t *testing.T) {
		s := testSettings(t, nil)
		first := newTestLog(t, s, noon)
		first.open(s)
		first.emit(runPaused, where{Run: "r"}, "Paused", nil)
		first.emit(loginRefused, where{}, "A wrong password", fields{"address": "192.0.2.7", "err": "wrong name or password"})
		first.emit(loginRefused, where{}, "A wrong password", fields{"address": "192.0.2.7", "err": "wrong name or password"})
		must(t, os.Remove(filepath.Join(first.folder, first.names(t)[0])))
		first.clock.add(time.Second)
		first.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
		if got := recordEvents(first.records(t)); got != "login.refused service.stopped" {
			t.Errorf("records after the stop: %s", got)
		}
		later := newTestLog(t, s, noon.Add(time.Hour))
		if got := later.open(s); got.Stop != "clean" || !got.At.Equal(noon.Add(time.Second)) {
			t.Errorf("previous: %+v", got)
		}
	})
}

// uncuttable is a log file whose half line cannot be cut off.
type uncuttable struct{ logFile }

func (uncuttable) Truncate(int64) error {
	return &os.PathError{Op: "truncate", Path: "log", Err: syscall.EPERM}
}

// TestEventLogRestartUncut: a newest file whose half line cannot be cut off is
// left as it is, and the records go to a new file. That is no log.write_failed,
// because the log can be written and nothing is missed (review 2, log-7); the
// reader counts the half line as damaged.
func TestEventLogRestartUncut(t *testing.T) {
	now := time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)
	s := testSettings(t, nil)
	old := putLogFile(t, s.folder("logs"), now.Add(-time.Hour), []string{recordLine(now.Add(-time.Hour), "run.paused")}, 0)
	appendTo(t, old, `{"time":"2026-12-18T14:00:02.000Z","level":"in`)
	before, err := os.ReadFile(old)
	must(t, err)
	l := newTestLog(t, s, now)
	l.openFile = func(path string, flag int, perm os.FileMode) (logFile, error) {
		f, err := openLogFile(path, flag, perm)
		if err != nil {
			return nil, err
		}
		return uncuttable{f}, nil
	}
	var seen []record
	l.seen = func(r record) { seen = append(seen, r) }
	l.open(s)
	l.emit(runResumed, where{Run: "r"}, "Resumed", nil)
	if after, err := os.ReadFile(old); err != nil || string(after) != string(before) {
		t.Errorf("the old file was changed: %v", err)
	}
	if names := l.names(t); len(names) != 2 || names[1] != logFileName(now, 1) {
		t.Errorf("files: %v", names)
	}
	if journal := l.journal.String(); strings.Contains(journal, "log.write_failed") || !strings.Contains(journal, "run.resumed") {
		t.Errorf("journal:\n%s", journal)
	}
	if len(seen) != 1 || seen[0].Event != "run.resumed" {
		t.Errorf("seen: %v", seen)
	}
	if lines := fileLines(t, filepath.Join(l.folder, logFileName(now, 1))); len(lines) != 1 || strings.Contains(lines[0], "log.write_failed") {
		t.Errorf("the new file: %v", lines)
	}
	if h := l.health(); !h.Writable {
		t.Errorf("health: %+v", h)
	}
}
