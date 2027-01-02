package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// settingsWindows are schedule.windows and the variable that holds them, as
// GET /api/settings says them.
func settingsWindows(t *testing.T, e *engine) (rows, lockedBy string) {
	t.Helper()
	answer := queueWant(t, queueCall(t, e, http.MethodGet, "/api/settings", ""), http.StatusOK, "")
	schedule := answer["values"].(map[string]any)["schedule"].(map[string]any)
	variable, _ := answer["environment"].(map[string]any)["schedule.windows"].(string)
	return asJSON(t, schedule["windows"]), variable
}

// TestSettingsWindowsSave: the API takes rows however they are written, shows
// and saves them in their exact form, and writes the key only while there are rows.
func TestSettingsWindowsSave(t *testing.T) {
	e := modelsAPIEngine(t, "schedule:\n  days: [Friday]\n")
	if rows, variable := settingsWindows(t, e); rows != "[]" || variable != "" {
		t.Fatalf("before any row: %s, set by %q", rows, variable)
	}
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"budget":{"max_retries":4}}`), http.StatusOK, "")
	if text := string(mustRead(t, e.s.file)); strings.Contains(text, "windows") {
		t.Fatalf("a save without rows wrote the key:\n%s", text)
	}
	saved := queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"schedule":{"windows":["sunday-thursday 18:30–7:30","Fri, Sat 00:00-23:00"]}}`), http.StatusOK, "")
	const exact = `["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]`
	if got := asJSON(t, saved["values"].(map[string]any)["schedule"].(map[string]any)["windows"]); got != exact {
		t.Errorf("the save answered %s, want %s", got, exact)
	}
	if rows, _ := settingsWindows(t, e); rows != exact || !e.s.advanced() || asJSON(t, e.s.windowTexts()) != exact {
		t.Errorf("after the save: %s, in force %q", rows, e.s.windowTexts())
	}
	if text := string(mustRead(t, e.s.file)); !strings.Contains(text, "- Sun-Thu 18:30-07:30\n") || !strings.Contains(text, "- Fri-Sat 00:00-23:00\n") || !strings.Contains(text, "- Friday\n") {
		t.Errorf("the file must hold the exact rows and keep Simple:\n%s", text)
	}
	before := string(mustRead(t, e.s.file))
	for body, want := range map[string]string{
		`{"schedule":{"windows":["Sun-Thu 18:30-07:30"," 18:30-07:30"]}}`: "schedule.windows: row 2: pick at least one day",
		`{"schedule":{"windows":["Mon 25:00-07:30"]}}`:                    `schedule.windows: row 1: "25:00" is not a time such as 07:30`,
		`{"schedule":{"windows":"Mon 01:00-02:00"}}`:                      "",
		`{"schedule":{"windows":[null]}}`:                                 `schedule.windows: row 1: write it as days and hours, such as "Sun-Thu 18:30-07:30"`,
		`{"schedule":{"windows":["Mon 01:00-02:00",5]}}`:                  `schedule.windows: row 2: write it as days and hours, such as "Sun-Thu 18:30-07:30"`,
	} {
		response := queueCall(t, e, http.MethodPut, "/api/settings", body)
		var answer map[string]string
		must(t, json.Unmarshal(response.Body.Bytes(), &answer))
		if response.Code != http.StatusBadRequest || len(answer) != 1 || want != "" && answer["error"] != want || !strings.HasPrefix(answer["error"], "schedule.windows: ") {
			t.Errorf("%s answered %d %s, want 400 with %q", body, response.Code, response.Body, want)
		}
	}
	if rows, _ := settingsWindows(t, e); rows != exact || string(mustRead(t, e.s.file)) != before {
		t.Errorf("a refused save changed the rows: %s", rows)
	}
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"schedule":{"windows":[]}}`), http.StatusOK, "")
	if rows, _ := settingsWindows(t, e); rows != "[]" || e.s.advanced() || asJSON(t, e.s.windowTexts()) != `["Fri 17:00-07:30"]` {
		t.Errorf("back in Simple: %s, in force %q", rows, e.s.windowTexts())
	}
	if text := string(mustRead(t, e.s.file)); strings.Contains(text, "windows") {
		t.Errorf("a save that removed the rows left the key:\n%s", text)
	}
}

// TestSettingsWindowsSaveLocked: while a variable sets the hours of Simple,
// the rows of the file are not shown, and Save neither uses nor removes them.
func TestSettingsWindowsSaveLocked(t *testing.T) {
	t.Setenv("NIGHTAGENT_SCHEDULE_START", "20:00")
	e := modelsAPIEngine(t, windowsFile)
	if rows, variable := settingsWindows(t, e); rows != "[]" || variable != "NIGHTAGENT_SCHEDULE_START" {
		t.Fatalf("%s, set by %q", rows, variable)
	}
	for _, body := range []string{`{"schedule":{"windows":[]},"budget":{"max_retries":4}}`, `{"schedule":{"windows":["Mon 01:00-02:00"]}}`} {
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", body), http.StatusOK, "")
		if rows, _ := settingsWindows(t, e); rows != "[]" || e.s.advanced() {
			t.Errorf("%s: schedule.windows = %s", body, rows)
		}
		if text := string(mustRead(t, e.s.file)); !strings.Contains(text, "- sunday-thursday 18:30–7:30\n") || strings.Contains(text, "Mon 01:00") {
			t.Errorf("%s: the rows of the file must stay as they were written:\n%s", body, text)
		}
	}
	if e.s.integer("budget", "max_retries") != 4 {
		t.Error("the setting beside the locked one was not saved")
	}
}

// TestSettingsWindowsQueueWaiting: only Simple can have no working hours, so
// a save asks before the last hours go while prompts wait: also from rows to
// Simple without a weekday, and not while a weekday or a row stays.
func TestSettingsWindowsQueueWaiting(t *testing.T) {
	save := func(e *engine, body, tag string) (int, string) {
		response := send(e, http.MethodPut, "/api/settings", body, func(r *http.Request) { r.Header.Set("If-Match", tag) })
		var answer struct{ Code string }
		must(t, json.Unmarshal(response.Body.Bytes(), &answer))
		return response.Code, answer.Code
	}
	t.Run("from rows to Simple without a weekday", func(t *testing.T) {
		e := modelsAPIEngine(t, "schedule:\n  days: []\n  windows: [Fri 09:00-17:00]\n")
		tag := settingsTag(t, e)
		before := string(mustRead(t, e.s.file))
		uploadTwo(t, e)
		const body = `{"schedule":{"windows":[]}}`
		if status, code := save(e, body, tag); status != http.StatusConflict || code != "queue_waiting" {
			t.Fatalf("answered %d %s, want 409 queue_waiting", status, code)
		}
		if settingsTag(t, e) != tag || string(mustRead(t, e.s.file)) != before || !e.s.advanced() {
			t.Fatal("a refused save changed the settings")
		}
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", body), http.StatusOK, "")
		if e.s.advanced() || len(e.s.rows()) != 0 {
			t.Errorf("the answer to the question did not save: %q", e.s.windowTexts())
		}
	})
	for name, test := range map[string]struct{ file, body string }{
		"from rows to Simple with a weekday":    {"schedule:\n  days: [Friday]\n  windows: [Fri 09:00-17:00]\n", `{"schedule":{"windows":[]}}`},
		"from Simple to rows":                   {"schedule:\n  days: [Friday]\n", `{"schedule":{"windows":["Sat 09:00-17:00"]}}`},
		"the last weekday goes while rows stay": {"schedule:\n  days: [Friday]\n  windows: [Fri 09:00-17:00]\n", `{"schedule":{"days":[]}}`},
		"from no hours to rows":                 {"schedule:\n  days: []\n", `{"schedule":{"windows":["Sat 09:00-17:00"]}}`},
	} {
		t.Run(name, func(t *testing.T) {
			e := modelsAPIEngine(t, test.file)
			tag := settingsTag(t, e)
			uploadTwo(t, e)
			if status, code := save(e, test.body, tag); status != http.StatusOK {
				t.Errorf("answered %d %s, want 200", status, code)
			}
		})
	}
}

// TestStatusWindows: the status says the rows in force, the real close of the
// hours that are open, and the next opening.
func TestStatusWindows(t *testing.T) {
	simple := func(c config) {
		c["schedule"]["days"], c["schedule"]["start"] = []string{"Friday", "Saturday"}, "09:00"
	}
	for name, test := range map[string]struct {
		rows   []string
		simple func(config)
		now    string
		want   string
	}{
		"the owner's hours on Thursday night": {ownersHours, simple, "2026-12-24 20:00:00",
			`{"open":true,"closes":"2026-12-25T21:00:00Z","opens":"2026-12-24T22:00:00Z","windows":["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]}`},
		"the owner's hours on Saturday night": {ownersHours, simple, "2026-12-26 23:30:00",
			`{"open":false,"opens":"2026-12-27T16:30:00Z","windows":["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]}`},
		"the whole week": {[]string{"every day 9:00-9:00"}, simple, "2026-12-24 20:00:00",
			`{"open":true,"opens":"2026-12-25T07:00:00Z","windows":["Every day 09:00-09:00"]}`},
		"Simple is one row": {nil, simple, "2026-12-25 10:00:00",
			`{"open":true,"closes":"2026-12-27T07:00:00Z","opens":"2026-12-26T07:00:00Z","windows":["Fri-Sat 09:00-09:00"]}`},
		"Simple without a weekday": {nil, nil, "2026-12-25 10:00:00", `{"open":false}`},
	} {
		s := windowSettings(t, "Asia/Jerusalem", test.rows, test.simple)
		if got := asJSON(t, hoursView(s, hoursMoment(t, s, test.now))); got != test.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, test.want)
		}
	}
	t.Run("the status page", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, func(c config) {
			c["schedule"]["windows"] = []string{"sunday-thursday 18:30–7:30", "Fri-Sat 00:00-23:00"}
		}))
		status := readStatus(t, e)
		hours, schedule, nightly := status["hours"].(map[string]any), status["schedule"].(map[string]any), status["nightly"].(map[string]any)
		const exact = `["Sun-Thu 18:30-07:30","Fri-Sat 00:00-23:00"]`
		if asJSON(t, hours["windows"]) != exact || asJSON(t, schedule["windows"]) != exact || nightly["ok"] != true || status["next"] == nil || hours["opens"] == nil {
			t.Errorf("hours %v, schedule %v, nightly %v, next %v", hours, schedule, nightly, status["next"])
		}
		if asJSON(t, schedule["days"]) != "[]" {
			t.Errorf("Simple was not kept beside the rows: %v", schedule)
		}
	})
	t.Run("the status page without hours", func(t *testing.T) {
		status := readStatus(t, idleEngine(t, quietSettings(t, nil)))
		hours, schedule, nightly := status["hours"].(map[string]any), status["schedule"].(map[string]any), status["nightly"].(map[string]any)
		if _, has := hours["windows"]; has || asJSON(t, schedule["windows"]) != "[]" || nightly["code"] != "no_days" {
			t.Errorf("hours %v, schedule %v, nightly %v", hours, schedule, nightly)
		}
	})
}
