package main

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The sessions of the rows of Follow. After a restart the reader knows only
// the window before the after (specification 7.2), so the session of a long
// attempt comes from what that window says, or from what run.json saved.

// TestLogIDsFollowRestart: after a restart, Follow behind a row of an attempt
// that began far more than logReadWindow before it reads that window and what
// is new, not the whole step log, and its rows keep their session.
func TestLogIDsFollowRestart(t *testing.T) {
	if defaultLogReadWindow != 4<<20 {
		t.Fatalf("the product read window is %d, want 4 MiB", defaultLogReadWindow)
	}
	previous := logReadWindow
	logReadWindow = 256 << 10
	t.Cleanup(func() { logReadWindow = previous })
	ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	said := func(id string) string {
		return fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"text","text":%q}]}}`, id, strings.Repeat("w", 100<<10))
	}
	for _, c := range []struct {
		name, first, each, saved, want string
	}{
		{"the id only in the first line, and saved in run.json", `{"type":"thread.started","thread_id":"th-1"}`, "[stderr] " + strings.Repeat("z", 100<<10), "th-1", "th-1"},
		{"the id in every line", logIDsTestInit("sess-W"), said("sess-W"), "", "sess-W"},
		{"no id, nothing saved", "plain words", "[stderr] " + strings.Repeat("z", 100<<10), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			at := where{Run: "2026-12-18_1700", Step: "01a-long.md"}
			night := logReadTestRun(at.Run, at.Step)
			night.Steps[0].Session = c.saved
			e, s := logReadTestEngine(t, night)
			lines := []string{logIDsTestFresh, c.first}
			times := []int64{ms(0), ms(1)}
			for len(lines) < 12 { // more than four test read windows
				lines = append(lines, c.each)
				times = append(times, ms(2))
			}
			path := logReadTestSession(t, s, at, lines, times, time.Time{})
			q := logQuery{From: logReadTestDay, Steps: []where{at}}
			_, whole, end := logReadTestRange(t, e, q)
			for _, row := range whole {
				if row.Session != c.want {
					t.Fatalf("one read: %s", strings.Join(logIDsTestSessions(whole[:3]), " "))
				}
			}
			q.After = logReadTestAfter(t, end)
			for round := 1; round <= 2; round++ {
				if round == 1 {
					logReadTestForget()
				}
				logReadTestAppend(t, path, ms(2+round), logIDsTestSaid)
				before := logReadBytes.Load()
				_, rows, next := logReadTestRange(t, e, q)
				read := logReadBytes.Load() - before
				if len(rows) != 1 || rows[0].Session != c.want || read > 2*logReadWindow+2*logReadChunk {
					t.Fatalf("round %d after a restart: %v, read %.1f MB", round, logIDsTestSessions(rows), float64(read)/(1<<20))
				}
				q.After = logReadTestAfter(t, next)
			}
			// A fresh attempt has the id it reports, not the one run.json saved before.
			logReadTestAppend(t, path, ms(5), logIDsTestFresh, logIDsTestInit("sess-new"), logIDsTestSaid)
			_, rows, _ := logReadTestRange(t, e, q)
			if len(rows) != 3 {
				t.Fatalf("a fresh attempt after a restart, its attempt, init and text: %v", logIDsTestSessions(rows))
			}
			for _, row := range rows {
				if row.Session != "sess-new" {
					t.Fatalf("a fresh attempt after a restart: %v", logIDsTestSessions(rows))
				}
			}
		})
	}
}

// TestLogIDsFollowWaits: the rows of an attempt that has just begun wait for
// the next request until its harness says its session, so that Follow, which
// sends no row twice, sends them with it. They wait at most logIDsWait after
// the attempt began, and a download does not wait.
func TestLogIDsFollowWaits(t *testing.T) {
	now := time.Now()
	ms := func(seconds int) int64 { return now.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	attempt := func(seconds int) string {
		return "[NightAgent] attempt at " + now.Add(time.Duration(seconds)*time.Second).Format(time.RFC3339) + " (resuming: false)"
	}
	night := logReadTestRun("2026-12-18_1700", "01a-live.md", "02a-plain.md", "03a-plain.md")
	for _, p := range night.Steps {
		p.Status = "running"
	}
	e, s := logReadTestEngine(t, night)
	live := where{Run: night.ID, Step: "01a-live.md"}
	path := logReadTestSession(t, s, live, []string{attempt(-600), logIDsTestInit("sess-1"), logIDsTestSaid}, []int64{ms(-600), ms(-599), ms(-598)}, time.Time{})
	q := logQuery{From: now.Add(-time.Hour), Steps: []where{live}}
	_, first, end := logReadTestRange(t, e, q)
	q.After = logReadTestAfter(t, end)
	logReadTestAppend(t, path, ms(-1), attempt(-2), stderrMark+"warming up")
	if _, rows, next := logReadTestRange(t, e, q); len(rows) != 0 || !reflect.DeepEqual(next.Last, end.Last) {
		t.Fatalf("before the harness said its id: %v, last %v", logIDsTestSessions(rows), next.Last)
	}
	download := logQuery{From: q.From, Steps: q.Steps, Format: "jsonl"}
	if _, rows, _ := logReadTestRange(t, e, download); len(rows) != 5 || rows[4].Session != "" {
		t.Fatalf("a download: %v", logIDsTestSessions(rows))
	}
	logReadTestAppend(t, path, ms(0), logIDsTestInit("sess-2"), logIDsTestSaid)
	_, rows, _ := logReadTestRange(t, e, q)
	if got := strings.Join(logIDsTestSessions(rows), " "); len(rows) != 4 || strings.Count(got, "/sess-2") != 4 {
		t.Fatalf("with the id: %s", got)
	}
	_, whole, _ := logReadTestRange(t, e, logQuery{From: q.From, Steps: q.Steps})
	logReadTestSame(t, "Follow that waited", append(first, rows...), whole)
	// A harness that says no id: its rows wait until logIDsWait after the attempt began.
	for _, c := range []struct {
		step        string
		began, rows int
	}{{"02a-plain.md", -2, 0}, {"03a-plain.md", -int(logIDsWait/time.Second) - 1, 2}} {
		plain := where{Run: night.ID, Step: c.step}
		logReadTestSession(t, s, plain, []string{attempt(c.began), "plain words"}, []int64{ms(c.began), ms(c.began)}, time.Time{})
		if _, rows, _ := logReadTestRange(t, e, logQuery{From: q.From, Steps: []where{plain}}); len(rows) != c.rows || c.rows > 0 && rows[1].Session != "" {
			t.Errorf("an attempt that began %d s ago: %v", c.began, logIDsTestSessions(rows))
		}
	}
}

// TestLogIDsFollowLaunch: a step that begins an attempt after the range took
// the state of the steps, and writes its first lines before the range opens
// its step log, holds the rows of that attempt as a running step does. The
// state line is sent between the two, so the test launches the attempt there.
func TestLogIDsFollowLaunch(t *testing.T) {
	now := time.Now()
	ms := func(seconds int) int64 { return now.Add(time.Duration(seconds) * time.Second).UnixMilli() }
	attempt := func(seconds int) string {
		return "[NightAgent] attempt at " + now.Add(time.Duration(seconds)*time.Second).Format(time.RFC3339) + " (resuming: false)"
	}
	night := logReadTestRun("2026-12-18_1700", "01a-next.md")
	p := night.Steps[0]
	p.Status = "retrying"
	e, s := logReadTestEngine(t, night)
	at := where{Run: night.ID, Step: p.Name}
	path := logReadTestSession(t, s, at, []string{attempt(-600), logIDsTestInit("sess-1"), logIDsTestSaid}, []int64{ms(-600), ms(-599), ms(-598)}, time.Time{})
	q := logQuery{From: now.Add(-time.Hour), Steps: []where{at}}
	_, _, end := logReadTestRange(t, e, q)
	q.After = logReadTestAfter(t, end)
	launch := func() { // as engine.launch, then engine.attempt outside the lock
		e.mu.Lock()
		p.Status, p.Attempts = "running", p.Attempts+1
		e.mu.Unlock()
		logReadTestAppend(t, path, ms(-1), attempt(-1), stderrMark+"warming up")
	}
	var rows []logRow
	next, err := e.logRange(context.Background(), q, func(row logRow) error {
		if row.State != nil {
			launch()
			return nil
		}
		rows = append(rows, row)
		return nil
	})
	must(t, err)
	if len(rows) != 0 || !reflect.DeepEqual(next.Last, end.Last) {
		t.Fatalf("an attempt that began while the range opened: %v, last %v", logIDsTestSessions(rows), next.Last)
	}
	logReadTestAppend(t, path, ms(0), logIDsTestInit("sess-2"), logIDsTestSaid)
	_, rows, _ = logReadTestRange(t, e, q)
	if got := strings.Join(logIDsTestSessions(rows), " "); len(rows) != 4 || strings.Count(got, "/sess-2") != 4 {
		t.Fatalf("with the id: %s", got)
	}
}
