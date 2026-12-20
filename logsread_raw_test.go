package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The full text and the original line of a row.

func TestLogRaw(t *testing.T) {
	t.Setenv("NIGHTAGENT_TEST_RAW_TOKEN", `raw"secret-12345678`)
	place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
	e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
	output := strings.Repeat("שורה ארוכה 🌙 ", 3000) + `raw"secret-12345678`
	encoded, err := json.Marshal(output)
	must(t, err)
	result := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x","content":` + string(encoded) + `,"is_error":false}]}}`
	lines := []string{
		`{"type":"session.start","data":{"sessionId":"c","selectedModel":"gpt"}}`,
		`{"type":"session.error","data":{"message":"429 rate limit"}}`,
		`{"type":"result","sessionId":"c","exitCode":1}`,
		result,
		"[stderr] plain text with raw\"secret-12345678",
	}
	path := logReadTestSession(t, s, place, lines, []int64{1, 2, 3, 4, 5}, time.Time{})
	record := logReadTestRecord(logReadTestDay, "step.failed", place, "it failed", fields{"cause": "attempt", "exit_code": 1})
	file := logReadTestFile(t, s, logReadTestDay, record)
	offsets := []int64{0}
	for _, line := range lines {
		offsets = append(offsets, offsets[len(offsets)-1]+int64(len(line))+1)
	}
	ref := func(line, part int) string {
		return logRef{Run: place.Run, Step: place.Step, Offset: offsets[line], Part: part}.String()
	}
	appRef := "a:" + logReadFilePart(filepath.Base(file)) + ":0"
	t.Run("parts of 6,000 characters", func(t *testing.T) {
		var whole strings.Builder
		offset, parts := 0, 0
		for {
			part, err := e.logRaw(ref(3, 0), "text", offset, logsRawLength)
			must(t, err)
			if !utf8.ValidString(part.Text) || utf8.RuneCountInString(part.Text) > logsRawLength {
				t.Fatalf("part %d is not whole characters", parts)
			}
			whole.WriteString(part.Text)
			parts++
			if part.Next == 0 {
				if part.Total != utf8.RuneCountInString(whole.String()) {
					t.Fatalf("total %d, read %d", part.Total, utf8.RuneCountInString(whole.String()))
				}
				break
			}
			offset = part.Next
		}
		if want := strings.Replace(output, `raw"secret-12345678`, "[hidden]", 1); whole.String() != want || parts != (utf8.RuneCountInString(want)+logsRawLength-1)/logsRawLength {
			t.Fatalf("%d parts, the text differs: %t", parts, whole.String() != want)
		}
	})
	t.Run("the original line and the readable texts", func(t *testing.T) {
		line, err := e.logRaw(ref(3, 0), "line", 0, logsRawMax)
		must(t, err)
		var got, want any
		must(t, json.Unmarshal([]byte(line.Text), &got))
		must(t, json.Unmarshal([]byte(strings.Replace(result, `raw\"secret-12345678`, "[hidden]", 1)), &want))
		if !reflect.DeepEqual(got, want) || !strings.HasPrefix(line.Text, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"x"`) {
			t.Errorf("the line is %.200s", line.Text)
		}
		for _, c := range []struct{ ref, view, want string }{
			{ref(2, 0), "text", "429 rate limit"},
			{ref(3, 1000), "text", "tool: (the call is not in the part of the log that was read)"},
			{ref(4, 0), "text", "plain text with [hidden]"},
			{ref(4, 0), "line", "[stderr] plain text with [hidden]"},
			{ref(0, 0), "text", "Session opened with gpt"},
			{appRef, "text", "it failed\n\ncause: attempt\nexit_code: 1"},
			{appRef, "line", strings.TrimSuffix(record, "\n")},
		} {
			text, err := e.logRaw(c.ref, c.view, 0, logsRawMax)
			if err != nil || text.Text != c.want || text.Next != 0 {
				t.Errorf("%s %s: %q %v", c.ref, c.view, text.Text, err)
			}
		}
	})
	t.Run("404", func(t *testing.T) {
		for _, c := range []string{ref(1, 0)[:len(ref(1, 0))-3] + "1:0", ref(3, 7), "a:" + logReadFilePart(filepath.Base(file)) + ":5", "a:20261219T000000.000Z:0"} {
			if _, err := e.logRaw(c, "text", 0, 10); !errors.Is(err, errLogGone) {
				t.Errorf("%s gave %v", c, err)
			}
		}
		copied := filepath.Join(t.TempDir(), "elsewhere.log")
		b, err := os.ReadFile(path)
		must(t, err)
		write(t, copied, string(b))
		must(t, os.Remove(path))
		must(t, os.Symlink(copied, path))
		if _, err := e.logRaw(ref(3, 0), "line", 0, 10); !errors.Is(err, errLogGone) {
			t.Errorf("a link in place of the step log gave %v", err)
		}
	})
	t.Run("download", func(t *testing.T) {
		response := httptest.NewRecorder()
		logsRawAnswer(response, httptest.NewRequest("GET", "/api/logs/raw", nil), logsRawAsk{ref: appRef, view: "line", download: true}, e.logRawText)
		if response.Code != 200 || response.Body.String() != strings.TrimSuffix(record, "\n") {
			t.Errorf("%d %q", response.Code, response.Body)
		}
	})
}

// TestLogRawEnded: the full text of the row that ends a session agrees with
// the row, for each harness. Pi decides between failed and finished from the
// lines before its agent_end, so that row is read with the lines before it.
func TestLogRawEnded(t *testing.T) {
	samples := []string{"pi-limit.jsonl", "pi.jsonl", "claude-limit.jsonl", "claude.jsonl", "codex-limit.jsonl", "codex.jsonl", "copilot-limit.jsonl", "copilot.jsonl"}
	var steps []string
	for i := range samples {
		steps = append(steps, fmt.Sprintf("%02da-sample.md", i+1))
	}
	night := logReadTestRun("2026-12-18_1700", steps...)
	e, s := logReadTestEngine(t, night)
	logRawTestForget()
	t.Cleanup(logRawTestForget)
	for i, sample := range samples {
		lines := []string{"[NightAgent] attempt at " + logReadTestDay.Format(time.RFC3339) + " (resuming: false)"}
		lines = append(lines, strings.Split(strings.TrimSuffix(recorded(t, sample), "\n"), "\n")...)
		var ms []int64
		for j := range lines {
			ms = append(ms, logReadTestDay.Add(time.Duration(j)*time.Second).UnixMilli())
		}
		logReadTestSession(t, s, where{Run: night.ID, Step: steps[i]}, lines, ms, time.Time{})
	}
	_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay.Add(-time.Hour), AllSteps: true})
	ended := map[string]string{}
	for _, row := range rows {
		if row.Event != "session.failed" && row.Event != "session.finished" {
			continue
		}
		ended[row.Step] = row.Event
		full, err := e.logRaw(row.Ref, "text", 0, logsRawMax)
		must(t, err)
		want := full.Text
		if row.Event == "session.failed" {
			want = logDigestOneLine("Failed: "+full.Text, logDigestMessage)
		}
		if want != row.Message {
			t.Errorf("%s: the row %s says %q, its full text %q", samples[logRawTestIndex(steps, row.Step)], row.Event, row.Message, full.Text)
		}
	}
	if len(ended) != len(samples) || ended[steps[0]] != "session.failed" {
		t.Errorf("the sessions ended with %v", ended)
	}
}

// logRawTestIndex is the place of a step among steps.
func logRawTestIndex(steps []string, step string) int {
	for i, name := range steps {
		if name == step {
			return i
		}
	}
	return -1
}
