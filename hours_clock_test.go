package main

import (
	"slices"
	"testing"
)

// simpleSettings are settings of Simple in this time zone: these days, from
// start until stop.
func simpleSettings(t *testing.T, zone string, days []string, start, stop string) *settings {
	t.Helper()
	return windowSettings(t, zone, nil, func(c config) {
		c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"] = days, start, stop
	})
}

// TestWorkingHoursMidnightChange: where the clock changes at midnight, the
// days are still counted one by one. In Santiago Saturday 2026-09-05 ends at
// 24:00 and Sunday begins at 01:00, so Sunday has no 00:30.
func TestWorkingHoursMidnightChange(t *testing.T) {
	const santiago = "America/Santiago"
	sunday, saturday := []string{"Sunday"}, []string{"Saturday"}
	for name, test := range map[string]struct {
		days                 []string
		start, stop          string
		rows                 []string
		now                  string
		open                 bool
		since, closes, opens string
	}{
		"every day, two days before":     {everyDay, "09:00", "", nil, "2026-09-04 00:30:00", true, "2026-09-03 09:00:00", "", "2026-09-04 09:00:00"},
		"every day, the day before":      {everyDay, "09:00", "", nil, "2026-09-05 00:30:00", true, "2026-09-04 09:00:00", "", "2026-09-05 09:00:00"},
		"every day, after the change":    {everyDay, "09:00", "", nil, "2026-09-06 01:30:00", true, "2026-09-05 09:00:00", "", "2026-09-06 09:00:00"},
		"every day, on the short day":    {everyDay, "09:00", "", nil, "2026-09-06 12:00:00", true, "2026-09-06 09:00:00", "", "2026-09-07 09:00:00"},
		"every night, into the change":   {everyDay, "18:00", "07:30", nil, "2026-09-05 23:30:00", true, "2026-09-05 18:00:00", "2026-09-06 07:30:00", "2026-09-06 18:00:00"},
		"Sunday, found two days before":  {sunday, "09:00", "17:00", nil, "2026-09-04 00:30:00", false, "", "", "2026-09-06 09:00:00"},
		"Sunday, on the short day":       {sunday, "09:00", "17:00", nil, "2026-09-06 12:00:00", true, "2026-09-06 09:00:00", "2026-09-06 17:00:00", "2026-09-13 09:00:00"},
		"a start that the clock skips":   {sunday, "00:30", "02:00", nil, "2026-09-04 00:30:00", false, "", "", "2026-09-06 01:00:00"},
		"inside hours that began late":   {sunday, "00:30", "02:00", nil, "2026-09-06 01:30:00", true, "2026-09-06 01:00:00", "2026-09-06 02:00:00", "2026-09-13 00:30:00"},
		"a stop that the clock skips":    {saturday, "22:00", "00:30", nil, "2026-09-05 23:00:00", true, "2026-09-05 22:00:00", "2026-09-06 01:00:00", "2026-09-12 22:00:00"},
		"rows that touch at no midnight": {nil, "17:00", "", []string{"Sat 20:00-00:00", "Sun 00:00-06:00"}, "2026-09-05 21:00:00", true, "2026-09-05 20:00:00", "2026-09-06 06:00:00", "2026-09-06 01:00:00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := windowSettings(t, santiago, test.rows, func(c config) {
				c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"] = test.days, test.start, test.stop
			})
			wantHours(t, s, test.now, test.open, test.since, test.closes, test.opens)
		})
	}
	// A time of day that is over moves to the next date, also when that date
	// has no such time: 00:10 of the Sunday is its first minute, 01:00.
	s := simpleSettings(t, santiago, everyDay, "09:00", "")
	if got, want := s.deadline(hoursMoment(t, s, "2026-09-05 00:30:00"), "00:10"), hoursMoment(t, s, "2026-09-06 01:00:00"); !got.Equal(want) {
		t.Errorf("the next 00:10 after Saturday 00:30 is %s, want %s", got, want)
	}
	if got, want := wall(hoursMoment(t, s, "2026-09-06 15:00:00"), "09:00"), hoursMoment(t, s, "2026-09-06 09:00:00"); !got.Equal(want) {
		t.Errorf("09:00 of the short day is %s, want %s", got, want)
	}
}

// TestWorkingHoursSkippedRow: whether hours go past midnight is said by their
// two times, not by the moments. On 2026-03-08 New York has no 02:00 to 02:59,
// so hours that lie inside that hour do not open on that day.
func TestWorkingHoursSkippedRow(t *testing.T) {
	const newYork = "America/New_York"
	sunday := []string{"Sunday"}
	for name, test := range map[string]struct {
		rows                 []string
		start, stop          string
		now                  string
		open                 bool
		since, closes, opens string
	}{
		"a row inside the skipped hour":   {[]string{"Sun 02:10-02:40"}, "", "", "2026-03-08 03:00:00", false, "", "", "2026-03-15 02:10:00"},
		"it is no opening before either":  {[]string{"Sun 02:10-02:40"}, "", "", "2026-03-08 01:59:00", false, "", "", "2026-03-15 02:10:00"},
		"Simple inside the skipped hour":  {nil, "02:10", "02:40", "2026-03-08 03:00:00", false, "", "", "2026-03-15 02:10:00"},
		"hours that end in it are short":  {[]string{"Sun 01:30-02:30"}, "", "", "2026-03-08 01:45:00", true, "2026-03-08 01:30:00", "2026-03-08 03:00:00", "2026-03-15 01:30:00"},
		"24 hours from a skipped time":    {[]string{"Sun 02:30-02:30"}, "", "", "2026-03-08 12:00:00", true, "2026-03-08 03:00:00", "2026-03-09 02:30:00", "2026-03-15 02:30:00"},
		"past midnight between its times": {[]string{"Sun 02:40-02:10"}, "", "", "2026-03-08 12:00:00", true, "2026-03-08 03:00:00", "2026-03-09 02:10:00", "2026-03-15 02:40:00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := windowSettings(t, newYork, test.rows, func(c config) {
				if test.rows == nil {
					c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"] = sunday, test.start, test.stop
				}
			})
			wantHours(t, s, test.now, test.open, test.since, test.closes, test.opens)
		})
	}
}

// TestWorkingHoursNeverClose: the hours never close when the rows leave no
// minute of the week closed, as their times say it. A week in which the clock
// takes the only gap away is still followed by one that has it.
func TestWorkingHoursNeverClose(t *testing.T) {
	const newYork = "America/New_York"
	gapOnSunday := []string{"Mon-Sat 02:10-02:10", "Sun 02:40-02:10"}
	for name, test := range map[string]struct {
		rows                 []string
		now                  string
		since, closes, opens string
	}{
		"the clock takes the gap of one week": {gapOnSunday, "2026-03-02 12:00:00", "2026-03-02 02:10:00", "2026-03-15 02:10:00", "2026-03-03 02:10:00"},
		"a week with its gap":                 {gapOnSunday, "2026-03-16 12:00:00", "2026-03-16 02:10:00", "2026-03-22 02:10:00", "2026-03-17 02:10:00"},
		"no gap, over a skipped hour":         {[]string{"Every day 02:30-02:30"}, "2026-03-07 12:00:00", "2026-03-07 02:30:00", "", "2026-03-08 03:00:00"},
		"no gap, over a repeated hour":        {[]string{"Every day 01:30-01:30"}, "2026-10-31 12:00:00", "2026-10-31 01:30:00", "", "2026-11-01T01:30:00-04:00"},
	} {
		t.Run(name, func(t *testing.T) {
			wantHours(t, windowSettings(t, newYork, test.rows, nil), test.now, true, test.since, test.closes, test.opens)
		})
	}
	for name, test := range map[string]struct {
		rows []string
		want bool
	}{
		"the owner's hours":              {ownersHours, false},
		"every day, 24 hours":            {[]string{"Every day 09:00-09:00"}, true},
		"three rows":                     {[]string{"Mon-Fri 06:00-18:00", "Mon-Fri 18:00-06:00", "Sat-Sun 06:00-06:00"}, true},
		"days and nights":                {[]string{"Every day 22:00-06:00", "Every day 06:00-22:00"}, true},
		"one minute a day is closed":     {[]string{"Every day 00:00-23:59"}, false},
		"only Saturday has a night":      {[]string{"Every day 06:00-22:00", "Sat 22:00-06:00"}, false},
		"closed before the first row":    {[]string{"Sun 00:01-00:00", "Mon-Sat 00:00-00:00"}, false},
		"the last row reaches the first": {[]string{"Sun 00:01-00:01", "Mon-Fri 00:01-00:01", "Sat 00:00-00:01"}, false},
		"rows that overlap":              {[]string{"Sun-Wed 00:00-00:00", "Wed-Sat 12:00-13:00", "Thu-Sat 00:00-00:00"}, true},
		"no row":                         {nil, false},
	} {
		s := windowSettings(t, "UTC", test.rows, nil)
		if got := alwaysOpen(s.rows()); got != test.want {
			t.Errorf("%s: never closes = %v, want %v", name, got, test.want)
		}
		if slices.Equal(test.rows, ownersHours) || test.rows == nil {
			continue
		}
		if current, open := s.hoursAt(hoursMoment(t, s, "2026-12-23 15:00:00")); !open || current.close.IsZero() != test.want {
			t.Errorf("%s: on a Wednesday afternoon the hours are open %v and close %s", name, open, current.close)
		}
	}
}
