package main

import (
	"strings"
	"testing"
	"time"
)

// A secret that becomes known after a text was made is hidden from then on
// (specification 6.7), also in the full texts that raw keeps and in the rows
// that a request kept for the next one behind the same row.

const logReadTestLater = "later-secret-12345678"

func TestLogRawLaterSecret(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	logRawTestForget()
	t.Cleanup(logRawTestForget)
	lines := []string{`{"type":"assistant","message":{"content":[{"type":"text","text":"the key is ` + logReadTestLater + `"}]}}`}
	logReadTestSession(t, s, place, lines, []int64{logReadTestDay.Add(time.Second).UnixMilli()}, time.Time{})
	ref := logRef{Run: place.Run, Step: place.Step}.String()
	for _, view := range []string{"line", "text"} {
		if first, err := e.logRaw(ref, view, 0, logsRawMax); err != nil || !strings.Contains(first.Text, logReadTestLater) {
			t.Fatalf("view=%s, not a secret yet: %q %v", view, first.Text, err)
		}
	}
	t.Setenv("NIGHTAGENT_TEST_LATER_TOKEN", logReadTestLater) // now the log knows it
	for _, view := range []string{"line", "text"} {
		second, err := e.logRaw(ref, view, 0, logsRawMax)
		if err != nil || strings.Contains(second.Text, logReadTestLater) {
			t.Errorf("view=%s: the kept text shows a secret that is known now: %q %v", view, second.Text, err)
		}
	}
}

func TestLogRangeLaterSecret(t *testing.T) {
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	two := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"echo one"}},{"type":"tool_use","id":"b","name":"Bash","input":{"command":"echo ` + logReadTestLater + `"}}]}}`
	logReadTestSession(t, s, place, []string{two, "[NightAgent] later"}, []int64{logReadTestDay.Add(time.Second).UnixMilli(), logReadTestDay.Add(2 * time.Second).UnixMilli()}, time.Time{})
	q := logQuery{From: logReadTestDay, Steps: []where{place}, MaxRows: 1} // "Bash: echo two" waits for the next request
	_, _, end := logReadTestRange(t, e, q)
	t.Setenv("NIGHTAGENT_TEST_LATER_TOKEN", logReadTestLater)
	q.MaxRows, q.After = 0, logReadTestAfter(t, end)
	_, rows, _ := logReadTestRange(t, e, q)
	if messages := logReadTestMessages(rows); messages != "Bash: echo [hidden] later" {
		t.Errorf("behind the row, after the secret became known: %q", messages)
	}
}
