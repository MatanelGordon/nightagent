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

// TestLogRawSecretsKeys hides the keys of JSON objects too, in the original
// line of a row and in the ZIP: the arguments of a call may be keyed by an
// address with a password or by a token. The keys of a record itself, which
// NightAgent writes, stay as they are.
func TestLogRawSecretsKeys(t *testing.T) {
	t.Setenv("NIGHTAGENT_TEST_KEYS_TOKEN", "keyed-secret-12345678")
	line := []byte(`{"type":"item.completed","item":{"type":"mcp_tool_call","arguments":{"https://bot:hunter2secret@git.example.com/x.git":"clone","ghp_abcdefghijklmnopqrstuvwxyz0123":1,"keyed-secret-12345678":true}}}`)
	hide := events.scrubber()
	for name, text := range map[string]string{
		"view=line": logRawHideLine(line, hide),
		"ZIP":       logRawHideKeyed(line, hide),
	} {
		for _, secret := range []string{"hunter2secret", "ghp_abcdefghij", "keyed-secret"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s shows %s: %s", name, secret, text)
			}
		}
		if !strings.Contains(text, `"https://[hidden]@git.example.com/x.git":"clone"`) || !json.Valid([]byte(text)) {
			t.Errorf("%s: %s", name, text)
		}
	}
	record := logReadTestRecord(logReadTestDay, "step.failed", where{Run: "2026-12-18_1700"}, "it failed", fields{"cause": "attempt", "env": map[string]any{"keyed-secret-12345678": "x"}})
	text := logRawHideRecord([]byte(strings.TrimSuffix(record, "\n")), hide, logReadNames())
	var got map[string]any
	must(t, json.Unmarshal([]byte(text), &got))
	if strings.Contains(text, "keyed-secret") || got["event"] != "step.failed" || got["run"] != "2026-12-18_1700" || got["message"] != "it failed" {
		t.Errorf("the record became %s", text)
	}
}
