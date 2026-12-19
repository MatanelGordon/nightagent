package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// TestEventLogRecord: a record is exactly the line of section 6.1, with its
// texts cut and the whole of it below 16 KB.
func TestEventLogRecord(t *testing.T) {
	at := time.Date(2026, 12, 18, 19, 4, 5, 123456789, time.UTC)
	l := openTestLog(t, at, nil)
	_, _, line, _ := runtime.Caller(0)
	l.emit(stepFailed, where{Run: "2026-12-18_1700", Step: "02a-refactor.md"}, "02a-refactor failed after 4 attempts: the harness reported: tests failed", fields{"cause": "attempt", "phase": "run", "err": errors.New("the harness reported: tests failed"), "exit_code": 1, "attempts": 4, "waits": 0, "duration_s": 75, "answer_saved": false, "last_lines": []string{"FAIL TestNight <b>", "exit status 1"}})
	want := `{"time":"2026-12-18T19:04:05.123Z","level":"error","event":"step.failed","run":"2026-12-18_1700","step":"02a-refactor.md","message":"02a-refactor failed after 4 attempts: the harness reported: tests failed","src":"eventlog_record_test.go:` + strconv.Itoa(line+1) + `","data":{"cause":"attempt","phase":"run","exit_code":1,"attempts":4,"waits":0,"duration_s":75,"answer_saved":false,"last_lines":["FAIL TestNight <b>","exit status 1"],"err":"the harness reported: tests failed"}}`
	if got := l.lines(t); len(got) != 1 || got[0] != want {
		t.Fatalf("record:\n%s\nwant:\n%s", strings.Join(got, "\n"), want)
	}

	t.Run("without data, with times and lists", func(t *testing.T) {
		l := openTestLog(t, at, nil)
		l.emit(runPaused, where{Run: "r"}, "Paused", nil)
		l.emit(worktreeKept, where{Schedule: "weekly"}, "Kept", fields{"count": 1, "kept": []map[string]string{{"path": "/w/a", "reason": "dirty"}}, "err": "dirty", "since": at.Add(time.Minute)})
		lines := l.lines(t)
		if len(lines) != 2 || !strings.HasPrefix(lines[0], `{"time":"2026-12-18T19:04:05.123Z","level":"info","event":"run.paused","run":"r","message":"Paused","src":"eventlog_record_test.go:`) || !strings.HasSuffix(lines[0], `"}`) {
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
