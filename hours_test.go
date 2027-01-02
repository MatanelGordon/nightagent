package main

import (
	"strings"
	"testing"
	"time"
)

// hoursSettings are settings with these working hours in this time zone.
func hoursSettings(t *testing.T, zone, start, stop string, days ...string) *settings {
	t.Helper()
	return testSettings(t, func(c config) {
		c["schedule"]["timezone"] = zone
		c["schedule"]["days"] = days
		c["schedule"]["start"] = start
		c["schedule"]["stop_after"] = stop
	})
}

const hoursLayout = "2006-01-02 15:04:05"

// hoursMoment is a local time in the zone of s, or zero for "". A local time
// that comes twice is given with its offset.
func hoursMoment(t *testing.T, s *settings, local string) time.Time {
	t.Helper()
	if local == "" {
		return time.Time{}
	}
	parsed, err := time.ParseInLocation(hoursLayout, local, s.zone)
	if strings.Contains(local, "T") {
		parsed, err = time.Parse(time.RFC3339, local)
	}
	must(t, err)
	return parsed
}

// TestWorkingHours: when the working hours hold a moment, when they close and
// when the next ones open. Times are local to the zone of each case; "" is none.
// With 01:30 twice in one night the first one counts, like the first valid
// minute after a gap.
func TestWorkingHours(t *testing.T) {
	const layout = hoursLayout
	weekdaysOnly := []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday"}
	for name, test := range map[string]struct {
		zone, start, stop string
		days              []string
		now               string
		open              bool
		closes, opens     string
	}{
		// 2026-12-26 is a Saturday.
		"the owner's night, one minute in":   {"Asia/Jerusalem", "00:00", "07:30", everyDay, "2026-12-26 00:01:00", true, "2026-12-26 07:30:00", "2026-12-27 00:00:00"},
		"the first second":                   {"Asia/Jerusalem", "00:00", "07:30", everyDay, "2026-12-26 00:00:00", true, "2026-12-26 07:30:00", "2026-12-27 00:00:00"},
		"the last minute":                    {"Asia/Jerusalem", "00:00", "07:30", everyDay, "2026-12-26 07:29:59", true, "2026-12-26 07:30:00", "2026-12-27 00:00:00"},
		"the minute they close":              {"Asia/Jerusalem", "00:00", "07:30", everyDay, "2026-12-26 07:30:00", false, "", "2026-12-27 00:00:00"},
		"over midnight, before it":           {"Asia/Jerusalem", "17:00", "07:30", weekdaysOnly, "2026-12-24 23:00:00", true, "2026-12-25 07:30:00", "2026-12-27 17:00:00"},
		"over midnight, after it":            {"Asia/Jerusalem", "17:00", "07:30", weekdaysOnly, "2026-12-25 03:00:00", true, "2026-12-25 07:30:00", "2026-12-27 17:00:00"},
		"the day of the start counts":        {"Asia/Jerusalem", "17:00", "07:30", weekdaysOnly, "2026-12-26 03:00:00", false, "", "2026-12-27 17:00:00"},
		"between two nights":                 {"Asia/Jerusalem", "17:00", "07:30", weekdaysOnly, "2026-12-23 12:00:00", false, "", "2026-12-23 17:00:00"},
		"all day":                            {"Asia/Jerusalem", "00:00", "23:59", everyDay, "2026-12-26 12:00:00", true, "2026-12-26 23:59:00", "2026-12-27 00:00:00"},
		"all day, the last minute":           {"Asia/Jerusalem", "00:00", "23:59", everyDay, "2026-12-26 23:58:59", true, "2026-12-26 23:59:00", "2026-12-27 00:00:00"},
		"all day, the minute that is closed": {"Asia/Jerusalem", "00:00", "23:59", everyDay, "2026-12-26 23:59:30", false, "", "2026-12-27 00:00:00"},
		"no stop time, every day":            {"Asia/Jerusalem", "09:00", "", everyDay, "2026-12-26 08:00:00", true, "", "2026-12-26 09:00:00"},
		"no stop time, one day":              {"Asia/Jerusalem", "09:00", "", []string{"Friday"}, "2026-12-26 08:59:59", true, "2026-12-26 09:00:00", "2027-01-01 09:00:00"},
		"no stop time, the day after":        {"Asia/Jerusalem", "09:00", "", []string{"Friday"}, "2026-12-26 09:00:00", false, "", "2027-01-01 09:00:00"},
		"stop equals start":                  {"Asia/Jerusalem", "09:00", "09:00", []string{"Friday"}, "2026-12-25 10:00:00", true, "2026-12-26 09:00:00", "2027-01-01 09:00:00"},
		"no weekday":                         {"Asia/Jerusalem", "00:00", "07:30", nil, "2026-12-26 00:01:00", false, "", ""},
		"a weekday that is switched off":     {"Asia/Jerusalem", "00:00", "07:30", []string{"Monday"}, "2026-12-26 00:01:00", false, "", "2026-12-28 00:00:00"},
		// On 2026-03-08 New York has no 02:30, and on 2026-11-01 it has 01:30 twice.
		"clocks forward, before the gap":          {"America/New_York", "02:30", "04:00", everyDay, "2026-03-08 01:59:59", false, "", "2026-03-08 03:00:00"},
		"clocks forward, after the gap":           {"America/New_York", "02:30", "04:00", everyDay, "2026-03-08 03:00:00", true, "2026-03-08 04:00:00", "2026-03-09 02:30:00"},
		"clocks forward, hours over the gap":      {"America/New_York", "01:00", "03:30", everyDay, "2026-03-08 01:30:00", true, "2026-03-08 03:30:00", "2026-03-09 01:00:00"},
		"clocks back, the first 01:30 opens":      {"America/New_York", "01:30", "03:00", everyDay, "2026-11-01T01:29:59-04:00", false, "", "2026-11-01T01:30:00-04:00"},
		"clocks back, over the repeated hour":     {"America/New_York", "01:30", "03:00", everyDay, "2026-11-01 02:30:00", true, "2026-11-01 03:00:00", "2026-11-02 01:30:00"},
		"clocks back, the first 01:30 closes":     {"America/New_York", "00:00", "01:30", everyDay, "2026-11-01 00:30:00", true, "2026-11-01T01:30:00-04:00", "2026-11-02 00:00:00"},
		"clocks back, closed in the second 01:15": {"America/New_York", "00:00", "01:30", everyDay, "2026-11-01T01:15:00-05:00", false, "", "2026-11-02 00:00:00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := hoursSettings(t, test.zone, test.start, test.stop, test.days...)
			at := func(local string) time.Time { return hoursMoment(t, s, local) }
			now := at(test.now)
			current, open := s.hoursAt(now)
			if open != test.open {
				t.Fatalf("open = %v, want %v (hours %v to %v)", open, test.open, current.open, current.close)
			}
			if closes := s.openUntil(now); !closes.Equal(at(test.closes)) {
				t.Errorf("closes %s, want %q", closes.In(s.zone).Format(layout), test.closes)
			}
			if opens := s.hoursAfter(now).open; !opens.Equal(at(test.opens)) {
				t.Errorf("opens %s, want %q", opens.In(s.zone).Format(layout), test.opens)
			}
			if next := s.next(now); !next.Equal(at(test.opens)) {
				t.Errorf("next = %s, want the next opening %q", next.In(s.zone).Format(layout), test.opens)
			}
		})
	}
}

// TestWorkingHoursBefore: the newest hours that are over, for a night that
// NightAgent did not run in.
func TestWorkingHoursBefore(t *testing.T) {
	s := hoursSettings(t, "Asia/Jerusalem", "17:00", "07:30", "Friday")
	lastWeek := friday(s, "17:00:00").AddDate(0, 0, -7)
	for name, test := range map[string]struct{ now, opened time.Time }{
		"before the hours of this week": {friday(s, "12:00:00"), lastWeek},
		"inside them":                   {friday(s, "18:00:00"), lastWeek},
		"the moment they closed":        {friday(s, "07:30:00").AddDate(0, 0, 1), friday(s, "17:00:00")},
	} {
		if got := s.hoursBefore(test.now); !got.open.Equal(test.opened) {
			t.Errorf("%s: opened %s, want %s", name, got.open, test.opened)
		}
	}
	if got := hoursSettings(t, "UTC", "17:00", "07:30").hoursBefore(time.Now()); !got.open.IsZero() {
		t.Errorf("without a weekday: %v", got)
	}
}
