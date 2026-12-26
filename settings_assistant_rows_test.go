package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// assistProposes is one change as a model answers it.
func assistProposes(key string, value any) map[string]any {
	return map[string]any{"key": key, "value": value, "reason": "the request says so"}
}

// TestSettingsAssistWindows: rows that the model writes its own way come back
// in the exact form, as Save would store them.
func TestSettingsAssistWindows(t *testing.T) {
	stand := assistAnswers(t, map[string]any{"changes": []any{assistProposes("schedule.windows", []string{"sunday-thursday 18:30-07:30", "Fri, Sat 00:00–23:00"})}})
	e := assistEngine(t, stand.server.URL, nil)
	status, reply := assistCall(t, e, map[string]any{"request": "on sunday-thursday 18:30-07:30 but on friday-saturday 00:00-23:00", "section": "schedule"})
	if status != http.StatusOK || len(reply.Changes) != 1 || len(reply.Rejected) != 0 {
		t.Fatalf("answer %d: %+v", status, reply)
	}
	if got := asJSON(t, reply.Changes[0].Value); reply.Changes[0].Key != "schedule.windows" || got != `["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]` {
		t.Errorf("proposed %s = %s", reply.Changes[0].Key, got)
	}
	if e.s.advanced() || e.pending.advanced() {
		t.Error("a proposal was saved")
	}
}

// TestSettingsAssistWindowsWrongRow: a row that Save would refuse is reported
// with its number and its reason, and not proposed.
func TestSettingsAssistWindowsWrongRow(t *testing.T) {
	many := make([]string, maxWindows+1)
	for i := range many {
		many[i] = "Mon 01:00-02:00"
	}
	for name, test := range map[string]struct {
		value any
		why   string
	}{
		"not a day":     {[]string{"Sun-Thu 18:30-07:30", "Funday 10:00-12:00"}, `schedule.windows: row 2: "Funday" is not a day such as Sun`},
		"no day":        {[]string{"18:30-07:30"}, "schedule.windows: row 1: pick at least one day"},
		"too many":      {many, "schedule.windows: at most 14 rows"},
		"not a list":    {"Sun-Thu 18:30-07:30", "The value must be a list of text."},
		"a list of map": {[]any{map[string]any{"days": "Sun-Thu", "start": "18:30", "stop": "07:30"}}, "The value must be a list of text."},
	} {
		t.Run(name, func(t *testing.T) {
			stand := assistAnswers(t, map[string]any{"changes": []any{assistProposes("schedule.windows", test.value), assistProposes("budget.max_retries", 5)}})
			_, reply := assistCall(t, assistEngine(t, stand.server.URL, nil), map[string]any{"request": "other hours at the weekend"})
			if got, ok := reply.rejection("schedule.windows"); !ok || got.Kind != "invalid" || got.Reason != test.why {
				t.Errorf("rejection %+v, want invalid: %s", got, test.why)
			}
			if len(reply.Changes) != 1 || reply.Changes[0].Key != "budget.max_retries" {
				t.Errorf("changes = %+v", reply.Changes)
			}
		})
	}
}

// TestSettingsAssistWindowsBackToSimple: the same hours on all days are Simple
// again: no row, and the three settings of Simple.
func TestSettingsAssistWindowsBackToSimple(t *testing.T) {
	stand := assistAnswers(t, map[string]any{"changes": []any{
		assistProposes("schedule.windows", []string{}),
		assistProposes("schedule.days", []string{"Friday", "Saturday"}),
		assistProposes("schedule.start", "22:00"),
	}})
	e := assistEngine(t, stand.server.URL, func(c config) { c["schedule"]["windows"] = ownersHours })
	_, reply := assistCall(t, e, map[string]any{"request": "only friday and saturday from 22:00"})
	rows, proposed := reply.change("schedule.windows")
	if !proposed || asJSON(t, rows.Value) != "[]" || len(reply.Changes) != 3 || len(reply.Rejected) != 0 {
		t.Errorf("answer %+v", reply)
	}
	// With the rows that are saved already, the same rows are no change.
	same := assistAnswers(t, map[string]any{"changes": []any{assistProposes("schedule.windows", []string{"sun-thu 18:30–7:30", "friday,saturday 0:00-23:00"})}})
	_, reply = assistCall(t, assistEngine(t, same.server.URL, func(c config) { c["schedule"]["windows"] = ownersHours }), map[string]any{"request": "the same again"})
	if got, _ := reply.rejection("schedule.windows"); got.Kind != "unchanged" || len(reply.Changes) != 0 {
		t.Errorf("the saved rows in other words: %+v", reply)
	}
}

// TestSettingsAssistWindowsInstructions: the model is told the rows: by the
// shipped instructions, with the owner's example, and by the schema.
func TestSettingsAssistWindowsInstructions(t *testing.T) {
	shipped, err := os.ReadFile("templates/settings_assistant.txt")
	must(t, err)
	for _, part := range []string{
		`"schedule.windows"`,
		`"sunday to thursday 18:30-07:30 but friday and saturday 00:00-23:00" is {"key":"schedule.windows","value":["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"],"reason":"…"}`,
		`propose only "schedule.windows", with one row for each group of days that share their hours`,
		`propose "schedule.windows" as [] together with those three settings`,
	} {
		if !strings.Contains(string(shipped), part) {
			t.Errorf("the shipped instructions lack %q", part)
		}
	}
	for number := 1; number <= 8; number++ {
		if line := "\n" + string(rune('0'+number)) + ". "; strings.Count(string(shipped), line) != 1 {
			t.Errorf("the shipped instructions must have rule %d once", number)
		}
	}
	stand := assistAnswers(t, `{"changes":[],"note":""}`)
	e := assistEngine(t, stand.server.URL, func(c config) { c["schedule"]["windows"] = ownersHours })
	assistCall(t, e, map[string]any{"request": "x"})
	var sent struct {
		Schema  []map[string]string `json:"schema"`
		Current map[string]any      `json:"current"`
	}
	must(t, json.Unmarshal([]byte(stand.calls()[0].Body["messages"].([]any)[1].(map[string]any)["content"].(string)), &sent))
	notes := map[string]string{}
	for _, item := range sent.Schema {
		notes[item["key"]] = item["type"] + ": " + item["note"]
	}
	if note := notes["schedule.windows"]; !strings.HasPrefix(note, "list of text: list of rows for hours that differ by day") || !strings.Contains(note, `["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]`) || !strings.Contains(note, "at most 14 rows") {
		t.Errorf("the note of schedule.windows: %q", note)
	}
	for _, key := range []string{"schedule.days", "schedule.start", "schedule.stop_after"} {
		if !strings.HasSuffix(notes[key], "; not used while schedule.windows has rows") {
			t.Errorf("the note of %s: %q", key, notes[key])
		}
	}
	if got := asJSON(t, sent.Current["schedule.windows"]); got != `["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]` {
		t.Errorf("current rows = %s", got)
	}
}

// TestSettingsAssistWindowsLocked: while a variable sets the hours of Simple,
// the rows are read-only for the assistant too.
func TestSettingsAssistWindowsLocked(t *testing.T) {
	t.Setenv("NIGHTAGENT_SCHEDULE_START", "20:00")
	stand := assistAnswers(t, map[string]any{"changes": []any{assistProposes("schedule.windows", ownersHours), assistProposes("schedule.stop_after", "06:00")}})
	_, reply := assistCall(t, assistEngine(t, stand.server.URL, nil), map[string]any{"request": "other hours at the weekend"})
	got, _ := reply.rejection("schedule.windows")
	if got.Kind != "refused" || got.Reason != "The environment variable NIGHTAGENT_SCHEDULE_START sets it, so it is read-only." {
		t.Errorf("rejection = %+v", got)
	}
	if len(reply.Changes) != 1 || reply.Changes[0].Key != "schedule.stop_after" {
		t.Errorf("changes = %+v", reply.Changes)
	}
	content := stand.calls()[0].Body["messages"].([]any)[1].(map[string]any)["content"].(string)
	var sent struct {
		Locked []string `json:"locked"`
	}
	must(t, json.Unmarshal([]byte(content), &sent))
	if asJSON(t, sent.Locked) != `["schedule.start","schedule.windows"]` || strings.Contains(content, `"key":"schedule.windows"`) {
		t.Errorf("locked = %v", sent.Locked)
	}
}

// TestSettingsAssistWindowsUnused: while rows are the working hours, a
// proposal for a setting of Simple would change nothing that anybody sees. It
// is refused with the way out, wherever it stands in the answer. Together
// with a proposal of no rows it stands.
func TestSettingsAssistWindowsUnused(t *testing.T) {
	const why = "The rows of schedule.windows are the working hours, so this setting is not in use. Change the rows, or propose schedule.windows as [] to use it again."
	for name, test := range map[string]struct {
		saved            []string
		changes          []any
		unused, proposed string
	}{
		"rows are saved":             {ownersHours, []any{assistProposes("schedule.start", "20:00"), assistProposes("budget.max_retries", 5)}, "schedule.start", "budget.max_retries"},
		"rows come after it":         {nil, []any{assistProposes("schedule.stop_after", "06:00"), assistProposes("schedule.windows", ownersHours)}, "schedule.stop_after", "schedule.windows"},
		"rows come before it":        {nil, []any{assistProposes("schedule.windows", ownersHours), assistProposes("schedule.days", []string{"Monday"})}, "schedule.days", "schedule.windows"},
		"no rows come after it":      {ownersHours, []any{assistProposes("schedule.start", "22:00"), assistProposes("schedule.windows", []string{})}, "", "schedule.start"},
		"Simple counts and is saved": {nil, []any{assistProposes("schedule.start", "22:00")}, "", "schedule.start"},
	} {
		t.Run(name, func(t *testing.T) {
			stand := assistAnswers(t, map[string]any{"changes": test.changes})
			e := assistEngine(t, stand.server.URL, func(c config) { c["schedule"]["windows"] = test.saved })
			_, reply := assistCall(t, e, map[string]any{"request": "other hours"})
			if _, proposed := reply.change(test.proposed); !proposed || len(reply.Changes)+len(reply.Rejected) != len(test.changes) {
				t.Errorf("answer %+v, want %s proposed", reply, test.proposed)
			}
			if test.unused == "" {
				if len(reply.Rejected) != 0 {
					t.Errorf("rejected %+v", reply.Rejected)
				}
				return
			}
			if got, _ := reply.rejection(test.unused); got.Kind != "refused" || got.Reason != why {
				t.Errorf("rejection of %s = %+v", test.unused, got)
			}
		})
	}
}
