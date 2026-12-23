package main

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Continue, Load from and Follow go on behind a row of a session. They give
// the same rows, with the same times and texts, as one read of the range
// (A8), and Follow reads little in each round (A21): behind the row where the
// last request ended, or else from a window before it, seeded with what the
// reader knows of the lines before that window.

// logReadTestForget forgets what the reader keeps of step logs, as a restart
// does: their marks and the sessions of their lines.
func logReadTestForget() {
	logReadMarked.Lock()
	logReadMarked.logs = map[string]logReadMarks{}
	logReadMarked.Unlock()
	logIDsKept.Lock()
	logIDsKept.logs = map[string]*logIDs{}
	logIDsKept.Unlock()
}

// logReadTestParts reads a range in parts behind last, as Continue does.
// forget makes the reader forget its step logs before each part.
func logReadTestParts(t *testing.T, e *engine, q logQuery, forget bool) []logRow {
	t.Helper()
	var all []logRow
	for i := 0; i < 50; i++ {
		if forget {
			logReadTestForget()
		}
		_, rows, end := logReadTestRange(t, e, q)
		all = append(all, rows...)
		if end.MoreFrom == "" {
			return all
		}
		q.After = logReadTestAfter(t, end)
	}
	t.Fatal("too many parts")
	return nil
}

// logReadTestSame compares the rows of parts with those of one read.
func logReadTestSame(t *testing.T, name string, parts, whole []logRow) {
	t.Helper()
	if len(parts) != len(whole) {
		t.Errorf("%s: one read gives %d rows, the parts %d", name, len(whole), len(parts))
	}
	for i := 0; i < len(parts) && i < len(whole); i++ {
		if !reflect.DeepEqual(parts[i], whole[i]) {
			t.Errorf("%s: row %d is\n%+v\nin parts, and in one read\n%+v", name, i, parts[i], whole[i])
			return
		}
	}
}

// TestLogRangeTimesWindow: a step log without .times, or with a damaged one,
// whose lines get estimated times. A part that begins more than 4 MB behind
// the attempt line gets the same times as one read, and none is lost to a
// fixed end of the range.
func TestLogRangeTimesWindow(t *testing.T) {
	if defaultLogReadWindow != 4<<20 {
		t.Fatalf("the product read window is %d, want 4 MiB", defaultLogReadWindow)
	}
	previous := logReadWindow
	logReadWindow = 192 << 10
	t.Cleanup(func() { logReadWindow = previous })
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	lines := []string{"[NightAgent] attempt at " + logReadTestDay.Format(time.RFC3339) + " (resuming: false)"}
	for i := 0; i < 5000; i++ {
		lines = append(lines, fmt.Sprintf("line %06d %s", i, strings.Repeat("x", 48)))
	}
	damaged := make([]int64, len(lines))
	damaged[0], damaged[2500] = logReadTestDay.UnixMilli(), logReadTestDay.Add(400*time.Second).UnixMilli()
	for name, times := range map[string][]int64{"without times": nil, "with two times": damaged} {
		e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
		logReadTestSession(t, s, at, lines, times, logReadTestDay.Add(1000*time.Second))
		q := logQuery{From: logReadTestDay.Add(-time.Hour), To: logReadTestDay.Add(900 * time.Second), Steps: []where{at}}
		_, whole, _ := logReadTestRange(t, e, q)
		q.MaxRows = 1500
		for _, forget := range []bool{false, true} {
			logReadTestSame(t, fmt.Sprintf("%s, forgotten %t", name, forget), logReadTestParts(t, e, q, forget), whole)
		}
	}
}

// TestLogRangeCallsWindow: a tool call more than 4 MB before its result. A
// part behind a row between them names the command in the failed result, as
// one read does, and makes no second row for the call.
func TestLogRangeCallsWindow(t *testing.T) {
	previous := logReadWindow
	logReadWindow = 64 << 10
	t.Cleanup(func() { logReadWindow = previous })
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	call, result := logReadTestTool("t1", "make build")
	lines := []string{"[NightAgent] attempt at " + logReadTestDay.Format(time.RFC3339) + " (resuming: false)", call}
	ms := []int64{logReadTestDay.UnixMilli(), logReadTestDay.UnixMilli() + 1}
	for i := 0; i < 6000; i++ {
		lines = append(lines, fmt.Sprintf("[stderr] build output %06d %s", i, strings.Repeat("y", 40)))
		ms = append(ms, logReadTestDay.UnixMilli()+int64(2+i))
	}
	lines = append(lines, result)
	ms = append(ms, logReadTestDay.UnixMilli()+100000)
	logReadTestSession(t, s, at, lines, ms, time.Time{})
	q := logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{at}}
	_, whole, _ := logReadTestRange(t, e, q)
	q.MaxRows = len(whole) - 2 // stop just before the result, far behind the call
	logReadTestSame(t, "Continue", logReadTestParts(t, e, q, false), whole)
	// A stream that was cut goes on behind the last row the page received,
	// which is not where the request ended: the window path, seeded with the
	// open calls that the marks know.
	_, first, _ := logReadTestRange(t, e, q)
	cut := q
	cut.MaxRows, cut.After = 0, []logRef{logReadTestRef(t, first[len(first)-2].Ref)}
	_, rest, _ := logReadTestRange(t, e, cut)
	logReadTestSame(t, "behind a cut stream", append(first[:len(first)-1:len(first)-1], rest...), whole)
	// After a restart the reader knows nothing of the call: the failed result
	// cannot name it (specification 7.2), but no row comes twice.
	parts := logReadTestParts(t, e, q, true)
	if len(parts) != len(whole) || !strings.HasPrefix(parts[len(parts)-1].Message, "tool failed (exit 1)") && parts[len(parts)-1].Message != whole[len(whole)-1].Message {
		t.Errorf("after a restart %d rows, the last %q; one read %d rows", len(parts), parts[len(parts)-1].Message, len(whole))
	}
	// A restart before the third of four parts: the fourth goes on behind the
	// third, which began inside the log, and makes no row for the call either.
	q.MaxRows = 2000
	_, parts, end := logReadTestRange(t, e, q)
	for i := 0; end.MoreFrom != ""; i++ {
		if i == 1 {
			logReadTestForget()
		}
		q.After = logReadTestAfter(t, end)
		var rows []logRow
		_, rows, end = logReadTestRange(t, e, q)
		parts = append(parts, rows...)
	}
	if len(parts) != len(whole) {
		t.Errorf("a restart before the third part: %d rows, the last %q; one read %d rows", len(parts), parts[len(parts)-1].Message, len(whole))
	}
}

// TestLogRangeFollowBefore: Follow over all sessions keeps a session that ended
// a few minutes before the range open, for a share's clock may differ. Once it
// was read and gave no row, a round reads it again only when it changed.
func TestLogRangeFollowBefore(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	from := logReadTestDay.Add(time.Hour)
	ended := from.Add(-5 * time.Minute)
	var lines []string
	var ms []int64
	for i := 0; i < 12; i++ {
		lines = append(lines, strings.Repeat("o", 1<<20))
		ms = append(ms, ended.UnixMilli()-int64(12-i)*1000)
	}
	for name, times := range map[string][]int64{"with times": ms, "without times": nil} {
		e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
		path := logReadTestSession(t, s, at, lines, times, ended)
		logReadTestFile(t, s, from, logReadTestRecord(from, "run.started", where{}, "in the range", nil))
		q := logQuery{From: from, App: true, AllSteps: true}
		_, _, end := logReadTestRange(t, e, q)
		q.After = logReadTestAfter(t, end)
		before := logReadBytes.Load()
		if _, rows, _ := logReadTestRange(t, e, q); len(rows) != 0 {
			t.Errorf("%s: a round with nothing new gave %d rows", name, len(rows))
		}
		if read := logReadBytes.Load() - before; read >= 1<<20 {
			t.Errorf("%s: one round of Follow with nothing new read %.1f MB", name, float64(read)/(1<<20))
		}
		// A line written after the start of the range is a row of it.
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteString("late line\n")
		must(t, err)
		must(t, f.Close())
		if times != nil {
			logReadTestAppendTime(t, timesPath(path), int64(len(lines))*(1<<20+1), from.Add(time.Minute).UnixMilli())
			// The share's clock is behind: the file seems to have changed before
			// from, and only the slack lets its late line in.
			must(t, os.Chtimes(path, from.Add(-2*time.Minute), from.Add(-2*time.Minute)))
		} else {
			must(t, os.Chtimes(path, from.Add(time.Minute), from.Add(time.Minute)))
		}
		_, rows, _ := logReadTestRange(t, e, q)
		if len(rows) == 0 || rows[len(rows)-1].Message != "late line" || times != nil && len(rows) != 1 {
			t.Errorf("%s: the late line gave %d rows: %.80q", name, len(rows), logReadTestMessages(rows))
		}
	}
}

// logReadTestAppendTime adds an entry to a .times file.
func logReadTestAppendTime(t *testing.T, path string, offset, ms int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	_, err = fmt.Fprintf(f, "%d %d\n", offset, ms)
	must(t, err)
	must(t, f.Close())
}

// TestLogRangeFollowQuiet: Pi writes a message_update line for each token, and
// Copilot its output as it streams; neither gives a row. Follow reads only the
// lines that came since its last round, and the next row is the one that one
// read gives.
func TestLogRangeFollowQuiet(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	start := logReadTestDay.UnixMilli()
	path := logReadTestSession(t, s, at, []string{"[NightAgent] attempt at " + logReadTestDay.Format(time.RFC3339) + " (resuming: false)", `{"type":"session","version":3,"id":"x"}`}, []int64{start, start}, time.Time{})
	q := logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{at}}
	_, first, end := logReadTestRange(t, e, q)
	q.After = logReadTestAfter(t, end)
	update := `{"type":"message_update","message":{"role":"assistant","content":[{"type":"text","text":"` + strings.Repeat("z", 5000) + `"}]}}`
	var updates []string
	for len(updates) < 2400 {
		updates = append(updates, update)
	}
	logReadTestAppend(t, path, start+5000, updates...) // 12 MB
	if _, rows, _ := logReadTestRange(t, e, q); len(rows) != 0 {
		t.Fatalf("lines without rows gave %d rows", len(rows))
	}
	logReadTestAppend(t, path, start+6000, update)
	before := logReadBytes.Load()
	_, rows, _ := logReadTestRange(t, e, q)
	if read := logReadBytes.Load() - before; len(rows) != 0 || read >= 1<<20 {
		t.Fatalf("one round that adds one line of 5 KB read %.1f MB, %d rows", float64(read)/(1<<20), len(rows))
	}
	call, result := logReadTestTool("t1", "make build")
	logReadTestAppend(t, path, start+7000, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"t1","name":"bash","arguments":{"command":"make build"}}]}}`, call, result)
	_, rows, _ = logReadTestRange(t, e, q)
	_, whole, _ := logReadTestRange(t, e, logQuery{From: q.From, Steps: q.Steps})
	logReadTestSame(t, "Follow", append(first, rows...), whole)
}

// TestLogRangeMarksOldest: the reader remembers a bounded number of step logs
// and lets the one go that was used longest ago.
func TestLogRangeMarksOldest(t *testing.T) {
	logReadTestForget()
	t.Cleanup(logReadTestForget)
	info, err := os.Stat(os.Args[0])
	must(t, err)
	logReadMarks{}.keep("first", info)
	logReadMarks{}.keep("second", info)
	for i := 0; i < logReadMarksMost-2; i++ {
		logReadMarks{}.keep(fmt.Sprintf("log-%d", i), info)
	}
	logReadMarksOf("first", info) // used again
	logReadMarks{}.keep("one more", info)
	logReadMarked.Lock()
	defer logReadMarked.Unlock()
	_, first := logReadMarked.logs["first"]
	_, second := logReadMarked.logs["second"]
	if len(logReadMarked.logs) != logReadMarksMost || !first || second {
		t.Fatalf("%d remembered; the one used again %t, the oldest %t", len(logReadMarked.logs), first, second)
	}
}

// TestLogRangeResumeTo: a request behind a row whose to ends before the rows
// that the last request made and did not send leaves them for the next one,
// so no row goes missing (A8), whatever its to was.
func TestLogRangeResumeTo(t *testing.T) {
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	two := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"one"}},{"type":"tool_use","id":"b","name":"Bash","input":{"command":"two"}}]}}`
	logReadTestSession(t, s, at, []string{"[NightAgent] first", two, "[NightAgent] later"}, []int64{ms(1), ms(10), ms(20)}, time.Time{})
	q := logQuery{From: logReadTestDay, Steps: []where{at}}
	_, whole, _ := logReadTestRange(t, e, q)
	q.MaxRows = 2 // "first" and "Bash: one"; "Bash: two" waits
	_, parts, end := logReadTestRange(t, e, q)
	early := q
	early.MaxRows, early.After, early.To = 0, logReadTestAfter(t, end), logReadTestDay.Add(5*time.Second)
	_, rows, end := logReadTestRange(t, e, early)
	if len(rows) != 0 {
		t.Fatalf("a to before the waiting rows gave %q", logReadTestMessages(rows))
	}
	q.MaxRows, q.After = 0, logReadTestAfter(t, end)
	_, rows, _ = logReadTestRange(t, e, q)
	logReadTestSame(t, "behind a request with an earlier to", append(parts, rows...), whole)
}

// TestLogRangeFollowPlain: a harness that writes plain text, such as a command
// of one's own, keeps up to 2 MB of it for its answer. Follow over such a
// growing session still reads only what is new in each round.
func TestLogRangeFollowPlain(t *testing.T) {
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	lines := []string{"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)"}
	times := []int64{ms(0)}
	for i := 0; i < 60000; i++ {
		lines = append(lines, fmt.Sprintf("plain output line %06d %s", i, strings.Repeat("p", 80)))
		times = append(times, ms(1))
	}
	lines = append(lines, "   ") // the answer ends with blanks
	times = append(times, ms(2))
	path := logReadTestSession(t, s, at, lines, times, time.Time{})
	q := logQuery{From: logReadTestDay, Steps: []where{at}}
	_, all, end := logReadTestRange(t, e, q)
	for round := 1; round <= 3; round++ {
		q.After = logReadTestAfter(t, end)
		logReadTestAppend(t, path, ms(10+round), fmt.Sprintf("new %d", round))
		before := logReadBytes.Load()
		var rows []logRow
		_, rows, end = logReadTestRange(t, e, q)
		if read := logReadBytes.Load() - before; read >= 1<<20 || logReadTestMessages(rows) != fmt.Sprintf("new %d", round) {
			t.Fatalf("round %d: %q, read %.1f MB", round, logReadTestMessages(rows), float64(read)/(1<<20))
		}
		all = append(all, rows...)
	}
	// The end of the session gives the same row as one read: it failed, and
	// says why from what the harness printed last.
	logReadTestAppend(t, path, ms(20), `{"type":"turn.failed","error":{"message":"the model went away"}}`)
	q.After = logReadTestAfter(t, end)
	_, rows, _ := logReadTestRange(t, e, q)
	_, whole, _ := logReadTestRange(t, e, logQuery{From: q.From, Steps: q.Steps})
	logReadTestSame(t, "Follow over plain text", append(all, rows...), whole)
}

// logReadTestRef is a ref as the page sends it back.
func logReadTestRef(t *testing.T, text string) logRef {
	t.Helper()
	ref, err := parseLogRef(text)
	must(t, err)
	return ref
}
