package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestLogDigestSpeed reads a session of 42 MB, the largest one measured, with
// its times, from the disk to the rows of a range. The target is 40 MB/s, about
// 1 s; the test allows twice that, 21 MB/s, for a machine that is busy with
// other work, and takes the fastest of logDigestSpeedRounds reads. It
// measured 55 to 75 MB/s.
// logDigestSpeedRounds is how many times TestLogDigestSpeed reads the session.
const logDigestSpeedRounds = 3

func TestLogDigestSpeed(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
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
	// The fastest of a few reads, each by a new engine of its own so that no
	// cache helps: a shared CI machine measured from 22 to 39 MB/s for the same
	// code, so one read alone fails on a busy moment.
	var took time.Duration
	for round := 0; round < logDigestSpeedRounds; round++ {
		e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
		logReadTestSession(t, s, at, lines, times, time.Time{})
		started := time.Now()
		_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{at}})
		if elapsed := time.Since(started); round == 0 || elapsed < took {
			took = elapsed
		}
		if len(rows) < len(lines) {
			t.Fatalf("%d rows of %d lines", len(rows), len(lines))
		}
	}
	limit := logDigestTestSlower * 2 * time.Second
	if os.Getenv("CI") != "" {
		// GitHub's shared runners read this session at 21 to 39 MB/s, a third of
		// a Codespace's speed with the same code, and in a busy hour no faster
		// than 21 MB/s in any of the rounds. CI still fails a read slower than
		// 10 MB/s.
		limit *= 2
	}
	if took > limit {
		t.Fatalf("%d MB took %v", size>>20, took)
	}
	t.Logf("a session of %.1f MB in %v: %.0f MB/s", float64(size)/(1<<20), took.Round(time.Millisecond), float64(size)/(1<<20)/took.Seconds())
}
