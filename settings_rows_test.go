package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// windowsFile is a settings file whose rows are written as a person writes them.
const windowsFile = "schedule:\n  timezone: UTC\n  windows:\n    - sunday-thursday 18:30–7:30\n    - Fri, Sat 00:00 - 23:00\n"

func loadWindows(t *testing.T, text string) *settings {
	t.Helper()
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, text)
	s, err := loadSettings(file)
	must(t, err)
	return s
}

// asJSON is a value as the API sends it, which tells an empty list from none.
func asJSON(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	must(t, err)
	return string(b)
}

// TestSettingsWindowsLoad: rows are read kindly and used in their exact form,
// while the file and what is stored keep what was written. Without a row the
// hours in force are the one row that Simple says.
func TestSettingsWindowsLoad(t *testing.T) {
	t.Run("rows", func(t *testing.T) {
		s := loadWindows(t, windowsFile)
		if got := s.list("schedule", "windows"); !slices.Equal(got, ownersHours) || !slices.Equal(s.windowTexts(), ownersHours) || !s.advanced() || s.firstStart() != "18:30" {
			t.Errorf("rows %q, in force %q, advanced %v, first start %s", got, s.windowTexts(), s.advanced(), s.firstStart())
		}
		written := []string{"sunday-thursday 18:30–7:30", "Fri, Sat 00:00 - 23:00"}
		if got := s.stored["schedule"]["windows"].([]string); !slices.Equal(got, written) || string(mustRead(t, s.file)) != windowsFile {
			t.Errorf("stored %q, want what was written", got)
		}
		if len(s.list("schedule", "days")) != 5 || s.str("schedule", "start") != "17:00" || s.str("schedule", "stop_after") != "07:30" {
			t.Errorf("Simple was not kept: %v", s.values["schedule"])
		}
	})
	for name, test := range map[string]struct{ file, inForce, firstStart string }{
		"a file without the key":  {"schedule:\n  timezone: UTC\n", `["Sun-Thu 17:00-07:30"]`, "17:00"},
		"an empty list":           {"schedule:\n  windows: []\n  days: [Friday, Saturday]\n", `["Fri-Sat 17:00-07:30"]`, "17:00"},
		"a key without a value":   {"schedule:\n  windows:\n  days: [Monday, Wednesday]\n  start: '09:00'\n", `["Mon,Wed 09:00-07:30"]`, "09:00"},
		"Simple without a stop":   {"schedule:\n  days: [Friday]\n  start: '09:00'\n  stop_after: ''\n", `["Fri 09:00-09:00"]`, "09:00"},
		"Simple without a day":    {"schedule:\n  days: []\n  start: '09:00'\n", `[]`, "09:00"},
		"an empty file":           {"", `["Sun-Thu 17:00-07:30"]`, "17:00"},
		"Simple on every weekday": {"schedule:\n  days: [Sunday, Monday, Tuesday, Wednesday, Thursday, Friday, Saturday]\n", `["Every day 17:00-07:30"]`, "17:00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := loadWindows(t, test.file)
			if got := asJSON(t, s.values["schedule"]["windows"]); got != "[]" || s.advanced() {
				t.Errorf("schedule.windows = %s, advanced %v, want an empty list", got, s.advanced())
			}
			if got := asJSON(t, s.windowTexts()); got != test.inForce || s.firstStart() != test.firstStart {
				t.Errorf("in force %s from %s, want %s from %s", got, s.firstStart(), test.inForce, test.firstStart)
			}
		})
	}
}

// TestSettingsWindowsErrors: a wrong row is named by its number, and the keys
// of Simple are still checked while rows count.
func TestSettingsWindowsErrors(t *testing.T) {
	many := func(n int) []string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = fmt.Sprintf("Mon %02d:00-%02d:30", i, i)
		}
		return rows
	}
	for name, test := range map[string]struct {
		rows []string
		want string
	}{
		"no day":         {[]string{"Sun-Thu 18:30-07:30", " 18:30-07:30"}, "schedule.windows: row 2: pick at least one day"},
		"not a day":      {[]string{"Sunn 01:00-02:00"}, `schedule.windows: row 1: "Sunn" is not a day such as Sun`},
		"not a time":     {[]string{"Mon 01:00-02:00", "Tue 01:00-02:00", "Wed 25:00-07:30"}, `schedule.windows: row 3: "25:00" is not a time such as 07:30`},
		"no hours":       {[]string{"Mon"}, `schedule.windows: row 1: write it as days and hours, such as "Sun-Thu 18:30-07:30"`},
		"no start":       {[]string{"Mon -07:30"}, "schedule.windows: row 1: pick a start time"},
		"no stop":        {[]string{"Mon 01:00-02:00", "Mon 07:30-"}, "schedule.windows: row 2: pick a stop time"},
		"an empty row":   {[]string{""}, `schedule.windows: row 1: write it as days and hours, such as "Sun-Thu 18:30-07:30"`},
		"fifteen rows":   {many(15), "schedule.windows: at most 14 rows"},
		"fourteen rows":  {many(14), ""},
		"the same twice": {[]string{"Mon 01:00-02:00", "Mon 01:00-02:00"}, ""},
	} {
		c := defaults()
		c["schedule"]["windows"] = test.rows
		s, err := effective("nightagent.yaml", c)
		if test.want == "" && (err != nil || len(s.rows()) != len(test.rows)) || test.want != "" && (err == nil || err.Error() != test.want) {
			t.Errorf("%s: error %v, want %q", name, err, test.want)
		}
	}
	c := defaults()
	c["schedule"]["windows"], c["schedule"]["start"] = ownersHours, ""
	if _, err := effective("nightagent.yaml", c); err == nil || err.Error() != "schedule.start is required" {
		t.Errorf("Simple is not checked while rows count: %v", err)
	}
}

// TestSettingsWindowsNotText: a row that is not text is refused with its
// number, in the file and in the environment, and is never read as no row:
// then Simple would count without a word.
func TestSettingsWindowsNotText(t *testing.T) {
	for name, test := range map[string]struct {
		rows string
		row  int
	}{
		"nothing":               {"[null]", 1},
		"nothing after a row":   {"[Mon 09:00-17:00, ~]", 2},
		"a number":              {"[5]", 1},
		"a list":                {"[Mon 09:00-17:00, [Tue 09:00-17:00]]", 2},
		"a map":                 {"[{days: Mon, start: '09:00'}]", 1},
		"true after two rows":   {"[Mon 09:00-17:00, Tue 09:00-17:00, true]", 3},
		"nothing, as the lines": {"\n    -\n", 1},
	} {
		t.Run(name, func(t *testing.T) {
			want := fmt.Sprintf(`row %d: write it as days and hours, such as "Sun-Thu 18:30-07:30"`, test.row)
			file := filepath.Join(t.TempDir(), "nightagent.yaml")
			write(t, file, "schedule:\n  windows: "+test.rows+"\n")
			if _, err := loadSettings(file); err == nil || err.Error() != "schedule.windows: "+want {
				t.Errorf("the file: %v, want schedule.windows: %s", err, want)
			}
			write(t, file, windowsFile)
			t.Setenv("NIGHTAGENT_SCHEDULE_WINDOWS", strings.TrimSpace(test.rows))
			if _, err := loadSettings(file); err == nil || err.Error() != "NIGHTAGENT_SCHEDULE_WINDOWS: "+want {
				t.Errorf("the environment: %v, want NIGHTAGENT_SCHEDULE_WINDOWS: %s", err, want)
			}
		})
	}
}

// TestSettingsWindowsEnvironment: a variable that sets the hours of Simple
// goes before the rows of the file and locks them; the variable of the rows
// goes before everything.
func TestSettingsWindowsEnvironment(t *testing.T) {
	for name, test := range map[string]struct {
		set             map[string]string
		lockedBy        string
		rows, inForce   []string
		simpleIsInForce bool
	}{
		"nothing set":          {nil, "", ownersHours, ownersHours, false},
		"the start":            {map[string]string{"NIGHTAGENT_SCHEDULE_START": "20:00"}, "NIGHTAGENT_SCHEDULE_START", []string{}, []string{"Sun-Thu 20:00-07:30"}, true},
		"the stop":             {map[string]string{"NIGHTAGENT_SCHEDULE_STOP_AFTER": "06:00"}, "NIGHTAGENT_SCHEDULE_STOP_AFTER", []string{}, []string{"Sun-Thu 17:00-06:00"}, true},
		"the days and a stop":  {map[string]string{"NIGHTAGENT_SCHEDULE_STOP_AFTER": "06:00", "NIGHTAGENT_SCHEDULE_DAYS": "[Monday]"}, "NIGHTAGENT_SCHEDULE_DAYS", []string{}, []string{"Mon 17:00-06:00"}, true},
		"the start and a stop": {map[string]string{"NIGHTAGENT_SCHEDULE_STOP_AFTER": "06:00", "NIGHTAGENT_SCHEDULE_START": "20:00"}, "NIGHTAGENT_SCHEDULE_START", []string{}, []string{"Sun-Thu 20:00-06:00"}, true},
		"the rows": {map[string]string{"NIGHTAGENT_SCHEDULE_WINDOWS": "[monday-friday 9:00-17:00, Sat 10:00–12:00]"}, "NIGHTAGENT_SCHEDULE_WINDOWS",
			[]string{"Mon-Fri 09:00-17:00", "Sat 10:00-12:00"}, []string{"Mon-Fri 09:00-17:00", "Sat 10:00-12:00"}, false},
		"the rows and the start": {map[string]string{"NIGHTAGENT_SCHEDULE_WINDOWS": "[Sat 10:00-12:00]", "NIGHTAGENT_SCHEDULE_START": "20:00"}, "NIGHTAGENT_SCHEDULE_WINDOWS",
			[]string{"Sat 10:00-12:00"}, []string{"Sat 10:00-12:00"}, false},
		"no rows and the start": {map[string]string{"NIGHTAGENT_SCHEDULE_WINDOWS": "[]", "NIGHTAGENT_SCHEDULE_START": "20:00"}, "NIGHTAGENT_SCHEDULE_WINDOWS",
			[]string{}, []string{"Sun-Thu 20:00-07:30"}, true},
	} {
		t.Run(name, func(t *testing.T) {
			for variable, value := range test.set {
				t.Setenv(variable, value)
			}
			s := loadWindows(t, windowsFile)
			if s.env["schedule.windows"] != test.lockedBy {
				t.Errorf("locked by %q, want %q", s.env["schedule.windows"], test.lockedBy)
			}
			if got := asJSON(t, s.values["schedule"]["windows"]); got != asJSON(t, test.rows) || s.advanced() == test.simpleIsInForce {
				t.Errorf("schedule.windows = %s, advanced %v, want %q", got, s.advanced(), test.rows)
			}
			if got := s.windowTexts(); !slices.Equal(got, test.inForce) {
				t.Errorf("in force %q, want %q", got, test.inForce)
			}
			if got := s.stored["schedule"]["windows"].([]string); len(got) != 2 || got[0] != "sunday-thursday 18:30–7:30" {
				t.Errorf("stored %q, want the rows of the file", got)
			}
		})
	}
	t.Setenv("NIGHTAGENT_SCHEDULE_WINDOWS", "[Sunn 10:00-12:00]")
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	write(t, file, windowsFile)
	if _, err := loadSettings(file); err == nil || !strings.HasPrefix(err.Error(), "schedule.windows: row 1: ") {
		t.Errorf("a wrong row of the environment: %v", err)
	}
}

// TestSettingsWindowsFile: the file gets the key only while there are rows, so
// that the release before can still read a file without them, and the writer
// leaves the settings it was given as they were.
func TestSettingsWindowsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "nightagent.yaml")
	stored := defaults()
	must(t, writeSettingsFile(file, stored, nil))
	if text := string(mustRead(t, file)); strings.Contains(text, "windows") || !strings.Contains(text, "stop_after") {
		t.Errorf("a file without rows:\n%s", text)
	}
	if rows, has := stored["schedule"]["windows"].([]string); !has || rows == nil {
		t.Errorf("the writer changed the settings it was given: %v", stored["schedule"])
	}
	stored["schedule"]["windows"] = ownersHours
	must(t, writeSettingsFile(file, stored, nil))
	if text := string(mustRead(t, file)); !strings.Contains(text, "windows:\n") || !strings.Contains(text, "- Sun-Thu 18:30-07:30\n") || !strings.Contains(text, "- Fri-Sat 00:00-23:00\n") {
		t.Errorf("a file with rows:\n%s", text)
	}
	s, err := loadSettings(file)
	must(t, err)
	if !slices.Equal(s.list("schedule", "windows"), ownersHours) {
		t.Errorf("read back %q", s.list("schedule", "windows"))
	}
}
