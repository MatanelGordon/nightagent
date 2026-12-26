package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// windowSettings are settings with these rows of working hours in this time
// zone. Simple has no weekday, unless change gives it one.
func windowSettings(t *testing.T, zone string, rows []string, change func(config)) *settings {
	t.Helper()
	return testSettings(t, func(c config) {
		c["schedule"]["timezone"] = zone
		c["schedule"]["windows"] = rows
		if change != nil {
			change(c)
		}
	})
}

// ownersHours are the hours that the rows were made for.
var ownersHours = []string{"Sun-Thu 18:30-07:30", "Fri-Sat 00:00-23:00"}

// TestWindowText: every row of the file that the page tests read too is read,
// stored and refused as the file says, and Simple is the row that it says.
func TestWindowText(t *testing.T) {
	var file struct {
		Rows []struct {
			Text, Row, Start, Stop, Error string
			Days                          []string
		}
		Simple []struct {
			Days       []string
			Start, Row string
			StopAfter  string `json:"stop_after"`
		}
	}
	must(t, json.Unmarshal(mustRead(t, filepath.Join("testdata", "schedule-windows.json")), &file))
	if len(file.Rows) == 0 {
		t.Fatal("the file has no rows")
	}
	for _, row := range file.Rows {
		got, err := parseWindow(row.Text)
		if row.Error != "" {
			if err == nil || err.Error() != row.Error {
				t.Errorf("%q: error %v, want %q", row.Text, err, row.Error)
			}
			continue
		}
		var days []string
		for i, name := range weekdays {
			if got.days[i] {
				days = append(days, name)
			}
		}
		if err != nil || got.String() != row.Row || !slices.Equal(days, row.Days) || got.start != row.Start || got.stop != row.Stop {
			t.Errorf("%q: %q on %v from %s to %s (%v), want %q on %v from %s to %s", row.Text, got, days, got.start, got.stop, err, row.Row, row.Days, row.Start, row.Stop)
		}
		if again, err := parseWindow(got.String()); err != nil || again != got {
			t.Errorf("%q: its exact form %q reads as %q (%v)", row.Text, got, again, err)
		}
	}
	if len(file.Simple) == 0 {
		t.Fatal("the file has nothing of Simple")
	}
	for _, simple := range file.Simple {
		s := simpleSettings(t, "UTC", simple.Days, simple.Start, simple.StopAfter)
		if got := s.windowTexts(); !slices.Equal(got, []string{simple.Row}) {
			t.Errorf("Simple on %v from %q to %q is %q, want %q", simple.Days, simple.Start, simple.StopAfter, got, simple.Row)
		}
	}
}

// TestWorkingHoursWindows: with rows, when the working hours hold a moment,
// since which opening, when they really close and when the next row opens.
// Times are local to the zone of each case; "" is none.
func TestWorkingHoursWindows(t *testing.T) {
	const jerusalem, newYork = "Asia/Jerusalem", "America/New_York"
	touching := []string{"Mon 08:00-12:00", "Mon 12:00-18:00"}
	inside := []string{"Mon 00:00-23:00", "Mon 10:00-12:00"}
	twice := []string{"Mon 08:00-10:00", "Mon 14:00-16:00"}
	wholeWeek := []string{"Mon-Fri 06:00-18:00", "Mon-Fri 18:00-06:00", "Sat-Sun 06:00-06:00"}
	for name, test := range map[string]struct {
		zone                 string
		rows                 []string
		now                  string
		open                 bool
		since, closes, opens string
	}{
		// 2026-12-20 is a Sunday, 24 a Thursday, 25 a Friday and 26 a Saturday.
		"Thursday night runs into Friday":       {jerusalem, ownersHours, "2026-12-24 20:00:00", true, "2026-12-24 18:30:00", "2026-12-25 23:00:00", "2026-12-25 00:00:00"},
		"Friday opens while the night is open":  {jerusalem, ownersHours, "2026-12-25 00:00:00", true, "2026-12-25 00:00:00", "2026-12-25 23:00:00", "2026-12-26 00:00:00"},
		"Friday before the night's own stop":    {jerusalem, ownersHours, "2026-12-25 03:00:00", true, "2026-12-25 00:00:00", "2026-12-25 23:00:00", "2026-12-26 00:00:00"},
		"nothing closes at the night's stop":    {jerusalem, ownersHours, "2026-12-25 07:30:00", true, "2026-12-25 00:00:00", "2026-12-25 23:00:00", "2026-12-26 00:00:00"},
		"Friday closes":                         {jerusalem, ownersHours, "2026-12-25 23:00:00", false, "", "", "2026-12-26 00:00:00"},
		"Saturday inside":                       {jerusalem, ownersHours, "2026-12-26 12:00:00", true, "2026-12-26 00:00:00", "2026-12-26 23:00:00", "2026-12-27 18:30:00"},
		"Saturday night is closed":              {jerusalem, ownersHours, "2026-12-26 23:30:00", false, "", "", "2026-12-27 18:30:00"},
		"Monday morning belongs to Sunday":      {jerusalem, ownersHours, "2026-12-21 03:00:00", true, "2026-12-20 18:30:00", "2026-12-21 07:30:00", "2026-12-21 18:30:00"},
		"between two nights":                    {jerusalem, ownersHours, "2026-12-21 12:00:00", false, "", "", "2026-12-21 18:30:00"},
		"rows that touch, in the first":         {jerusalem, touching, "2026-12-21 09:00:00", true, "2026-12-21 08:00:00", "2026-12-21 18:00:00", "2026-12-21 12:00:00"},
		"rows that touch, the minute they do":   {jerusalem, touching, "2026-12-21 12:00:00", true, "2026-12-21 12:00:00", "2026-12-21 18:00:00", "2026-12-28 08:00:00"},
		"a row inside another":                  {jerusalem, inside, "2026-12-21 11:00:00", true, "2026-12-21 10:00:00", "2026-12-21 23:00:00", "2026-12-28 00:00:00"},
		"a row inside another, after it closed": {jerusalem, inside, "2026-12-21 13:00:00", true, "2026-12-21 10:00:00", "2026-12-21 23:00:00", "2026-12-28 00:00:00"},
		"one day twice, between":                {jerusalem, twice, "2026-12-21 11:00:00", false, "", "", "2026-12-21 14:00:00"},
		"one day twice, in the second":          {jerusalem, twice, "2026-12-21 15:00:00", true, "2026-12-21 14:00:00", "2026-12-21 16:00:00", "2026-12-28 08:00:00"},
		"every day, 24 hours":                   {jerusalem, []string{"Every day 00:00-00:00"}, "2026-12-23 15:00:00", true, "2026-12-23 00:00:00", "", "2026-12-24 00:00:00"},
		"the whole week by three rows":          {jerusalem, wholeWeek, "2026-12-23 15:00:00", true, "2026-12-23 06:00:00", "", "2026-12-23 18:00:00"},
		"the whole week, before the weekend":    {jerusalem, wholeWeek, "2026-12-26 05:00:00", true, "2026-12-25 18:00:00", "", "2026-12-26 06:00:00"},
		"Saturday closes on Sunday":             {jerusalem, []string{"Sat 22:00-06:00"}, "2026-12-27 03:00:00", true, "2026-12-26 22:00:00", "2026-12-27 06:00:00", "2027-01-02 22:00:00"},
		"a range over the end of the week":      {jerusalem, []string{"Fri-Mon 22:00-06:00"}, "2026-12-22 03:00:00", true, "2026-12-21 22:00:00", "2026-12-22 06:00:00", "2026-12-25 22:00:00"},
		"two days of 24 hours run on":           {jerusalem, []string{"Fri-Sat 09:00-09:00"}, "2026-12-25 10:00:00", true, "2026-12-25 09:00:00", "2026-12-27 09:00:00", "2026-12-26 09:00:00"},
		"one day of 24 hours":                   {jerusalem, []string{"Fri 09:00-09:00"}, "2026-12-26 08:59:59", true, "2026-12-25 09:00:00", "2026-12-26 09:00:00", "2027-01-01 09:00:00"},
		// On 2026-03-08 New York has no 02:30, and on 2026-11-01 it has 01:30 twice.
		"clocks forward, a shorter night":      {newYork, []string{"Sat 22:00-06:00"}, "2026-03-08 03:30:00", true, "2026-03-07 22:00:00", "2026-03-08 06:00:00", "2026-03-14 22:00:00"},
		"clocks forward, a start in the gap":   {newYork, []string{"Sun 02:30-04:00"}, "2026-03-08 01:59:00", false, "", "", "2026-03-08 03:00:00"},
		"clocks back, rows touch at the first": {newYork, []string{"Sat 22:00-01:30", "Sun 01:30-03:00"}, "2026-11-01T01:00:00-04:00", true, "2026-10-31 22:00:00", "2026-11-01 03:00:00", "2026-11-01T01:30:00-04:00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := windowSettings(t, test.zone, test.rows, nil)
			wantHours(t, s, test.now, test.open, test.since, test.closes, test.opens)
		})
	}
	t.Run("the rows count, not Simple", func(t *testing.T) {
		s := windowSettings(t, jerusalem, []string{"Mon 10:00-11:00"}, func(c config) {
			c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"] = everyDay, "00:00", "07:30"
		})
		wantHours(t, s, "2026-12-26 00:01:00", false, "", "", "2026-12-28 10:00:00")
	})
	t.Run("no row and no weekday", func(t *testing.T) {
		wantHours(t, windowSettings(t, jerusalem, nil, nil), "2026-12-26 12:00:00", false, "", "", "")
	})
}

// wantHours fails unless the working hours of s are so at now.
func wantHours(t *testing.T, s *settings, now string, open bool, since, closes, opens string) {
	t.Helper()
	at := func(local string) time.Time { return hoursMoment(t, s, local) }
	said := func(moment time.Time) string {
		if moment.IsZero() {
			return "never"
		}
		return moment.In(s.zone).Format(time.RFC3339)
	}
	current, isOpen := s.hoursAt(at(now))
	if isOpen != open {
		t.Fatalf("open = %v, want %v (hours %s to %s)", isOpen, open, said(current.open), said(current.close))
	}
	if !current.open.Equal(at(since)) {
		t.Errorf("open since %s, want %q", said(current.open), since)
	}
	if !current.close.Equal(at(closes)) {
		t.Errorf("closes %s, want %q", said(current.close), closes)
	}
	if until := s.openUntil(at(now)); !until.Equal(at(closes)) {
		t.Errorf("openUntil = %s, want %q", said(until), closes)
	}
	if next := s.hoursAfter(at(now)).open; !next.Equal(at(opens)) || !s.next(at(now)).Equal(next) {
		t.Errorf("opens %s, want %q", said(next), opens)
	}
}

// TestWorkingHoursWindowsBefore: the hours that are over are those of the row
// that opened last.
func TestWorkingHoursWindowsBefore(t *testing.T) {
	for name, test := range map[string]struct {
		rows                []string
		now, opened, closed string
	}{
		"Saturday night":         {ownersHours, "2026-12-26 23:30:00", "2026-12-26 00:00:00", "2026-12-26 23:00:00"},
		"inside the next hours":  {ownersHours, "2026-12-27 19:00:00", "2026-12-26 00:00:00", "2026-12-26 23:00:00"},
		"a row inside another":   {[]string{"Mon 00:00-23:00", "Mon 10:00-12:00"}, "2026-12-22 09:00:00", "2026-12-21 10:00:00", "2026-12-21 12:00:00"},
		"the row of a week back": {[]string{"Mon 10:00-11:00"}, "2026-12-28 09:00:00", "2026-12-21 10:00:00", "2026-12-21 11:00:00"},
	} {
		s := windowSettings(t, "Asia/Jerusalem", test.rows, nil)
		got := s.hoursBefore(hoursMoment(t, s, test.now))
		if !got.open.Equal(hoursMoment(t, s, test.opened)) || !got.close.Equal(hoursMoment(t, s, test.closed)) {
			t.Errorf("%s: %s to %s, want %s to %s", name, got.open, got.close, test.opened, test.closed)
		}
	}
}
