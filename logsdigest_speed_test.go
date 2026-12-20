package main

import (
	"strings"
	"testing"
	"time"
)

// TestLogDigestSpeed reads a session of 42 MB, the largest one measured, with
// its times, from the disk to the rows of a range. The target is 40 MB/s, about
// 1 s; the test allows twice that, 21 MB/s, for a machine that is busy with
// other work. It measured 55 to 75 MB/s.
func TestLogDigestSpeed(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	block := strings.Split(strings.TrimSuffix(recorded(t, "claude-tools.jsonl"), "\n"), "\n")
	output := strings.Repeat(`ok   \tnightagent/internal/package\t0.512s\n`, 12000)
	big := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"` + output + `","is_error":false}]}}`
	var lines []string
	var times []int64
	size := 0
	for size < 42<<20 {
		for _, line := range append(block, big) {
			lines = append(lines, line)
			times = append(times, logReadTestDay.Add(time.Duration(len(lines))*time.Millisecond).UnixMilli())
			size += len(line) + 1
		}
	}
	logReadTestSession(t, s, at, lines, times, time.Time{})
	started := time.Now()
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{at}})
	took := time.Since(started)
	if len(rows) < len(lines) {
		t.Fatalf("%d rows of %d lines", len(rows), len(lines))
	}
	if took > logDigestTestSlower*2*time.Second {
		t.Fatalf("%d MB took %v", size>>20, took)
	}
	t.Logf("a session of %.1f MB in %v: %.0f MB/s", float64(size)/(1<<20), took.Round(time.Millisecond), float64(size)/(1<<20)/took.Seconds())
}
