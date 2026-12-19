package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	stdatomic "sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

// testClock is a clock that a test moves by hand.
type testClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *testClock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = at
}

func (c *testClock) add(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
	return c.at
}

// lockedBuffer is a journal that several goroutines may write.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// testLog is a log of its own for one test, on the share of the settings, with
// a clock of the test and its own journal. It has no goroutine, so only tick
// moves it.
type testLog struct {
	*eventLog
	s       *settings
	clock   *testClock
	journal *lockedBuffer
	folder  string
}

func newTestLog(t testing.TB, s *settings, at time.Time) *testLog {
	clock := &testClock{at: at}
	journal := &lockedBuffer{}
	l := newEventLog(journal)
	l.now = clock.now
	l.every = 0
	t.Cleanup(l.release)
	return &testLog{eventLog: l, s: s, clock: clock, journal: journal, folder: s.folder("logs")}
}

// openTestLog makes settings with extra and opens a log on them.
func openTestLog(t *testing.T, at time.Time, extra func(config)) *testLog {
	t.Helper()
	l := newTestLog(t, testSettings(t, extra), at)
	l.open(l.s)
	return l
}

// release closes the file without a last record, as a process that is killed.
func (l *eventLog) release() {
	l.stopTicking()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.drop()
	l.state = logClosed
}

// names are the log files of the folder, oldest first, without folders that
// have the name of one.
func (l *testLog) names(t testing.TB) []string {
	t.Helper()
	entries, err := listLogFiles(l.folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.regular {
			names = append(names, e.name)
		}
	}
	return names
}

// fileLines are the lines of one log file. The last one must end the file.
func fileLines(t testing.TB, path string) []string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(content) == 0 {
		return nil
	}
	if content[len(content)-1] != '\n' {
		t.Fatalf("%s ends in half a line", filepath.Base(path))
	}
	return strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")
}

// lines are the lines of all log files, oldest first.
func (l *testLog) lines(t testing.TB) []string {
	t.Helper()
	var lines []string
	for _, name := range l.names(t) {
		lines = append(lines, fileLines(t, filepath.Join(l.folder, name))...)
	}
	return lines
}

// parseRecord reads one line as a record. A line that is no JSON object fails the test.
func parseRecord(t testing.TB, line string) map[string]any {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatalf("not a record: %v\n%.300s", err, line)
	}
	return r
}

// records are the lines of all log files as JSON objects.
func (l *testLog) records(t testing.TB) []map[string]any {
	t.Helper()
	var records []map[string]any
	for _, line := range l.lines(t) {
		records = append(records, parseRecord(t, line))
	}
	return records
}

func recordEvents(records []map[string]any) string {
	var names []string
	for _, r := range records {
		names = append(names, r["event"].(string))
	}
	return strings.Join(names, " ")
}

func dataOf(r map[string]any) map[string]any {
	data, _ := r["data"].(map[string]any)
	return data
}

// filler is an event that only these tests write, outside the registry.
var filler = &eventDef{Name: "test.filler", Level: "info", Meaning: "A record of a test", Fields: []fieldDef{field("n", "Its number"), field("text?", "Padding")}}

// putLogFile makes a log file with the time of its first record in its name,
// the given lines, and a size of at least size bytes, as a sparse file.
func putLogFile(t testing.TB, folder string, at time.Time, lines []string, size int64) string {
	t.Helper()
	if err := os.MkdirAll(folder, 0750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, logFileName(at, 1))
	content := ""
	for _, line := range lines {
		content += line + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0640); err != nil {
		t.Fatal(err)
	}
	if size > int64(len(content)) {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func recordLine(at time.Time, event string) string {
	return fmt.Sprintf(`{"time":%q,"level":"info","event":%q,"message":"m","src":"x.go:1"}`, at.UTC().Format(recordTimeLayout), event)
}

// TestEventLogRecord: a record is exactly the line of section 6.1, with its
// texts cut and the whole of it below 16 KB.
func TestEventLogRecord(t *testing.T) {
	at := time.Date(2026, 12, 18, 19, 4, 5, 123456789, time.UTC)
	l := openTestLog(t, at, nil)
	_, _, line, _ := runtime.Caller(0)
	l.emit(stepFailed, where{Run: "2026-12-18_1700", Step: "02a-refactor.md"}, "02a-refactor failed after 4 attempts: the harness reported: tests failed", fields{"cause": "attempt", "phase": "run", "err": errors.New("the harness reported: tests failed"), "exit_code": 1, "attempts": 4, "waits": 0, "duration_s": 75, "answer_saved": false, "last_lines": []string{"FAIL TestNight <b>", "exit status 1"}})
	want := `{"time":"2026-12-18T19:04:05.123Z","level":"error","event":"step.failed","run":"2026-12-18_1700","step":"02a-refactor.md","message":"02a-refactor failed after 4 attempts: the harness reported: tests failed","src":"eventlog_test.go:` + strconv.Itoa(line+1) + `","data":{"cause":"attempt","phase":"run","exit_code":1,"attempts":4,"waits":0,"duration_s":75,"answer_saved":false,"last_lines":["FAIL TestNight <b>","exit status 1"],"err":"the harness reported: tests failed"}}`
	if got := l.lines(t); len(got) != 1 || got[0] != want {
		t.Fatalf("record:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}

	t.Run("without data, with times and lists", func(t *testing.T) {
		l := openTestLog(t, at, nil)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.emit(worktreeKept, where{Schedule: "weekly"}, "Kept", fields{"count": 1, "kept": []map[string]string{{"path": "/w/a", "reason": "dirty"}}, "err": "dirty", "since": at.Add(time.Minute)})
		lines := l.lines(t)
		if len(lines) != 2 || !strings.HasPrefix(lines[0], `{"time":"2026-12-18T19:04:05.123Z","level":"info","event":"run.paused","run":"r","message":"Paused","src":"eventlog_test.go:`) || !strings.HasSuffix(lines[0], `"}`) {
			t.Fatalf("a record without data:\n%s", strings.Join(lines, "\n"))
		}
		if !strings.Contains(lines[1], `"data":{"count":1,"kept":[{"path":"/w/a","reason":"dirty"}],"err":"dirty","since":"2026-12-18T19:05:05.123Z"}`) {
			t.Fatalf("a record with a list and a time:\n%s", lines[1])
		}
	})

	t.Run("cut texts", func(t *testing.T) {
		l := openTestLog(t, at, nil)
		umlauts := strings.Repeat("a", maxTextChars-2) + "ü😀 and more"
		emoji := strings.Repeat("ä", maxTextChars-1) + "😀😀"
		long := strings.Repeat("e", 3000)
		l.emit(stepRetrying, where{}, "first\nsecond\r\nthird\tfourth", fields{"err": umlauts, "phase": emoji, "retry_at": at, "failures": 1, "max_retries": 3, "last_lines": []string{long}})
		lines := l.lines(t)
		if len(lines) != 1 {
			t.Fatalf("%d lines for one record", len(lines))
		}
		r := parseRecord(t, lines[0])
		data := dataOf(r)
		for key, want := range map[string]string{
			"err":   strings.Repeat("a", maxTextChars-2) + "ü…",
			"phase": strings.Repeat("ä", maxTextChars-1) + "…",
		} {
			if got := data[key].(string); got != want {
				t.Errorf("%s ends in %q", key, got[len(got)-12:])
			}
		}
		if got := data["last_lines"].([]any)[0].(string); utf8.RuneCountInString(got) != maxTextChars || !strings.HasSuffix(got, "…") {
			t.Errorf("a text of 3,000 characters has %d", utf8.RuneCountInString(got))
		}
		if r["message"] != "first second third fourth" {
			t.Errorf("message %q", r["message"])
		}
		if journal := l.journal.String(); strings.Count(journal, "\n") != 1 {
			t.Errorf("the journal has more than one line:\n%s", journal)
		}
	})

	t.Run("100 KB in data", func(t *testing.T) {
		l := openTestLog(t, at, nil)
		var many []string
		for i := 0; i < 100; i++ {
			many = append(many, fmt.Sprintf("%03d ", i)+strings.Repeat("\x01", 996))
		}
		kept := make([]map[string]string, 100)
		for i := range kept {
			kept[i] = map[string]string{"path": strings.Repeat("p", 1000)}
		}
		l.emit(stepFailed, where{Run: "r", Step: "s"}, "Failed", fields{"cause": "attempt", "err": strings.Repeat("\x02", 3000), "attempts": 1, "waits": 0, "duration_s": 1, "answer_saved": false, "last_lines": many})
		l.emit(worktreeKept, where{}, "Kept", fields{"count": 100, "kept": kept, "err": "dirty"})
		for _, line := range l.lines(t) {
			if len(line)+1 > maxRecordBytes {
				t.Errorf("a record of %d bytes", len(line)+1)
			}
			r := parseRecord(t, line)
			if r["message"] == "" || r["time"] != "2026-12-18T19:04:05.123Z" || dataOf(r)["err"] == nil {
				t.Errorf("the record lost its parts: %.300s", line)
			}
		}
	})
}

// emitLevels writes one record of each level and service.started.
func emitLevels(l *testLog) {
	l.emit(runStateFailed, where{Run: "r"}, "Not saved", fields{"file": "run.json", "err": "disk full"})
	l.emit(stepRetrying, where{Run: "r", Step: "s"}, "Retries", fields{"phase": "run", "failures": 1, "max_retries": 3, "retry_at": l.clock.now(), "err": "failed"})
	l.emit(runPaused, where{Run: "r"}, "Paused", nil)
	l.emit(modelCalled, where{}, "One call", fields{"purpose": "report", "endpoint": "/v1/chat/completions", "duration_ms": 3})
	l.emit(serviceStarted, where{}, "NightAgent 0.1.1 listening on 127.0.0.1:8080", fields{"version": "0.1.1", "mode": "serve", "address": "127.0.0.1:8080", "previous_stop": "none", "runs": 0})
}

// TestLogLevel: a level lets through what is at least as important, from the
// next record on, and service.* always.
func TestLogLevel(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	want := map[string]string{
		"error": "run.state_failed service.started",
		"warn":  "run.state_failed step.retrying service.started",
		"info":  "run.state_failed step.retrying run.paused service.started",
		"debug": "run.state_failed step.retrying run.paused model.called service.started",
	}
	for _, level := range logLevels {
		t.Run(level, func(t *testing.T) {
			l := openTestLog(t, at, func(c config) { c["logs"]["level"] = level })
			emitLevels(l)
			if got := recordEvents(l.records(t)); got != want[level] {
				t.Errorf("written: %s", got)
			}
		})
	}
	t.Run("a change while running", func(t *testing.T) {
		l := openTestLog(t, at, nil)
		l.emit(modelCalled, where{}, "Not written", fields{"purpose": "report"})
		l.s.values["logs"]["level"] = "debug"
		l.configure(l.s)
		l.emit(modelCalled, where{}, "Written", fields{"purpose": "report"})
		l.s.values["logs"]["level"] = "error"
		l.configure(l.s)
		l.emit(runPaused, where{Run: "r"}, "Not written", nil)
		l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
		if got := recordEvents(l.records(t)); got != "model.called service.stopped" {
			t.Errorf("written: %s", got)
		}
	})
}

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

func mustTime(t testing.TB, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatal(err)
	}
	return at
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

// TestEventLogRemoval: files go by the time in their name, then the oldest
// until all are below total_mb; never the file in use or a file of others.
func TestEventLogRemoval(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	// aged makes old files whose file times say the opposite of their names.
	aged := func(t *testing.T, folder string) map[string]string {
		paths := map[string]string{}
		for _, c := range []struct {
			name string
			age  time.Duration
			mod  time.Time
		}{{"29", 29 * day, now.Add(-40 * day)}, {"30", 30 * day, now.Add(-40 * day)}, {"31", 31 * day, now}, {"31 old", 31*day + time.Hour, now.Add(-40 * day)}} {
			paths[c.name] = putLogFile(t, folder, now.Add(-c.age), []string{recordLine(now.Add(-c.age), "run.paused")}, 1024)
			must(t, os.Chtimes(paths[c.name], c.mod, c.mod))
		}
		return paths
	}
	exists := func(path string) bool {
		_, err := os.Lstat(path)
		return err == nil
	}
	// removed are the records about removal in the file that the log wrote.
	removed := func(t *testing.T, l *testLog) []map[string]any {
		var found []map[string]any
		for _, line := range fileLines(t, filepath.Join(l.folder, logFileName(now, 1))) {
			r := parseRecord(t, line)
			if r["event"] == "log.removed" || r["event"] == "log.remove_failed" {
				found = append(found, r)
			}
		}
		return found
	}

	t.Run("by the time in the name", func(t *testing.T) {
		s := testSettings(t, nil)
		paths := aged(t, s.folder("logs"))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		if exists(paths["31"]) || exists(paths["31 old"]) || !exists(paths["30"]) || !exists(paths["29"]) {
			t.Errorf("29 %v, 30 %v, 31 %v, 31 old %v", exists(paths["29"]), exists(paths["30"]), exists(paths["31"]), exists(paths["31 old"]))
		}
		found := removed(t, l)
		if len(found) != 1 || fmt.Sprint(dataOf(found[0])) != "map[because:age bytes:2048 files:2 kind:records]" {
			t.Errorf("records: %v", found)
		}
		l.configure(l.s)
		l.tick(now)
		if len(removed(t, l)) != 1 {
			t.Error("a round removed nothing and was written down")
		}
	})
	t.Run("keep_days 0", func(t *testing.T) {
		s := testSettings(t, func(c config) { c["logs"]["keep_days"] = 0 })
		paths := aged(t, s.folder("logs"))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		for name, path := range paths {
			if !exists(path) {
				t.Errorf("%s was removed", name)
			}
		}
		if found := removed(t, l); len(found) != 0 {
			t.Errorf("records: %v", found)
		}
	})
	t.Run("by size", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		var paths []string
		for i := 25; i >= 1; i-- {
			paths = append(paths, putLogFile(t, folder, now.Add(-time.Duration(i)*time.Hour), nil, 10*megabyte))
		}
		foreign := filepath.Join(folder, "notes.txt")
		must(t, os.WriteFile(foreign, nil, 0640))
		must(t, os.Truncate(foreign, 300*megabyte))
		almost := filepath.Join(folder, "nightagent-latest.jsonl")
		must(t, os.WriteFile(almost, []byte("x\n"), 0640))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		// 25 files of 10 MB and the one in use: six go, and 200 MB of them stay.
		for i, path := range paths {
			if exists(path) != (i >= 6) {
				t.Errorf("file %d: there %v", i, exists(path))
			}
		}
		if !exists(foreign) || !exists(almost) {
			t.Error("a file of others was removed")
		}
		found := removed(t, l)
		if len(found) != 1 || dataOf(found[0])["files"] != 6.0 || dataOf(found[0])["bytes"] != float64(60*megabyte) || dataOf(found[0])["because"] != "size" {
			t.Errorf("records: %v", found)
		}
	})
	t.Run("the file in use alone is above the total", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		var paths []string
		for i := 3; i >= 1; i-- {
			paths = append(paths, putLogFile(t, folder, now.Add(-time.Duration(48+i)*time.Hour), []string{recordLine(now, "run.paused")}, 0))
		}
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		current := filepath.Join(folder, l.names(t)[3])
		must(t, os.Truncate(current, 210*megabyte))
		l.tick(now)
		if names := l.names(t); len(names) != 1 || filepath.Join(folder, names[0]) != current {
			t.Errorf("left: %v", names)
		}
	})
	t.Run("a file that cannot be removed", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		paths := aged(t, folder)
		blocked := filepath.Join(folder, logFileName(now.Add(-35*day), 1))
		must(t, os.MkdirAll(filepath.Join(blocked, "inside"), 0750))
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.tick(now)
		if exists(paths["31"]) || !exists(blocked) {
			t.Errorf("31 %v, blocked %v", exists(paths["31"]), exists(blocked))
		}
		found := removed(t, l)
		if len(found) != 2 || found[0]["event"] != "log.removed" || found[1]["event"] != "log.remove_failed" {
			t.Fatalf("records: %v", found)
		}
		failed := dataOf(found[1])
		if failed["kind"] != "records" || failed["files"] != 1.0 || fmt.Sprint(failed["paths"]) != "["+blocked+"]" || failed["err"] == "" {
			t.Errorf("log.remove_failed: %v", failed)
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

func appendTo(t testing.TB, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteString(text); err != nil {
		t.Fatal(err)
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

// TestEventLogClock: when the clock goes back, the time of the last record is
// repeated, also after a restart.
func TestEventLogClock(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	l := openTestLog(t, noon, nil)
	for _, at := range []time.Time{noon, noon.Add(-time.Hour), noon.Add(-30 * time.Minute), noon.Add(time.Second)} {
		l.clock.set(at)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
	}
	l.release()
	later := newTestLog(t, l.s, noon.Add(-2*time.Hour))
	later.open(l.s)
	later.emit(runResumed, where{Run: "r"}, "Resumed", nil)
	var times []string
	for _, r := range later.records(t) {
		times = append(times, r["time"].(string))
	}
	if got := strings.Join(times, " "); got != "2026-12-18T12:00:00.000Z 2026-12-18T12:00:00.000Z 2026-12-18T12:00:00.000Z 2026-12-18T12:00:01.000Z 2026-12-18T12:00:01.000Z" {
		t.Errorf("times: %s", got)
	}
}

// TestEventLogFold: repeats of a folding event within ten minutes become one
// more record with repeats, since and until; everything that differs is apart.
func TestEventLogFold(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	failed := func(l *testLog, run string, status int) {
		l.emit(reportFailed, where{Run: run, Step: "s"}, fmt.Sprintf("The report failed at %s", l.clock.now().Format("15:04:05")), fields{"retry_at": l.clock.now().Add(5 * time.Minute), "calls": 1, "status": status, "err": "KV cache full"})
	}
	l := openTestLog(t, noon, nil)
	for i := 0; i < 12; i++ {
		l.clock.set(noon.Add(time.Duration(i) * 49 * time.Second))
		failed(l, "r", 500)
		l.emit(stepRetrying, where{Run: "r", Step: "s"}, "Retries", fields{"phase": "run", "failures": i + 1, "max_retries": 12, "retry_at": noon, "err": "failed"})
		if i == 5 {
			failed(l, "r", 503)
			failed(l, "r2", 500)
		}
	}
	l.tick(noon.Add(10*time.Minute - time.Millisecond))
	if got := l.records(t); len(got) != 15 {
		t.Errorf("%d records before ten minutes", len(got))
	}
	l.clock.set(noon.Add(10 * time.Minute))
	l.tick(l.clock.now())
	records := l.records(t)
	var folded, retrying int
	for _, r := range records {
		switch {
		case r["event"] == "step.retrying":
			retrying++
		case r["repeats"] != nil:
			folded++
			if r["repeats"] != 11.0 || r["since"] != "2026-12-18T12:00:49.000Z" || r["until"] != "2026-12-18T12:08:59.000Z" || r["message"] != "The report failed at 12:08:59" || r["time"] != "2026-12-18T12:10:00.000Z" || r["run"] != "r" || dataOf(r)["status"] != 500.0 {
				t.Errorf("folded: %v", r)
			}
		}
	}
	if retrying != 12 || folded != 1 || len(records) != 16 {
		t.Errorf("%d records, %d of step.retrying, %d folded", len(records), retrying, folded)
	}
	// After the ten minutes the next one is written at once again.
	l.clock.add(time.Minute)
	failed(l, "r", 500)
	if got := l.records(t); got[len(got)-1]["repeats"] != nil || got[len(got)-1]["event"] != "report.failed" {
		t.Errorf("the next one: %v", got[len(got)-1])
	}

	t.Run("the service stops in between", func(t *testing.T) {
		l := openTestLog(t, noon, nil)
		for i := 0; i < 3; i++ {
			l.clock.add(time.Second)
			failed(l, "r", 500)
		}
		l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 3})
		records := l.records(t)
		if got := recordEvents(records); got != "report.failed report.failed service.stopped" || records[1]["repeats"] != 2.0 {
			t.Errorf("records: %v", records)
		}
	})
}

// failingFile is a log file whose writes fail while broken is set: the first
// one after half of its line, as on a full disk.
type failingFile struct {
	logFile
	broken *stdatomic.Bool
	halves *stdatomic.Int32
}

func (f failingFile) Write(p []byte) (int, error) {
	if !f.broken.Load() {
		return f.logFile.Write(p)
	}
	if f.halves.Add(1) == 1 {
		n, _ := f.logFile.Write(p[:len(p)/2])
		return n, &os.PathError{Op: "write", Path: "log", Err: syscall.ENOSPC}
	}
	return 0, &os.PathError{Op: "write", Path: "log", Err: syscall.ENOSPC}
}

// breakable lets a log write through failingFile.
func breakable(l *eventLog) *stdatomic.Bool {
	broken := &stdatomic.Bool{}
	halves := &stdatomic.Int32{}
	l.openFile = func(path string, flag int, perm os.FileMode) (logFile, error) {
		f, err := openLogFile(path, flag, perm)
		if err != nil {
			return nil, err
		}
		return failingFile{logFile: f, broken: broken, halves: halves}, nil
	}
	return broken
}

// TestEventLogReadOnly: a log that cannot be written goes on in the journal,
// says so once, and counts what the files missed when they work again.
func TestEventLogReadOnly(t *testing.T) {
	noon := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	t.Run("the writer fails", func(t *testing.T) {
		l := newTestLog(t, testSettings(t, nil), noon)
		broken := breakable(l.eventLog)
		l.open(l.s)
		l.emit(filler, where{}, "Before", fields{"n": 0})
		broken.Store(true)
		for n := 1; n <= 100; n++ {
			l.clock.add(time.Second)
			l.emit(filler, where{}, "Missed", fields{"n": n})
		}
		journal := l.journal.String()
		if strings.Count(journal, "ERROR log.write_failed") != 1 || strings.Count(journal, "INFO test.filler") != 101 || !strings.Contains(journal, "n=100") {
			t.Errorf("journal:\n%.2000s", journal)
		}
		h := l.health()
		if h.Writable || !strings.Contains(h.Error, "no space left") || !h.Since.Equal(noon.Add(time.Second)) {
			t.Errorf("health: %+v", h)
		}
		l.tick(l.clock.now())
		if h := l.health(); h.Writable {
			t.Error("writable while the writer still fails")
		}
		broken.Store(false)
		l.clock.add(10 * time.Second)
		l.tick(l.clock.now())
		l.emit(filler, where{}, "After", fields{"n": 101})
		records := l.records(t)
		if got := recordEvents(records); got != "test.filler log.write_resumed test.filler" {
			t.Fatalf("records: %s", got)
		}
		resumed := dataOf(records[1])
		if resumed["missed"] != 100.0 || resumed["since_at"] != "2026-12-18T12:00:01.000Z" || !strings.Contains(resumed["err"].(string), "no space left") {
			t.Errorf("log.write_resumed: %v", resumed)
		}
		if h := l.health(); !h.Writable || h.Error != "" {
			t.Errorf("health: %+v", h)
		}
	})
	t.Run("the folder is a file at the start", func(t *testing.T) {
		s := testSettings(t, nil)
		folder := s.folder("logs")
		must(t, os.WriteFile(folder, []byte("not a folder"), 0640))
		l := newTestLog(t, s, noon)
		l.open(s)
		if h := l.health(); h.Writable || h.Error == "" {
			t.Errorf("health: %+v", h)
		}
		for n := 1; n <= 3; n++ {
			l.emit(filler, where{}, "Missed", fields{"n": n})
		}
		must(t, os.Remove(folder))
		l.clock.add(10 * time.Second)
		l.tick(l.clock.now())
		records := l.records(t)
		if got := recordEvents(records); got != "log.write_resumed" || dataOf(records[0])["missed"] != 3.0 {
			t.Errorf("records: %v", records)
		}
		if journal := l.journal.String(); strings.Count(journal, "ERROR log.write_failed") != 1 || strings.Count(journal, "INFO test.filler") != 3 {
			t.Errorf("journal:\n%s", journal)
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
}

// TestEventLogJournal: each record is one readable line in the journal.
func TestEventLogJournal(t *testing.T) {
	l := openTestLog(t, time.Date(2026, 12, 18, 17, 0, 0, 0, time.UTC), func(c config) { c["logs"]["level"] = "debug" })
	l.emit(stepFailed, where{Run: "2026-12-18_1700", Step: "02a-refactor.md"}, "02a-refactor failed after 4 attempts", fields{"cause": "attempt", "exit_code": 1, "attempts": 4, "err": "tests failed"})
	emitLevels(l)
	for i := 0; i < 3; i++ {
		l.emit(loginRefused, where{}, "A wrong password", fields{"address": "192.0.2.7", "err": "wrong name or password"})
	}
	l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 5})
	want := []string{
		`ERROR step.failed run=2026-12-18_1700 step=02a-refactor.md 02a-refactor failed after 4 attempts · cause=attempt exit_code=1 attempts=4 err="tests failed"`,
		`ERROR run.state_failed run=r Not saved · file=run.json err="disk full"`,
		`WARN step.retrying run=r step=s Retries · phase=run failures=1 max_retries=3 retry_at=2026-12-18T17:00:00Z err=failed`,
		`INFO run.paused run=r Paused`,
		`DEBUG model.called One call · endpoint=/v1/chat/completions duration_ms=3 purpose=report`,
		`INFO service.started NightAgent 0.1.1 listening on 127.0.0.1:8080 · version=0.1.1 mode=serve address=127.0.0.1:8080 previous_stop=none runs=0`,
		`WARN login.refused A wrong password · address=192.0.2.7 err="wrong name or password"`,
		`WARN login.refused A wrong password · address=192.0.2.7 err="wrong name or password" repeats=2 since=2026-12-18T17:00:00Z until=2026-12-18T17:00:00Z`,
		`INFO service.stopped NightAgent stopped · mode=serve reason=signal uptime_s=5`,
	}
	if got := strings.Split(strings.TrimSuffix(l.journal.String(), "\n"), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("journal:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestEventLogTwoProcesses: a second process without the lock writes to its
// journal only, and a newest file that cannot be opened is left as it is.
func TestEventLogTwoProcesses(t *testing.T) {
	if dir := os.Getenv("NIGHTAGENT_TEST_SECOND"); dir != "" {
		c := defaults()
		c["folders"]["share"] = dir
		s, err := effective(filepath.Join(dir, "nightagent.yaml"), c)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
		events.journal = os.Stderr
		err = serve(context.Background(), s, net.Listen)
		fmt.Fprintln(os.Stderr, "serve:", err)
		os.Exit(0)
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	t.Run("a second process", func(t *testing.T) {
		s := testSettings(t, func(c config) { c["server"]["port"] = 29211 })
		lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
		must(t, err)
		defer lock.Close()
		l := newTestLog(t, s, now)
		l.open(s)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		before := l.lines(t)
		cmd := exec.Command(os.Args[0], "-test.run=^TestEventLogTwoProcesses$")
		cmd.Env = append(os.Environ(), "NIGHTAGENT_TEST_SECOND="+s.path(s.str("folders", "share")))
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		must(t, cmd.Run())
		if !strings.Contains(stderr.String(), "ERROR service.failed") || !strings.Contains(stderr.String(), "already owned") {
			t.Errorf("the journal of the second process:\n%s", stderr.String())
		}
		if names, after := l.names(t), l.lines(t); len(names) != 1 || strings.Join(after, "\n") != strings.Join(before, "\n") {
			t.Errorf("the second process changed the files: %v", names)
		}
	})
	t.Run("a newest file that cannot be opened", func(t *testing.T) {
		for _, c := range []struct {
			name    string
			prepare func(t *testing.T, folder string) string
		}{
			{"a folder", func(t *testing.T, folder string) string {
				path := filepath.Join(folder, logFileName(now.Add(-time.Hour), 1))
				must(t, os.MkdirAll(filepath.Join(path, "inside"), 0750))
				return path
			}},
			{"read-only", func(t *testing.T, folder string) string {
				if os.Geteuid() == 0 {
					t.Skip("root can write a read-only file")
				}
				path := putLogFile(t, folder, now.Add(-time.Hour), []string{recordLine(now.Add(-time.Hour), "run.paused")}, 0)
				must(t, os.Chmod(path, 0440))
				return path
			}},
		} {
			t.Run(c.name, func(t *testing.T) {
				s := testSettings(t, nil)
				old := c.prepare(t, s.folder("logs"))
				before, err := os.Lstat(old)
				must(t, err)
				l := newTestLog(t, s, now)
				l.open(s)
				l.emit(runPaused, where{Run: "r"}, "Paused", nil)
				after, err := os.Lstat(old)
				must(t, err)
				if names := l.names(t); names[len(names)-1] != logFileName(now, 1) || after.Size() != before.Size() || after.Mode() != before.Mode() {
					t.Errorf("files: %v", names)
				}
			})
		}
	})
}

// TestEventLogKilled: a process that is killed while it writes leaves only
// lines that can be read, and loses at most the record it was writing.
func TestEventLogKilled(t *testing.T) {
	if folder := os.Getenv("NIGHTAGENT_TEST_KILLED"); folder != "" {
		writeUntilKilled(folder, os.Getenv("NIGHTAGENT_TEST_ROUND"))
		return
	}
	const killAfter = 500
	s := testSettings(t, nil)
	folder := s.folder("logs")
	for round := 1; round <= 5; round++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestEventLogKilled$")
		cmd.Env = append(os.Environ(), "NIGHTAGENT_TEST_KILLED="+folder, "NIGHTAGENT_TEST_ROUND="+strconv.Itoa(round))
		out, err := cmd.StdoutPipe()
		must(t, err)
		must(t, cmd.Start())
		numbers := bufio.NewScanner(out)
		written := 0
		for numbers.Scan() {
			if n, err := strconv.Atoi(numbers.Text()); err == nil {
				written = n
			}
			if written >= killAfter {
				must(t, cmd.Process.Signal(syscall.SIGKILL))
				break
			}
		}
		for numbers.Scan() {
			if n, err := strconv.Atoi(numbers.Text()); err == nil {
				written = n
			}
		}
		cmd.Wait()
		if written < killAfter {
			t.Fatalf("round %d: the writer stopped after %d records", round, written)
		}
		l := newTestLog(t, s, time.Now())
		if previous := l.open(s); previous.Stop != "unclean" {
			t.Errorf("round %d: the last stop was %q", round, previous.Stop)
		}
		found := map[int]bool{}
		for _, r := range l.records(t) {
			if r["run"] == strconv.Itoa(round) {
				found[int(dataOf(r)["n"].(float64))] = true
			}
		}
		for n := 1; n <= written; n++ {
			if !found[n] {
				t.Errorf("round %d: record %d of %d is missing", round, n, written)
				break
			}
		}
		if len(found) > written+1 {
			t.Errorf("round %d: %d records, but only %d were written", round, len(found), written)
		}
		l.release()
	}
}

// writeUntilKilled writes records as fast as it can and prints the number of
// each one that was written.
func writeUntilKilled(folder, round string) {
	c := defaults()
	c["folders"]["logs"] = folder
	s, err := effective(filepath.Join(filepath.Dir(folder), "nightagent.yaml"), c)
	if err != nil {
		fmt.Println(err)
		os.Exit(3)
	}
	l := newEventLog(io.Discard)
	l.open(s)
	out := bufio.NewWriterSize(os.Stdout, 64)
	for n := 1; ; n++ {
		l.emit(filler, where{Run: round}, "A record that is written while the process may be killed", fields{"n": n, "text": strings.Repeat("k", 200)})
		fmt.Fprintln(out, n)
		out.Flush()
	}
}

// TestEventLogConcurrent: many goroutines write while the settings change, and
// every record is one whole line.
func TestEventLogConcurrent(t *testing.T) {
	l := openTestLog(t, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC), func(c config) { c["logs"]["file_mb"] = 1 })
	l.now = time.Now
	other := testSettings(t, func(c config) {
		c["logs"]["level"] = "debug"
		c["logs"]["file_mb"] = 2
		c["logs"]["keep_days"] = 3
		c["schedule"]["timezone"] = "UTC"
	})
	const writers, each = 50, 200
	var wg sync.WaitGroup
	done := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-done:
				return
			default:
			}
			if i%2 == 0 {
				l.configure(other)
			} else {
				l.configure(l.s)
			}
			l.tick(time.Now())
			l.health()
			l.scrubber()
		}
	}()
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for n := 0; n < each; n++ {
				l.emit(filler, where{Run: strconv.Itoa(w)}, "Filler", fields{"n": n, "text": strings.Repeat("c", 200)})
			}
		}(w)
	}
	wg.Wait()
	close(done)
	l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
	seen := map[string]bool{}
	for _, r := range l.records(t) {
		if r["event"] == "test.filler" {
			seen[fmt.Sprint(r["run"], "/", dataOf(r)["n"])] = true
		}
	}
	if len(seen) != writers*each {
		t.Errorf("%d of %d records", len(seen), writers*each)
	}
}

// TestEventLogTicking: the goroutine of open removes old files at the start
// and after a change of the settings, finds a removed file, and ends with close.
func TestEventLogTicking(t *testing.T) {
	now := time.Now()
	s := testSettings(t, nil)
	old := putLogFile(t, s.folder("logs"), now.Add(-40*24*time.Hour), []string{recordLine(now, "run.paused")}, 0)
	l := newTestLog(t, s, now)
	l.now = time.Now
	l.every = 20 * time.Millisecond
	l.open(s)
	eventually(t, "the old file is removed", func() bool { _, err := os.Lstat(old); return err != nil })
	l.emit(runPaused, where{Run: "r"}, "Paused", nil)
	first := l.names(t)
	must(t, os.Remove(filepath.Join(l.folder, first[0])))
	eventually(t, "a new file", func() bool {
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		return len(l.names(t)) == 1 && l.names(t)[0] != first[0]
	})
	l.close(serviceStopped, "NightAgent stopped", fields{"mode": "serve", "reason": "signal", "uptime_s": 1})
	if l.ticker != nil {
		t.Error("the goroutine still runs")
	}
	t.Run("a change of the settings", func(t *testing.T) {
		l := newTestLog(t, s, now)
		l.now = time.Now
		l.every = time.Hour
		l.open(s)
		old := putLogFile(t, s.folder("logs"), now.Add(-40*24*time.Hour), nil, 0)
		l.configure(s)
		eventually(t, "the old file is removed", func() bool { _, err := os.Lstat(old); return err != nil })
	})
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain: %s", what)
		}
	}
}

// BenchmarkEmit: one record, as the engine writes it under its lock.
func BenchmarkEmit(b *testing.B) {
	c := defaults()
	c["logs"]["file_mb"] = 100
	c["logs"]["total_mb"] = 10000
	dir := b.TempDir()
	s, err := effective(filepath.Join(dir, "nightagent.yaml"), c)
	if err != nil {
		b.Fatal(err)
	}
	l := newEventLog(io.Discard)
	l.every = 0
	l.open(s)
	defer l.release()
	at := where{Run: "2026-12-18_1700", Step: "02a-refactor.md"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.emit(stepFailed, at, "02a-refactor failed after 4 attempts: the harness reported: tests failed", fields{"cause": "attempt", "phase": "run", "err": "the harness reported: tests failed", "exit_code": 1, "attempts": 4, "waits": 0, "duration_s": 75, "answer_saved": true, "last_lines": []string{"FAIL TestNight", "exit status 1"}})
	}
}

// The cases of the log's own events, run by TestEveryEvent with the log of the
// program.

// useEvents opens the log of the program on the settings with a clock of the
// test, as a new process, and no goroutine; it closes it at the end of the test.
func useEvents(t *testing.T, s *settings, at time.Time, change func(l *eventLog)) *testClock {
	t.Helper()
	clock := &testClock{at: at}
	events.stopTicking()
	events.mu.Lock()
	now, every, openFile, last := events.now, events.every, events.openFile, events.last
	events.now, events.every, events.last = clock.now, 0, time.Time{}
	if change != nil {
		change(events)
	}
	events.mu.Unlock()
	events.open(s)
	t.Cleanup(func() {
		events.close(serviceStopped, "NightAgent stopped", fields{"mode": "run-now", "reason": "finished", "uptime_s": 0})
		events.mu.Lock()
		events.now, events.every, events.openFile, events.last = now, every, openFile, last
		events.mu.Unlock()
	})
	return clock
}

var _ = addEventCases(
	eventCase{event: "log.removed", variant: "age and size", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		s := testSettings(t, func(c config) { c["logs"]["total_mb"] = 205 })
		folder := s.folder("logs")
		putLogFile(t, folder, now.Add(-31*24*time.Hour), nil, megabyte)
		for i := 21; i >= 1; i-- {
			putLogFile(t, folder, now.Add(-time.Duration(i)*time.Hour), nil, 10*megabyte)
		}
		clock := useEvents(t, s, now, nil)
		events.tick(now)
		removed := got.named("log.removed")
		if len(removed) != 1 || fmt.Sprint(removed[0].Data) != fmt.Sprintf("map[because:age, size bytes:%d files:2 kind:records]", 11*megabyte) {
			t.Errorf("log.removed: %v", removed)
		}
		clock.add(2 * time.Hour)
		events.tick(clock.now())
		if len(got.named("log.removed")) != 1 {
			t.Error("a round that removed nothing was written down")
		}
	}},
	eventCase{event: "log.remove_failed", variant: "a folder in place of a file", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		s := testSettings(t, nil)
		folder := s.folder("logs")
		old := putLogFile(t, folder, now.Add(-32*24*time.Hour), nil, 0)
		var blocked []string
		for i := 0; i < 7; i++ {
			path := filepath.Join(folder, logFileName(now.Add(-40*24*time.Hour), i+1))
			must(t, os.MkdirAll(filepath.Join(path, "inside"), 0750))
			blocked = append(blocked, path)
		}
		useEvents(t, s, now, nil)
		events.tick(now)
		failed := got.named("log.remove_failed")
		if len(failed) != 1 || failed[0].Data["files"] != 7 || len(failed[0].Data["paths"].([]string)) != maxRemovedPaths || failed[0].Data["paths"].([]string)[0] != blocked[0] {
			t.Errorf("log.remove_failed: %v", failed)
		}
		if _, err := os.Lstat(old); err == nil || len(got.named("log.removed")) != 1 {
			t.Error("the other old file stayed")
		}
	}},
	eventCase{event: "log.write_failed", variant: "the writer fails", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var broken *stdatomic.Bool
		clock := useEvents(t, testSettings(t, nil), now, func(l *eventLog) { broken = breakable(l) })
		journal := &lockedBuffer{}
		events.mu.Lock()
		events.journal = journal
		events.mu.Unlock()
		t.Cleanup(func() {
			events.mu.Lock()
			events.journal = io.Discard
			events.mu.Unlock()
		})
		events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		broken.Store(true)
		for i := 0; i < 100; i++ {
			clock.add(time.Second)
			events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		}
		failed := got.named("log.write_failed")
		if len(failed) != 1 || !strings.Contains(failed[0].Data["file"].(string), "nightagent-") || strings.Count(journal.String(), "ERROR log.write_failed") != 1 || strings.Count(journal.String(), "INFO run.paused") != 101 {
			t.Errorf("log.write_failed: %v", failed)
		}
		if h := events.health(); h.Writable || h.Error == "" || !h.Since.Equal(now.Add(time.Second)) {
			t.Errorf("health: %+v", h)
		}
	}},
	eventCase{event: "log.write_resumed", variant: "the writer works again", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
		var broken *stdatomic.Bool
		clock := useEvents(t, testSettings(t, nil), now, func(l *eventLog) { broken = breakable(l) })
		events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		broken.Store(true)
		for i := 0; i < 100; i++ {
			clock.add(time.Second)
			events.emit(runPaused, where{Run: "r"}, "Paused", nil)
		}
		broken.Store(false)
		events.tick(clock.add(10 * time.Second))
		resumed := got.named("log.write_resumed")
		if len(resumed) != 1 || resumed[0].Data["missed"] != 100 || !resumed[0].Data["since_at"].(time.Time).Equal(now.Add(time.Second)) || !strings.Contains(resumed[0].Data["err"].(string), "no space left") {
			t.Errorf("log.write_resumed: %v", resumed)
		}
	}},
)
