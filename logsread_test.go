package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"net/url"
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
func logReadTestEngine(t testing.TB, runs ...*run) (*engine, *settings) {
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
func logReadTestRange(t testing.TB, e *engine, q logQuery) (*logRangeState, []logRow, logEnd) {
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
			Data: fields{"cause": "attempt", "exit_code": json.Number("1"), "last_lines": []any{"a", "b"}}, Bytes: int64(len(line) - 1), order: []string{"cause", "exit_code", "last_lines"}}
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
func logReadTestSession(t testing.TB, s *settings, at where, lines []string, ms []int64, changed time.Time) string {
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

// logReadTestTool is a Claude Code call of a command and its failed result.
func logReadTestTool(id, command string) (string, string) {
	call := `{"type":"assistant","message":{"content":[{"type":"text","text":"Running ` + id + `"},{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"` + command + `"}}]}}`
	result := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"Exit code 1\nfailed","is_error":true}]}}`
	return call, result
}

func TestLogRangeSessions(t *testing.T) {
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	t.Run("ten sources in time order, NightAgent's own first at equal times", func(t *testing.T) {
		var steps []string
		for i := 9; i >= 1; i-- {
			steps = append(steps, fmt.Sprintf("%02da-step.md", i))
		}
		night := logReadTestRun("2026-12-18_1700", steps...)
		e, s := logReadTestEngine(t, night)
		var records []string
		for second := 0; second < 30; second += 3 {
			records = append(records, logReadTestRecord(time.UnixMilli(ms(second)), "run.started", where{}, fmt.Sprintf("app %02d", second), nil))
		}
		logReadTestFile(t, s, logReadTestDay, records...)
		for i, name := range steps {
			var lines []string
			var times []int64
			for second := i % 3; second < 30; second += 3 {
				lines = append(lines, fmt.Sprintf("%s %02d", name, second))
				times = append(times, ms(second))
			}
			logReadTestSession(t, s, where{Run: night.ID, Step: name}, lines, times, time.Time{})
		}
		_, rows, end := logReadTestRange(t, e, logQuery{From: logReadTestDay, To: logReadTestDay.Add(30 * time.Second), App: true, AllSteps: true})
		if len(rows) != 10+9*10 || end.Rows != len(rows) || len(end.Last) != 10 {
			t.Fatalf("%d rows, end %+v", len(rows), end)
		}
		for i := 1; i < len(rows); i++ {
			a, b := rows[i-1], rows[i]
			if b.TS < a.TS || b.TS == a.TS && (strings.HasPrefix(b.Ref, "a:") && strings.HasPrefix(a.Ref, "s:") || a.Step > b.Step && b.Step != "") {
				t.Fatalf("row %d (%s) comes after %s", i, b.Message, a.Message)
			}
		}
		if rows[0].Message != "app 00" || rows[1].Message != "03a-step.md 00" || rows[2].Message != "06a-step.md 00" || rows[3].Message != "09a-step.md 00" {
			t.Errorf("at the first second: %s", logReadTestMessages(rows[:4]))
		}
		if rows[1].Event != "session.output" || rows[1].Run != night.ID || rows[1].Step != "03a-step.md" || rows[1].Level != "info" || rows[1].Data["attempt"] != 0 || rows[1].Exact != nil {
			t.Errorf("a session row is %+v", rows[1])
		}
	})
	t.Run("a range that begins inside a session", func(t *testing.T) {
		at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
		e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
		call, result := logReadTestTool("t1", "make test")
		lines := []string{"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)", "[NightAgent] attempt at 2026-12-18T17:00:01+02:00 (resuming: true)", call, result, "after"}
		logReadTestSession(t, s, at, lines, []int64{ms(0), ms(1), ms(2), ms(10), ms(11)}, time.Time{})
		_, rows, _ := logReadTestRange(t, e, logQuery{From: time.UnixMilli(ms(10)), Steps: []where{at}})
		if got := logReadTestMessages(rows); got != "Bash failed (exit 1): make test after" || rows[0].Data["attempt"] != 2 || rows[0].Data["input"] != "make test" {
			t.Fatalf("rows %q %v", got, rows[0].Data)
		}
		_, rows, _ = logReadTestRange(t, e, logQuery{From: time.UnixMilli(ms(2)), To: time.UnixMilli(ms(10)), Steps: []where{at}})
		if got := logReadTestMessages(rows); got != "Running t1 Bash: make test" || rows[0].Ref != fmt.Sprintf("s:%s/%s:%d:0", at.Run, at.Step, len(lines[0])+len(lines[1])+2) || rows[1].Ref[len(rows[1].Ref)-2:] != ":1" {
			t.Fatalf("rows %q, refs %s %s", got, rows[0].Ref, rows[1].Ref)
		}
	})
	t.Run("a step without a log and a log that ended before the range", func(t *testing.T) {
		at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
		e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step, "02a-none.md"))
		logReadTestSession(t, s, at, []string{"old"}, []int64{ms(0)}, logReadTestDay)
		_, rows, end := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(time.Hour), AllSteps: true})
		if len(rows) != 0 || end.Note != "" {
			t.Fatalf("rows %v, end %+v", rows, end)
		}
	})
}

// TestLogRangeLimit stops exactly at a limit, and the parts that go on behind
// last are together the whole range, without a row twice.
func testLogRangeLimit(t *testing.T, part string) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	other := where{Run: at.Run, Step: "02a-docs.md"}
	moment := logReadTestDay.Add(time.Minute)
	// collect reads the range in parts of the given limits, each behind the last of the one before.
	collect := func(t *testing.T, e *engine, q logQuery) ([]string, int) {
		t.Helper()
		var refs []string
		seen := map[string]bool{}
		parts := 0
		for {
			_, rows, end := logReadTestRange(t, e, q)
			parts++
			for _, row := range rows {
				if seen[row.Ref] {
					t.Fatalf("%s came twice, in part %d", row.Ref, parts)
				}
				seen[row.Ref] = true
				refs = append(refs, row.Ref)
			}
			if end.MoreFrom == "" {
				return refs, parts
			}
			if len(rows) == 0 || end.MoreFrom < logsStamp(time.UnixMilli(rows[len(rows)-1].TS)) {
				t.Fatalf("more_from %s after %d rows", end.MoreFrom, len(rows))
			}
			q.After = nil
			for _, ref := range end.Last {
				parsed, err := parseLogRef(ref)
				must(t, err)
				q.After = append(q.After, parsed)
			}
		}
	}
	if part == "rows" {
		t.Run("in the middle of 500 rows with the same time", func(t *testing.T) {
			e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step, other.Step))
			var records []string
			for i := 0; i < 300; i++ {
				records = append(records, logReadTestRecord(moment, "run.started", where{}, fmt.Sprint(i), nil))
			}
			logReadTestFile(t, s, moment, records...)
			var lines, otherLines []string
			var times, otherTimes []int64
			for i := 0; i < 50; i++ {
				call, result := logReadTestTool(fmt.Sprintf("c%d", i), "go test")
				lines = append(lines, call, result) // a call gives two rows, a result one
				times = append(times, moment.UnixMilli(), moment.UnixMilli())
				otherLines = append(otherLines, fmt.Sprintf("plain %d", i))
				otherTimes = append(otherTimes, moment.UnixMilli())
			}
			logReadTestSession(t, s, at, lines, times, time.Time{})
			logReadTestSession(t, s, other, otherLines, otherTimes, time.Time{})
			q := logQuery{From: logReadTestDay, App: true, AllSteps: true}
			_, all, _ := logReadTestRange(t, e, q)
			if len(all) != 300+150+50 {
				t.Fatalf("%d rows", len(all))
			}
			var whole []string
			for _, row := range all {
				whole = append(whole, row.Ref)
			}
			for _, limit := range []int{1, 7, 250, 299, 301, 499} {
				q.MaxRows = limit
				refs, parts := collect(t, e, q)
				if !reflect.DeepEqual(refs, whole) || parts != (len(whole)+limit-1)/limit {
					t.Fatalf("with %d rows at once: %d rows in %d parts, want %d", limit, len(refs), parts, len(whole))
				}
			}
		})
	}
	if part == "text" {
		t.Run("a limit of text", func(t *testing.T) {
			e, s := logReadTestEngine(t)
			var records []string
			for i := 0; i < 100; i++ {
				records = append(records, logReadTestRecord(moment.Add(time.Duration(i)*time.Millisecond), "run.started", where{}, fmt.Sprintf("%03d", i), nil))
			}
			logReadTestFile(t, s, moment, records...)
			size := int64(len(records[0]) - 1)
			q := logQuery{From: logReadTestDay, App: true, MaxBytes: 10*size + size/2}
			_, rows, end := logReadTestRange(t, e, q)
			if len(rows) != 10 || end.MoreFrom != logsStamp(moment.Add(10*time.Millisecond)) {
				t.Fatalf("%d rows, more from %s", len(rows), end.MoreFrom)
			}
			refs, _ := collect(t, e, q)
			if len(refs) != 100 {
				t.Fatalf("%d rows in all", len(refs))
			}
		})
	}
	if part == "bytes" {
		t.Run("100 MB of text", func(t *testing.T) {
			e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
			line := strings.Repeat("v", 1<<20-1)
			var lines []string
			var times []int64
			for i := 0; i < 101; i++ {
				lines = append(lines, line)
				times = append(times, moment.Add(time.Duration(i)*time.Second).UnixMilli())
			}
			logReadTestSession(t, s, at, lines, times, time.Time{})
			q := logQuery{From: logReadTestDay, Steps: []where{at}, MaxRows: logsMaxRows, MaxBytes: logsMaxBytes}
			_, rows, end := logReadTestRange(t, e, q)
			if len(rows) != 100 || end.MoreFrom != logsStamp(moment.Add(100*time.Second)) {
				t.Fatalf("%d rows of 1 MB, more from %s", len(rows), end.MoreFrom)
			}
			q.After = logReadTestAfter(t, end)
			if _, rows, end = logReadTestRange(t, e, q); len(rows) != 1 || end.MoreFrom != "" {
				t.Fatalf("the rest: %d rows, %+v", len(rows), end)
			}
		})
	}
	if part == "maximum" {
		t.Run("200,000 rows", func(t *testing.T) {
			e, s := logReadTestEngine(t)
			var b strings.Builder
			for i := 0; i < logsMaxRows+500; i++ {
				b.WriteString(logReadTestRecord(moment.Add(time.Duration(i)*time.Millisecond), "run.started", where{}, "r", nil))
			}
			logReadTestFile(t, s, moment, b.String())
			q := logQuery{From: logReadTestDay, App: true, MaxRows: logsMaxRows, MaxBytes: logsMaxBytes}
			count := 0
			end, err := e.logRange(context.Background(), q, func(row logRow) error {
				count++
				return nil
			})
			must(t, err)
			if count != logsMaxRows+1 || end.Rows != logsMaxRows || end.MoreFrom != logsStamp(moment.Add(logsMaxRows*time.Millisecond)) {
				t.Fatalf("%d lines, end %d rows, more from %s", count, end.Rows, end.MoreFrom)
			}
			after, err := parseLogRef(end.Last[0])
			must(t, err)
			q.After = []logRef{after}
			_, rows, end := logReadTestRange(t, e, q)
			if len(rows) != 500 || end.MoreFrom != "" || rows[0].TS != moment.Add(logsMaxRows*time.Millisecond).UnixMilli() {
				t.Fatalf("the rest: %d rows, %+v", len(rows), end)
			}
		})
	}
}

func TestLogRangeLimitRows(t *testing.T)    { testLogRangeLimit(t, "rows") }
func TestLogRangeLimitText(t *testing.T)    { testLogRangeLimit(t, "text") }
func TestLogRangeLimitBytes(t *testing.T)   { testLogRangeLimit(t, "bytes") }
func TestLogRangeLimitMaximum(t *testing.T) { testLogRangeLimit(t, "maximum") }

// logReadTestNight is an engine on a copy of testdata/logs/night, with the runs
// as run.json has them and without the log of the process.
func logReadTestNight(t *testing.T) (*engine, *settings) {
	t.Helper()
	if _, err := os.Stat("testdata/logs/night"); err != nil {
		t.Fatalf("the night of page-samples is missing: %v", err)
	}
	s := testSettings(t, func(c config) { c["logs"]["keep_days"] = 0 })
	share := s.path(s.str("folders", "share"))
	must(t, filepath.WalkDir("testdata/logs/night", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(share, strings.TrimPrefix(name, "testdata/logs/night"))
		if entry.IsDir() {
			return os.MkdirAll(target, 0750)
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0640)
	}))
	e := &engine{s: s}
	entries, err := os.ReadDir(s.folder("results"))
	must(t, err)
	for _, entry := range entries {
		b, err := os.ReadFile(filepath.Join(s.folder("results"), entry.Name(), ".state", "run.json"))
		if err != nil {
			continue
		}
		var r run
		must(t, json.Unmarshal(b, &r))
		e.runs = append(e.runs, &r)
	}
	return e, s
}

// logReadTestNightQuery is the range of range.jsonl: the night, with
// NightAgent's records and every session in it.
const logReadTestNightQuery = "from=2026-12-18T08:00&to=2026-12-19T08:00&app=1&steps=all"

// TestLogRangeFixture gives exactly testdata/logs/range.jsonl for the night,
// which the browser tests load. go test -run TestLogRangeFixture -update
// writes it again from the reader.
func TestLogRangeFixture(t *testing.T) {
	e, s := logReadTestNight(t)
	values, err := url.ParseQuery(logReadTestNightQuery)
	must(t, err)
	q, err := e.logsQuery(values, s, "range")
	must(t, err)
	response := httptest.NewRecorder()
	logsStreamRange(response, httptest.NewRequest("GET", "/api/logs/range?"+logReadTestNightQuery, nil), q, e.logRange)
	if response.Code != 200 {
		t.Fatalf("%d %s", response.Code, response.Body)
	}
	got := response.Body.String()
	if update := flag.Lookup("update"); update != nil && update.Value.String() == "true" {
		must(t, os.WriteFile("testdata/logs/range.jsonl", []byte(got), 0644))
	}
	want, err := os.ReadFile("testdata/logs/range.jsonl")
	must(t, err)
	if got != string(want) {
		const hint = "after a deliberate change, write range.jsonl again: go test -run '^TestLogRangeFixture$' . -args -update, in a release through sh ./dev.sh"
		gotLines, wantLines := strings.Split(got, "\n"), strings.Split(string(want), "\n")
		for i := 0; i < min(len(gotLines), len(wantLines)); i++ {
			if gotLines[i] != wantLines[i] {
				t.Fatalf("line %d is\n%s\nnot\n%s\n%s", i+1, gotLines[i], wantLines[i], hint)
			}
		}
		t.Fatalf("%d lines, range.jsonl has %d; %s", len(gotLines), len(wantLines), hint)
	}
}
