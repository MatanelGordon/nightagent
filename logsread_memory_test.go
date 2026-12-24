package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestLogRangeMemory: a range opens every session at once, and each reads its
// next line before the earliest row is sent. A session must not keep the
// buffer of a long line it has digested, or the memory of a range grows with
// the number of sessions times their longest line.
func TestLogRangeMemory(t *testing.T) {
	previous := logReadKeepLine
	logReadKeepLine = 128 << 10
	t.Cleanup(func() { logReadKeepLine = previous })
	const sessions = 2
	size := 2 * logReadKeepLine // retaining one line per session still exceeds the guard below
	var steps []string
	for i := 1; i <= sessions; i++ {
		steps = append(steps, fmt.Sprintf("%02da-step.md", i))
	}
	night := logReadTestRun("2026-12-18_1700", steps...)
	e, s := logReadTestEngine(t, night)
	encoded, err := json.Marshal(strings.Repeat("abcdefghij ", size/11))
	must(t, err)
	big := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":` + string(encoded) + `,"is_error":false}]}}`
	small := `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`
	for i, name := range steps {
		ms := logReadTestDay.Add(time.Duration(i) * time.Second).UnixMilli()
		logReadTestSession(t, s, where{Run: night.ID, Step: name}, []string{big, small}, []int64{ms, ms + 100000}, time.Time{})
	}
	q := logQuery{From: logReadTestDay.Add(-time.Hour), AllSteps: true}
	plan := e.logReadPlan(q)
	sources, err := plan.open(q, &logReadStats{})
	must(t, err)
	t.Cleanup(func() {
		for _, source := range sources {
			source.close()
		}
	})
	for _, source := range sources {
		if _, err := source.peek(); err != nil {
			t.Fatal(err)
		}
		session := source.(*logReadSession)
		if held := cap(session.lines.buf); held > logReadKeepLine {
			t.Fatalf("a session that read a line of %d KiB kept a %d KiB buffer", size>>10, held>>10)
		}
	}
}
