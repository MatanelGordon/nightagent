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

// logReadTestDay is the start of the test night, 17:00 in Jerusalem.
var logReadTestDay = time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC)

// logReadTestEngine is an engine without a loop and without the log of the
// process, so the test alone writes the log files.
func logReadTestEngine(t *testing.T, runs ...*run) (*engine, *settings) {
	t.Helper()
	s := testSettings(t, nil)
	return &engine{s: s, runs: runs}, s
}

// logReadTestRecord is one line as the log writes it.
func logReadTestRecord(at time.Time, event string, place where, message string, data fields) string {
	d := eventNamed(event)
	level := "info"
	if d != nil {
		level = d.Level
	}
	return string(encodeRecord(record{Time: at.UTC(), Level: level, Event: event, Run: place.Run, Step: place.Step, Schedule: place.Schedule, Message: message, Src: "test.go:1", def: d}, data))
}

// logReadTestFile writes a log file named after its first time, and returns its path.
func logReadTestFile(t *testing.T, s *settings, first time.Time, lines ...string) string {
	t.Helper()
	must(t, os.MkdirAll(s.folder("logs"), 0750))
	path := filepath.Join(s.folder("logs"), logFileName(first, 1))
	write(t, path, strings.Join(lines, ""))
	return path
}

// logReadTestRange reads a range and gives its state, its rows and its end.
func logReadTestRange(t *testing.T, e *engine, q logQuery) (*logRangeState, []logRow, logEnd) {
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

// logReadTestMessages are the messages of rows, to compare them in one line.
func logReadTestMessages(rows []logRow) string {
	var words []string
	for _, row := range rows {
		words = append(words, row.Message)
	}
	return strings.Join(words, " ")
}

func TestLogRangeRecords(t *testing.T) {
	at := func(minutes int) time.Time { return logReadTestDay.Add(time.Duration(minutes) * time.Minute) }
	t.Run("no file", func(t *testing.T) {
		e, _ := logReadTestEngine(t)
		_, rows, end := logReadTestRange(t, e, logQuery{From: at(0), App: true})
		if len(rows) != 0 || !reflect.DeepEqual(end, logEnd{End: true, Last: []string{}}) {
			t.Fatalf("rows %v, end %+v", rows, end)
		}
	})
	t.Run("one record", func(t *testing.T) {
		e, s := logReadTestEngine(t)
		line := logReadTestRecord(at(5), "step.failed", where{Run: "r", Step: "s.md"}, "s failed", fields{"cause": "attempt", "exit_code": 1, "last_lines": []string{"a", "b"}})
		logReadTestFile(t, s, at(5), line)
		_, rows, end := logReadTestRange(t, e, logQuery{From: at(0), To: at(10), App: true})
		ref := "a:" + logReadFilePart(logFileName(at(5), 1)) + ":0"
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
		e, s := logReadTestEngine(t)
		var lines []string
		for minute := 0; minute < 5; minute++ {
			lines = append(lines, logReadTestRecord(at(minute), "run.started", where{Run: "r"}, fmt.Sprint(minute), nil))
		}
		logReadTestFile(t, s, at(0), lines...)
		_, rows, _ := logReadTestRange(t, e, logQuery{From: at(1), To: at(3), App: true})
		if got := logReadTestMessages(rows); got != "1 2" {
			t.Fatalf("rows %q", got)
		}
		_, rows, _ = logReadTestRange(t, e, logQuery{From: at(1).Add(time.Millisecond), App: true})
		if got := logReadTestMessages(rows); got != "2 3 4" {
			t.Fatalf("an open end gives %q", got)
		}
	})
	t.Run("over midnight, a file change and a removed file", func(t *testing.T) {
		e, s := logReadTestEngine(t)
		midnight := time.Date(2026, 12, 18, 22, 0, 0, 0, time.UTC) // in Jerusalem
		first := logReadTestFile(t, s, midnight.Add(-2*time.Minute), logReadTestRecord(midnight.Add(-2*time.Minute), "run.started", where{}, "a", nil), logReadTestRecord(midnight.Add(-time.Minute), "run.started", where{}, "b", nil))
		second := logReadTestFile(t, s, midnight, logReadTestRecord(midnight, "run.started", where{}, "c", nil), logReadTestRecord(midnight.Add(time.Minute), "run.started", where{}, "d", nil))
		logReadTestFile(t, s, midnight.Add(2*time.Minute), logReadTestRecord(midnight.Add(2*time.Minute), "run.started", where{}, "e", nil))
		_, rows, end := logReadTestRange(t, e, logQuery{From: midnight.Add(-time.Minute), App: true})
		if got := logReadTestMessages(rows); got != "b c d e" || end.Note != "" {
			t.Fatalf("rows %q, note %q", got, end.Note)
		}
		must(t, os.Remove(second))
		_, rows, end = logReadTestRange(t, e, logQuery{From: midnight.Add(-time.Hour), App: true})
		if got := logReadTestMessages(rows); got != "a b e" || end.Note != "" {
			t.Fatalf("after the removal %q, note %q", got, end.Note)
		}
		// The file of an after is gone: the source goes on with the next one.
		after := logRef{File: logReadFilePart(filepath.Base(second)), Offset: 0}
		_, rows, end = logReadTestRange(t, e, logQuery{From: midnight.Add(-time.Hour), App: true, After: []logRef{after}})
		if got := logReadTestMessages(rows); got != "e" || end.Note != logReadNoteRemoved {
			t.Fatalf("behind a removed file %q, note %q", got, end.Note)
		}
		must(t, os.Remove(first))
		_, rows, _ = logReadTestRange(t, e, logQuery{From: midnight.Add(-time.Hour), App: true})
		if got := logReadTestMessages(rows); got != "e" {
			t.Fatalf("with one file left %q", got)
		}
	})
	t.Run("a file removed while it is read", func(t *testing.T) {
		e, s := logReadTestEngine(t)
		logReadTestFile(t, s, at(0), logReadTestRecord(at(0), "run.started", where{}, "a", nil))
		second := logReadTestFile(t, s, at(1), logReadTestRecord(at(1), "run.started", where{}, "b", nil))
		logReadTestFile(t, s, at(2), logReadTestRecord(at(2), "run.started", where{}, "c", nil))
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
		if strings.Join(got, " ") != "a c" || end.Note != logReadNoteRemoved || end.Rows != 2 {
			t.Fatalf("rows %q, end %+v", got, end)
		}
	})
	t.Run("behind an after", func(t *testing.T) {
		e, s := logReadTestEngine(t)
		lines := []string{logReadTestRecord(at(0), "run.started", where{}, "a", nil), logReadTestRecord(at(0), "run.started", where{}, "b", nil), logReadTestRecord(at(1), "run.started", where{}, "c", nil)}
		logReadTestFile(t, s, at(0), lines...)
		_, rows, end := logReadTestRange(t, e, logQuery{From: at(0), App: true, MaxRows: 1})
		if logReadTestMessages(rows) != "a" || end.MoreFrom != logsStamp(at(0)) {
			t.Fatalf("the first part %q, %+v", logReadTestMessages(rows), end)
		}
		after, err := parseLogRef(end.Last[0])
		must(t, err)
		_, rows, end = logReadTestRange(t, e, logQuery{From: at(0), App: true, After: []logRef{after}})
		if logReadTestMessages(rows) != "b c" || end.MoreFrom != "" || end.Last[0] != rows[1].Ref {
			t.Fatalf("the rest %q, %+v", logReadTestMessages(rows), end)
		}
		last, err := parseLogRef(rows[1].Ref)
		must(t, err)
		if last.Offset != int64(len(lines[0])+len(lines[1])) {
			t.Fatalf("the ref of the last row is %s", rows[1].Ref)
		}
		_, rows, end = logReadTestRange(t, e, logQuery{From: at(0), App: true, After: []logRef{last}})
		if len(rows) != 0 || !reflect.DeepEqual(end.Last, []string{last.String()}) {
			t.Fatalf("behind the last row %v, %+v", rows, end)
		}
	})
}

// TestLogRangeState is the first line of a range: the runs that overlap it as
// they are now, and their steps with the state of their sessions.
func TestLogRangeState(t *testing.T) {
	early := &run{ID: "2026-12-17_1700", Started: logReadTestDay.Add(-24 * time.Hour), Finished: logReadTestDay.Add(-23 * time.Hour), Steps: []*step{{Name: "01a-old.md", Status: "done"}}}
	night := &run{ID: "2026-12-18_1700", Started: logReadTestDay, Paused: true, Origin: &origin{ScheduleID: "weekly"}, Steps: []*step{
		{Name: "01a-tests.md", Chain: "a", Status: "done", Attempts: 1, Started: logReadTestDay, Finished: logReadTestDay.Add(time.Minute), Harness: "claude", Branch: "night/a", Report: "done",
			Events: []event{{Status: "running"}, {Status: "done", Note: "all good"}}},
		{Name: "02a-refactor.md", Chain: "a", Status: "failed", Attempts: 4, Waits: 1, Output: &outputState{State: "cut", LimitMB: 1}},
		{Name: "03b-docs.md", Chain: "b", Status: "done", Attempts: 1, Output: &outputState{State: "removed", KeepDays: 7}},
		{Name: "04b-skip.md", Chain: "b", Status: "skipped"},
	}}
	e, s := logReadTestEngine(t, early, night)
	folder := filepath.Join(s.folder("results"), night.ID, ".state")
	must(t, os.MkdirAll(folder, 0750))
	for _, name := range []string{"01a-tests.md", "02a-refactor.md"} {
		write(t, filepath.Join(folder, name+".log"), "line\n")
	}
	state, _, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), App: true})
	want := logRangeState{
		Runs: []logRunState{{Run: night.ID, Schedule: "weekly", Started: logReadTestDay.UnixMilli(), Paused: 1, Steps: 4, Done: 2, Failed: 1, Other: 1}},
		Steps: []logStepState{
			{Run: night.ID, Step: "01a-tests.md", Chain: "a", Status: "done", Attempts: 1, Started: logReadTestDay.UnixMilli(), Finished: logReadTestDay.Add(time.Minute).UnixMilli(), Harness: "claude", Branch: "night/a", Report: "done", Note: "all good", Session: "kept"},
			{Run: night.ID, Step: "02a-refactor.md", Chain: "a", Status: "failed", Attempts: 4, Waits: 1, Session: "cut"},
			{Run: night.ID, Step: "03b-docs.md", Chain: "b", Status: "done", Attempts: 1, Session: "removed"},
			{Run: night.ID, Step: "04b-skip.md", Chain: "b", Status: "skipped", Session: "none"},
		}}
	if !reflect.DeepEqual(*state, want) {
		t.Fatalf("state\n%+v\nwant\n%+v", *state, want)
	}
	state, _, _ = logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-25 * time.Hour), To: logReadTestDay, App: true})
	if len(state.Runs) != 1 || state.Runs[0].Run != early.ID || len(state.Steps) != 1 {
		t.Fatalf("a range that ends where the night begins: %+v", state)
	}
}

// logReadTestSession writes the step log of a step with its times: ms[i] is the
// time of line i, 0 for a line without an entry. Without ms there is no .times
// file. The log was last changed at changed, when it is not zero.
func logReadTestSession(t *testing.T, s *settings, at where, lines []string, ms []int64, changed time.Time) string {
	t.Helper()
	folder := filepath.Join(s.folder("results"), at.Run, ".state")
	must(t, os.MkdirAll(folder, 0750))
	path := filepath.Join(folder, at.Step+".log")
	var log, times strings.Builder
	for i, line := range lines {
		if i < len(ms) && ms[i] > 0 {
			fmt.Fprintf(&times, "%d %d\n", log.Len(), ms[i])
		}
		log.WriteString(line + "\n")
	}
	write(t, path, log.String())
	if ms != nil {
		write(t, timesPath(path), times.String())
	}
	if !changed.IsZero() {
		must(t, os.Chtimes(path, changed, changed))
	}
	return path
}

// logReadTestRun is a run of the night with these steps.
func logReadTestRun(id string, steps ...string) *run {
	r := &run{ID: id, Started: logReadTestDay}
	for _, name := range steps {
		r.Steps = append(r.Steps, &step{Name: name, Status: "done", Attempts: 1})
	}
	return r
}

// logReadTestTimes are the times and exactness of rows.
func logReadTestTimes(rows []logRow) ([]int64, []bool) {
	var times []int64
	var exact []bool
	for _, row := range rows {
		times = append(times, row.TS)
		exact = append(exact, row.Exact == nil)
	}
	return times, exact
}

func TestLogRangeTimes(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	ms := func(seconds float64) int64 {
		return logReadTestDay.Add(time.Duration(seconds * float64(time.Second))).UnixMilli()
	}
	attempt := func(seconds int) string {
		return "[NightAgent] attempt at " + logReadTestDay.Add(time.Duration(seconds)*time.Second).In(time.FixedZone("", 7200)).Format(time.RFC3339) + " (resuming: false)"
	}
	// Two attempts of four lines; every line has 10 characters and its newline.
	lines := []string{attempt(0), "line a 001", "line a 002", "line a 003", attempt(100), "line b 001", "line b 002", "line b 003"}
	for i := range lines[1:4] {
		lines[1+i] = fmt.Sprintf("%-50s", lines[1+i])
		lines[5+i] = fmt.Sprintf("%-50s", lines[5+i])
	}
	offsets := []int64{}
	size := int64(0)
	for _, line := range lines {
		offsets = append(offsets, size)
		size += int64(len(line)) + 1
	}
	// Lines between two known times are spread by where they begin.
	spread := func(from, to int64, start, end, off int64) int64 {
		return from + int64(float64(off-start)/float64(end-start)*float64(to-from))
	}
	changed := logReadTestDay.Add(200 * time.Second)
	estimated := []int64{ms(0), 0, 0, 0, ms(100), 0, 0, 0}
	for i := 1; i < 4; i++ {
		estimated[i] = spread(ms(0), ms(100), offsets[0], offsets[4], offsets[i])
		estimated[4+i] = spread(ms(100), changed.UnixMilli(), offsets[4], size, offsets[4+i])
	}
	for name, c := range map[string]struct {
		times []int64 // nil: no .times
		text  string  // the .times file instead, when given
		want  []int64
		exact []bool
	}{
		"times are missing": {want: estimated, exact: make([]bool, 8)},
		"times are empty":   {times: []int64{}, want: estimated, exact: make([]bool, 8)},
		"every line has its time": {times: []int64{ms(0), ms(1), ms(2), ms(3), ms(100), ms(101), ms(102), ms(103)},
			want: []int64{ms(0), ms(1), ms(2), ms(3), ms(100), ms(101), ms(102), ms(103)}, exact: []bool{true, true, true, true, true, true, true, true}},
		"times are too short": {times: []int64{ms(0), ms(1), ms(2)},
			want:  []int64{ms(0), ms(1), ms(2), spread(ms(2), ms(100), offsets[2], offsets[4], offsets[3]), ms(100), estimated[5], estimated[6], estimated[7]},
			exact: []bool{true, true, true, false, false, false, false, false}},
		"a clock that went back": {times: []int64{ms(10), ms(5), ms(11), ms(12), ms(100), ms(90), ms(101), ms(102)},
			want: []int64{ms(10), ms(10), ms(11), ms(12), ms(100), ms(100), ms(101), ms(102)}, exact: []bool{true, true, true, true, true, true, true, true}},
		"times point behind the end": {text: fmt.Sprintf("0 %d\n%d %d\n%d %d\nnot a line\n", ms(0), size, ms(50), size+400, ms(60)),
			want: append([]int64{ms(0)}, estimated[1:]...), exact: []bool{true, false, false, false, false, false, false, false}},
	} {
		t.Run(name, func(t *testing.T) {
			e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
			path := logReadTestSession(t, s, at, lines, c.times, changed)
			if c.text != "" {
				write(t, timesPath(path), c.text)
			}
			q := logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{at}}
			_, rows, _ := logReadTestRange(t, e, q)
			var sessionRows []logRow
			for _, row := range rows {
				sessionRows = append(sessionRows, row)
			}
			times, exact := logReadTestTimes(sessionRows)
			if !reflect.DeepEqual(times, c.want) || !reflect.DeepEqual(exact, c.exact) {
				t.Fatalf("times %v %v\nwant  %v %v", times, exact, c.want, c.exact)
			}
			if _, again, _ := logReadTestRange(t, e, q); !reflect.DeepEqual(again, rows) {
				t.Fatal("a second request gives other rows")
			}
		})
	}
	t.Run("a rerun", func(t *testing.T) {
		e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
		path := logReadTestSession(t, s, at, lines, nil, changed)
		q := logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{at}}
		_, before, _ := logReadTestRange(t, e, q)
		// The rerun goes on in the same log, now with times.
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteString(attempt(300) + "\nline c 001\n")
		must(t, err)
		must(t, f.Close())
		write(t, timesPath(path), fmt.Sprintf("%d %d\n%d %d\n", size, ms(300), size+int64(len(attempt(300)))+1, ms(301)))
		_, after, _ := logReadTestRange(t, e, q)
		times, exact := logReadTestTimes(after)
		if len(after) != 10 || !reflect.DeepEqual(exact, []bool{false, false, false, false, false, false, false, false, true, true}) || times[8] != ms(300) || times[9] != ms(301) {
			t.Fatalf("after the rerun %v %v", times, exact)
		}
		for i := 1; i < len(times); i++ {
			if times[i] < times[i-1] || i < 8 && times[i] > ms(300) {
				t.Fatalf("times go back or beyond the rerun: %v", times)
			}
		}
		if !reflect.DeepEqual(after[:5], before[:5]) {
			t.Errorf("the first attempt changed with the rerun")
		}
		if _, again, _ := logReadTestRange(t, e, q); !reflect.DeepEqual(again, after) {
			t.Fatal("a second request gives other rows")
		}
	})
}
