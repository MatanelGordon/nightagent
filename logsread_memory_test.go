package main

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestLogRangeMemory: a range opens every session at once, and each reads its
// next line before the earliest row is sent. A session must not keep the
// buffer of a long line it has digested, or the memory of a range grows with
// the number of sessions times their longest line.
func TestLogRangeMemory(t *testing.T) {
	const sessions, size = 2, 2 << 20 // above logReadKeepLine, so retaining one per session still fails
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
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	sources, err := plan.open(q, &logReadStats{})
	must(t, err)
	for _, source := range sources {
		if _, err := source.peek(); err != nil {
			t.Fatal(err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	for _, source := range sources {
		source.close()
	}
	if held > 3*logReadKeepLine {
		t.Fatalf("%d sessions that each read a line of %d MB hold %d MB", sessions, size>>20, held>>20)
	}
	t.Logf("%d sessions after a line of %d MB each hold %.1f MB", sessions, size>>20, float64(held)/(1<<20))
}
