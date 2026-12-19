package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestLogRawSecrets hides a secret with a quote or a backslash wherever raw
// JSON becomes text: in the rows of a range and in their full text. JSON
// writes such a secret as \" or \\, so it is hidden only after it was decoded.
func TestLogRawSecrets(t *testing.T) {
	for _, token := range []string{`raw"secret-12345678`, `raw\secret-12345678`} {
		t.Setenv("NIGHTAGENT_TEST_RAW_TOKEN", token)
		value, err := json.Marshal(token)
		must(t, err)
		quoted := string(value)
		place := where{Run: "2026-12-18_1700", Step: "01a-tests.md"}
		e, s := logReadTestEngine(t, logReadTestRun(place.Run, place.Step))
		lines := []string{
			`{"type":"weird.event","x":` + quoted + `}`,
			`{"type":"assistant","message":{"content":[{"type":"image","source":` + quoted + `}]}}`,
			`{"type":"item.completed","item":{"id":"m1","type":"mcp_tool_call","server":"s","tool":"t","arguments":{},"result":{"content":[{"text":` + quoted + `}]},"status":"failed"}}`,
			`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","note":` + quoted + `}}`,
			`{"type":"message_end","message":{"role":"custom","text":` + quoted + `}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t1","name":"Lookup","input":{"filter":{"key":` + quoted + `}}}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"t2","name":"Lookup","input":[1,` + quoted + `]}]}}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"no match","is_error":true}]}}`,
		}
		var ms []int64
		for i := range lines {
			ms = append(ms, logReadTestDay.Add(time.Duration(i+1)*time.Second).UnixMilli())
		}
		logReadTestSession(t, s, place, lines, ms, time.Time{})
		_, rows, _ := logReadTestRange(t, e, logQuery{From: logReadTestDay, Steps: []where{place}})
		if len(rows) < len(lines) {
			t.Fatalf("%d rows for %d lines", len(rows), len(lines))
		}
		for _, row := range rows {
			b, err := json.Marshal(row)
			must(t, err)
			if strings.Contains(string(b), "secret-12345678") {
				t.Errorf("%s: the row shows the secret: %s", token, b)
			}
			for _, view := range []string{"text", "line"} {
				text, err := e.logRaw(row.Ref, view, 0, logsRawMax)
				if err != nil {
					t.Errorf("%s %s: %v", row.Ref, view, err)
					continue
				}
				if strings.Contains(text.Text, "secret-12345678") {
					t.Errorf("%s: view=%s of %s (%s) shows the secret: %s", token, view, row.Ref, row.Event, text.Text)
				}
			}
		}
	}
}
