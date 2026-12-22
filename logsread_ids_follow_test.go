package main

import (
	"fmt"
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
			for len(lines) < 120 { // 12 MB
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
				if len(rows) != 1 || rows[0].Session != c.want || read > 2*logReadWindow+2<<20 {
					t.Fatalf("round %d after a restart: %v, read %.1f MB", round, logIDsTestSessions(rows), float64(read)/(1<<20))
				}
				q.After = logReadTestAfter(t, next)
			}
			// A fresh attempt has the id it reports, not the one run.json saved before.
			logReadTestAppend(t, path, ms(5), logIDsTestFresh, logIDsTestInit("sess-new"), logIDsTestSaid)
			_, rows, _ := logReadTestRange(t, e, q)
			for _, row := range rows {
				if len(rows) < 2 || row.Session != "sess-new" {
					t.Fatalf("a fresh attempt after a restart: %v", logIDsTestSessions(rows))
				}
			}
		})
	}
}
