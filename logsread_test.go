package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The reader of the Logs page: a range of NightAgent's records and of step
// sessions, in time order, with its limits, its state and its end.

// logTestDay is the start of the test night, 17:00 in Jerusalem.
var logTestDay = time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)

// logTestEngine is an engine without a loop and without the log of the
// process, so the test alone writes the log files.
func logTestEngine(t *testing.T, runs ...*run) (*engine, *settings) {
	t.Helper()
	s := testSettings(t, nil)
	return &engine{s: s, runs: runs}, s
}

// logTestRecord is one line as the log writes it.
func logTestRecord(at time.Time, event string, place where, message string, data fields) string {
	d := eventNamed(event)
	level := "info"
	if d != nil {
		level = d.Level
	}
	return string(encodeRecord(record{Time: at.UTC(), Level: level, Event: event, Run: place.Run, Step: place.Step, Schedule: place.Schedule, Message: message, Src: "test.go:1", def: d}, data))
}

// logTestFile writes a log file named after its first time, and returns its path.
func logTestFile(t *testing.T, s *settings, first time.Time, lines ...string) string {
	t.Helper()
	must(t, os.MkdirAll(s.folder("logs"), 0750))
	path := filepath.Join(s.folder("logs"), logFileName(first, 1))
	write(t, path, strings.Join(lines, ""))
	return path
}

// logTestRange reads a range and gives its state, its rows and its end.
func logTestRange(t *testing.T, e *engine, q logQuery) (*logRangeState, []logRow, logEnd) {
	t.Helper()
	var state *logRangeState
	var rows []logRow
	end, err := e.logRange(context.Background(), q, func(row logRow) error {
		if row.State != nil {
			if state != nil || len(rows) > 0 {
				t.Fatal("a second state line, or one after the rows")
			}
			state = row.State
			return nil
		}
		rows = append(rows, row)
		return nil
	})
	must(t, err)
	if state == nil {
		t.Fatal("no state line")
	}
	return state, rows, end
}

// logTestMessages are the messages of rows, to compare them in one line.
func logTestMessages(rows []logRow) string {
	var words []string
	for _, row := range rows {
		words = append(words, row.Message)
	}
	return strings.Join(words, " ")
}

func TestLogRangeRecords(t *testing.T) {
	at := func(minutes int) time.Time { return logTestDay.Add(time.Duration(minutes) * time.Minute) }
	t.Run("no file", func(t *testing.T) {
		e, _ := logTestEngine(t)
		_, rows, end := logTestRange(t, e, logQuery{From: at(0), App: true})
		if len(rows) != 0 || !reflect.DeepEqual(end, logEnd{End: true, Last: []string{}}) {
			t.Fatalf("rows %v, end %+v", rows, end)
		}
	})
	t.Run("one record", func(t *testing.T) {
		e, s := logTestEngine(t)
		line := logTestRecord(at(5), "step.failed", where{Run: "r", Step: "s.md"}, "s failed", fields{"cause": "attempt", "exit_code": 1, "last_lines": []string{"a", "b"}})
		logTestFile(t, s, at(5), line)
		_, rows, end := logTestRange(t, e, logQuery{From: at(0), To: at(10), App: true})
		ref := "a:" + logFilePart(logFileName(at(5), 1)) + ":0"
		want := logRow{Ref: ref, TS: at(5).UnixMilli(), Level: "error", Event: "step.failed", Run: "r", Step: "s.md", Message: "s failed", Src: "test.go:1",
			Data: fields{"cause": "attempt", "exit_code": json.Number("1"), "last_lines": []any{"a", "b"}}, Bytes: int64(len(line) - 1)}
		if len(rows) != 1 || !reflect.DeepEqual(rows[0], want) {
			t.Fatalf("rows %+v", rows)
		}
		if end.Rows != 1 || !reflect.DeepEqual(end.Last, []string{ref}) || end.MoreFrom != "" || end.Note != "" {
			t.Fatalf("end %+v", end)
		}
	})
	t.Run("from and to exactly on a record", func(t *testing.T) {
		e, s := logTestEngine(t)
		var lines []string
		for minute := 0; minute < 5; minute++ {
			lines = append(lines, logTestRecord(at(minute), "run.started", where{Run: "r"}, fmt.Sprint(minute), nil))
		}
		logTestFile(t, s, at(0), lines...)
		_, rows, _ := logTestRange(t, e, logQuery{From: at(1), To: at(3), App: true})
		if got := logTestMessages(rows); got != "1 2" {
			t.Fatalf("rows %q", got)
		}
		_, rows, _ = logTestRange(t, e, logQuery{From: at(1).Add(time.Millisecond), App: true})
		if got := logTestMessages(rows); got != "2 3 4" {
			t.Fatalf("an open end gives %q", got)
		}
	})
	t.Run("over midnight, a file change and a removed file", func(t *testing.T) {
		e, s := logTestEngine(t)
		midnight := time.Date(2026, 12, 18, 22, 0, 0, 0, time.UTC) // in Jerusalem
		first := logTestFile(t, s, midnight.Add(-2*time.Minute), logTestRecord(midnight.Add(-2*time.Minute), "run.started", where{}, "a", nil), logTestRecord(midnight.Add(-time.Minute), "run.started", where{}, "b", nil))
		second := logTestFile(t, s, midnight, logTestRecord(midnight, "run.started", where{}, "c", nil), logTestRecord(midnight.Add(time.Minute), "run.started", where{}, "d", nil))
		logTestFile(t, s, midnight.Add(2*time.Minute), logTestRecord(midnight.Add(2*time.Minute), "run.started", where{}, "e", nil))
		_, rows, end := logTestRange(t, e, logQuery{From: midnight.Add(-time.Minute), App: true})
		if got := logTestMessages(rows); got != "b c d e" || end.Note != "" {
			t.Fatalf("rows %q, note %q", got, end.Note)
		}
		must(t, os.Remove(second))
		_, rows, end = logTestRange(t, e, logQuery{From: midnight.Add(-time.Hour), App: true})
		if got := logTestMessages(rows); got != "a b e" || end.Note != "" {
			t.Fatalf("after the removal %q, note %q", got, end.Note)
		}
		// The file of an after is gone: the source goes on with the next one.
		after := logRef{File: logFilePart(filepath.Base(second)), Offset: 0}
		_, rows, end = logTestRange(t, e, logQuery{From: midnight.Add(-time.Hour), App: true, After: []logRef{after}})
		if got := logTestMessages(rows); got != "e" || end.Note != logNoteRemoved {
			t.Fatalf("behind a removed file %q, note %q", got, end.Note)
		}
		must(t, os.Remove(first))
		_, rows, _ = logTestRange(t, e, logQuery{From: midnight.Add(-time.Hour), App: true})
		if got := logTestMessages(rows); got != "e" {
			t.Fatalf("with one file left %q", got)
		}
	})
	t.Run("a file removed while it is read", func(t *testing.T) {
		e, s := logTestEngine(t)
		logTestFile(t, s, at(0), logTestRecord(at(0), "run.started", where{}, "a", nil))
		second := logTestFile(t, s, at(1), logTestRecord(at(1), "run.started", where{}, "b", nil))
		logTestFile(t, s, at(2), logTestRecord(at(2), "run.started", where{}, "c", nil))
		var got []string
		end, err := e.logRange(context.Background(), logQuery{From: at(0), App: true}, func(row logRow) error {
			if row.Message == "a" {
				must(t, os.Remove(second))
			}
			if row.State == nil {
				got = append(got, row.Message)
			}
			return nil
		})
		must(t, err)
		if strings.Join(got, " ") != "a c" || end.Note != logNoteRemoved || end.Rows != 2 {
			t.Fatalf("rows %q, end %+v", got, end)
		}
	})
	t.Run("behind an after", func(t *testing.T) {
		e, s := logTestEngine(t)
		lines := []string{logTestRecord(at(0), "run.started", where{}, "a", nil), logTestRecord(at(0), "run.started", where{}, "b", nil), logTestRecord(at(1), "run.started", where{}, "c", nil)}
		logTestFile(t, s, at(0), lines...)
		_, rows, end := logTestRange(t, e, logQuery{From: at(0), App: true, MaxRows: 1})
		if logTestMessages(rows) != "a" || end.MoreFrom != logsStamp(at(0)) {
			t.Fatalf("the first part %q, %+v", logTestMessages(rows), end)
		}
		after, err := parseLogRef(end.Last[0])
		must(t, err)
		_, rows, end = logTestRange(t, e, logQuery{From: at(0), App: true, After: []logRef{after}})
		if logTestMessages(rows) != "b c" || end.MoreFrom != "" || end.Last[0] != rows[1].Ref {
			t.Fatalf("the rest %q, %+v", logTestMessages(rows), end)
		}
		last, err := parseLogRef(rows[1].Ref)
		must(t, err)
		if last.Offset != int64(len(lines[0])+len(lines[1])) {
			t.Fatalf("the ref of the last row is %s", rows[1].Ref)
		}
		_, rows, end = logTestRange(t, e, logQuery{From: at(0), App: true, After: []logRef{last}})
		if len(rows) != 0 || !reflect.DeepEqual(end.Last, []string{last.String()}) {
			t.Fatalf("behind the last row %v, %+v", rows, end)
		}
	})
}

// TestLogRangeState is the first line of a range: the runs that overlap it as
// they are now, and their steps with the state of their sessions.
func TestLogRangeState(t *testing.T) {
	early := &run{ID: "2026-12-17_1700", Started: logTestDay.Add(-24 * time.Hour), Finished: logTestDay.Add(-23 * time.Hour), Steps: []*step{{Name: "01a-old.md", Status: "done"}}}
	night := &run{ID: "2026-12-18_1700", Started: logTestDay, Paused: true, Origin: &origin{ScheduleID: "weekly"}, Steps: []*step{
		{Name: "01a-tests.md", Chain: "a", Status: "done", Attempts: 1, Started: logTestDay, Finished: logTestDay.Add(time.Minute), Harness: "claude", Branch: "night/a", Report: "done",
			Events: []event{{Status: "running"}, {Status: "done", Note: "all good"}}},
		{Name: "02a-refactor.md", Chain: "a", Status: "failed", Attempts: 4, Waits: 1, Output: &outputState{State: "cut", LimitMB: 1}},
		{Name: "03b-docs.md", Chain: "b", Status: "done", Attempts: 1, Output: &outputState{State: "removed", KeepDays: 7}},
		{Name: "04b-skip.md", Chain: "b", Status: "skipped"},
	}}
	e, s := logTestEngine(t, early, night)
	folder := filepath.Join(s.folder("results"), night.ID, ".state")
	must(t, os.MkdirAll(folder, 0750))
	for _, name := range []string{"01a-tests.md", "02a-refactor.md"} {
		write(t, filepath.Join(folder, name+".log"), "line\n")
	}
	state, _, _ := logTestRange(t, e, logQuery{From: logTestDay.Add(-time.Hour), App: true})
	want := logRangeState{
		Runs: []logRunState{{Run: night.ID, Schedule: "weekly", Started: logTestDay.UnixMilli(), Paused: 1, Steps: 4, Done: 2, Failed: 1, Other: 1}},
		Steps: []logStepState{
			{Run: night.ID, Step: "01a-tests.md", Chain: "a", Status: "done", Attempts: 1, Started: logTestDay.UnixMilli(), Finished: logTestDay.Add(time.Minute).UnixMilli(), Harness: "claude", Branch: "night/a", Report: "done", Note: "all good", Session: "kept"},
			{Run: night.ID, Step: "02a-refactor.md", Chain: "a", Status: "failed", Attempts: 4, Waits: 1, Session: "cut"},
			{Run: night.ID, Step: "03b-docs.md", Chain: "b", Status: "done", Attempts: 1, Session: "removed"},
			{Run: night.ID, Step: "04b-skip.md", Chain: "b", Status: "skipped", Session: "none"},
		}}
	if !reflect.DeepEqual(*state, want) {
		t.Fatalf("state\n%+v\nwant\n%+v", *state, want)
	}
	state, _, _ = logTestRange(t, e, logQuery{From: logTestDay.Add(-25 * time.Hour), To: logTestDay, App: true})
	if len(state.Runs) != 1 || state.Runs[0].Run != early.ID || len(state.Steps) != 1 {
		t.Fatalf("a range that ends where the night begins: %+v", state)
	}
}
