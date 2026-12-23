package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

const logDigestBenchmarkSize = 42 << 20

func logDigestReadOnceSize() int {
	if logDigestTestSlower > 1 {
		return 512 << 10
	}
	return 1 << 20
}

// logDigestTestLines makes a session like the largest one measured: ordinary
// harness lines alternate with long tool results.
func logDigestTestLines(tb testing.TB, target int) ([]string, int) {
	tb.Helper()
	recorded, err := os.ReadFile("testdata/harness/claude-tools.jsonl")
	if err != nil {
		tb.Fatal(err)
	}
	block := strings.Split(strings.TrimSuffix(string(recorded), "\n"), "\n")
	output := strings.Repeat(`ok   \tnightagent/internal/package\t0.512s\n`, 12000)
	big := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"call-1","content":"` + output + `","is_error":false}]}}`
	var lines []string
	size := 0
	for size < target {
		for _, line := range block {
			lines = append(lines, line)
			size += len(line) + 1
		}
		lines = append(lines, big)
		size += len(big) + 1
	}
	return lines, size
}

// TestLogDigestReadsOnce reads a session from disk to the rows of a
// range. The byte count makes a second pass fail independently of machine
// speed; the benchmark below retains the throughput measurement.
func TestLogDigestReadsOnce(t *testing.T) {
	t.Run("long lines", func(t *testing.T) {
		lines, size := logDigestTestLines(t, logDigestReadOnceSize())
		logDigestTestReadsOnce(t, lines, size)
	})
	t.Run("many short lines", func(t *testing.T) {
		lines := []string{logIDsTestFresh, logIDsTestInit("only-id")}
		size := len(lines[0]) + len(lines[1]) + 2
		for size < logDigestReadOnceSize() {
			lines = append(lines, logIDsTestSaid)
			size += len(logIDsTestSaid) + 1
		}
		logDigestTestReadsOnce(t, lines, size)
	})
}

func logDigestTestReadsOnce(t *testing.T, lines []string, size int) {
	t.Helper()
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(at.Run, at.Step))
	times := make([]int64, len(lines))
	for i := range lines {
		times[i] = logReadTestDay.Add(time.Duration(i+1) * time.Millisecond).UnixMilli()
	}
	path := logReadTestSession(t, s, at, lines, times, time.Time{})
	logInfo, err := os.Stat(path)
	must(t, err)
	timesInfo, err := os.Stat(timesPath(path))
	must(t, err)

	before := logReadBytes.Load()
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{at}})
	read := logReadBytes.Load() - before
	if len(rows) < len(lines) {
		t.Fatalf("%d rows of %d lines", len(rows), len(lines))
	}
	if limit := logInfo.Size() + timesInfo.Size() + 2*logReadChunk; read > limit {
		t.Fatalf("a session of %d bytes was read more than once: read %d bytes (limit %d)", size, read, limit)
	}
}

func BenchmarkLogDigest(b *testing.B) {
	b.StopTimer()
	at := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(b, logReadTestRun(at.Run, at.Step))
	lines, size := logDigestTestLines(b, logDigestBenchmarkSize)
	times := make([]int64, len(lines))
	for i := range lines {
		times[i] = logReadTestDay.Add(time.Duration(i+1) * time.Millisecond).UnixMilli()
	}
	logReadTestSession(b, s, at, lines, times, time.Time{})
	b.SetBytes(int64(size))
	b.ReportAllocs()
	b.ResetTimer()
	b.StartTimer()
	for i := 0; i < b.N; i++ {
		_, rows, _ := logReadTestRange(b, e, logQuery{From: logReadTestDay, Steps: []where{at}})
		if len(rows) < len(lines) {
			b.Fatalf("%d rows of %d lines", len(rows), len(lines))
		}
	}
}
