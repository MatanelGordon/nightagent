package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// A request that ends inside a private key leaves the next request behind
// the same row the whole key state of the step log: a key printed on standard
// error is hidden in the rows that the next Continue or Follow round sends,
// as one read hides it, also with a line of standard output between its lines.

const (
	logReadTestKeyBody1 = "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW"
	logReadTestKeyBody2 = "QyNTUxOQAAACBhc2RmZ2hqa2xxd2VydHl1aW9wenhjdmJubTEyMzQ1Njc4OTA"
)

// logReadTestKeyShown fails when rows show a part of the key's body.
func logReadTestKeyShown(t *testing.T, name string, rows []logRow) {
	t.Helper()
	encoded, err := json.Marshal(rows)
	must(t, err)
	for _, body := range []string{logReadTestKeyBody1[:24], logReadTestKeyBody2[:24]} {
		if strings.Contains(string(encoded), body) {
			t.Errorf("%s: the rows show the key's body %s: %q", name, body, logReadTestMessages(rows))
		}
	}
}

// logReadTestKeyLines are the lines of a step log with a key on standard
// error, and between before its body lines.
func logReadTestKeyLines(between string) []string {
	lines := []string{"[NightAgent] attempt at 2026-12-18T17:00:00+02:00 (resuming: false)", "[stderr] -----BEGIN OPENSSH PRIVATE KEY-----"}
	if between != "" {
		lines = append(lines, between)
	}
	return append(lines, "[stderr] "+logReadTestKeyBody1, "[stderr] "+logReadTestKeyBody2, "[stderr] -----END OPENSSH PRIVATE KEY-----", "plain after")
}

var logReadTestKeyBetween = map[string]string{
	"nothing":         "",
	"standard output": `{"type":"system","subtype":"init","session_id":"s1","model":"m"}`,
	"a plain line":    "Compiling foo v1.0 (build: ok!)",
}

// TestLogRangeKeyContinue: Continue at each max_rows, so that a part ends
// after each line of the key.
func TestLogRangeKeyContinue(t *testing.T) {
	for name, between := range logReadTestKeyBetween {
		place := where{Run: "2026-12-18_1700", Step: "01a-keys.md"}
		e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
		lines := logReadTestKeyLines(between)
		var ms []int64
		for i := range lines {
			ms = append(ms, logReadTestDay.Add(time.Duration(i+1)*time.Second).UnixMilli())
		}
		logReadTestSession(t, s, place, lines, ms, time.Time{})
		q := logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{place}}
		_, whole, _ := logReadTestRange(t, e, q)
		logReadTestKeyShown(t, name+", one read", whole)
		for most := 1; most < len(lines); most++ {
			q.MaxRows = most
			parts := logReadTestParts(t, e, q, false)
			label := fmt.Sprintf("%s between, parts of %d rows", name, most)
			logReadTestKeyShown(t, label, parts)
			logReadTestSame(t, label, parts, whole)
		}
	}
}

// TestLogRangeKeyFollow: a Follow round ends after the key's first line, and
// the next round gets its body and its end.
func TestLogRangeKeyFollow(t *testing.T) {
	for name, between := range logReadTestKeyBetween {
		place := where{Run: "2026-12-18_1700", Step: "01a-keys.md"}
		e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
		lines := logReadTestKeyLines(between)
		first := 2
		if between != "" {
			first = 3
		}
		ms := func(seconds int) int64 { return logReadTestDay.Add(time.Duration(seconds) * time.Second).UnixMilli() }
		path := logReadTestSession(t, s, place, lines[:first], []int64{ms(1), ms(2), ms(3)}[:first], time.Time{})
		q := logQuery{From: logReadTestDay.Add(-time.Hour), Steps: []where{place}}
		_, rows, end := logReadTestRange(t, e, q)
		q.After = logReadTestAfter(t, end)
		logReadTestAppend(t, path, ms(5), lines[first:]...)
		_, more, _ := logReadTestRange(t, e, q)
		logReadTestKeyShown(t, name+" between, the next round of Follow", more)
		_, whole, _ := logReadTestRange(t, e, logQuery{From: q.From, Steps: q.Steps})
		logReadTestSame(t, name+" between, Follow", append(rows, more...), whole)
	}
}
