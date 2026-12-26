package main

import "testing"

// TestRunStopWindows: the stop time of a new run. A run of the chain and Run
// now inside the hours stop when the hours really close. A recurring run and
// Run now outside them stop with Simple at the next schedule.stop_after by the
// clock, as before the rows, and with rows when the hours close that are open
// or come next. Times are local to Asia/Jerusalem; "" is no stop time.
func TestRunStopWindows(t *testing.T) {
	simple := func(c config) {
		c["schedule"]["days"] = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday"}
		c["schedule"]["start"], c["schedule"]["stop_after"] = "17:00", "07:30"
	}
	oneDay := func(c config) { c["schedule"]["days"], c["schedule"]["start"] = []string{"Friday"}, "09:00" }
	allDays := func(c config) { c["schedule"]["days"], c["schedule"]["start"] = everyDay, "09:00" }
	wholeWeek := []string{"Every day 09:00-09:00"}
	for name, test := range map[string]struct {
		rows      []string
		simple    func(config)
		trigger   string
		recurring bool
		now, stop string
	}{
		// 2026-12-20 is a Sunday, 24 a Thursday, 25 a Friday and 26 a Saturday.
		"rows: the chain on Thursday night":           {ownersHours, simple, "schedule", false, "2026-12-24 20:00:00", "2026-12-25 23:00:00"},
		"rows: Run now inside the hours":              {ownersHours, simple, "manual", false, "2026-12-24 20:00:00", "2026-12-25 23:00:00"},
		"rows: Run now on Saturday night":             {ownersHours, simple, "manual", false, "2026-12-26 23:30:00", "2026-12-28 07:30:00"},
		"rows: a recurring run inside the hours":      {ownersHours, simple, "recurring", true, "2026-12-24 20:00:00", "2026-12-25 23:00:00"},
		"rows: a recurring run outside the hours":     {ownersHours, simple, "recurring", true, "2026-12-21 12:00:00", "2026-12-22 07:30:00"},
		"rows: a recurring run as the hours close":    {ownersHours, simple, "recurring", true, "2026-12-25 23:00:00", "2026-12-26 23:00:00"},
		"rows: the whole week, the chain":             {wholeWeek, simple, "schedule", false, "2026-12-24 20:00:00", ""},
		"rows: the whole week, Run now":               {wholeWeek, simple, "manual", false, "2026-12-24 08:00:00", ""},
		"rows: the whole week, a recurring run":       {wholeWeek, simple, "recurring", true, "2026-12-24 20:00:00", ""},
		"rows: a run started directly":                {ownersHours, simple, "immediate", false, "2026-12-24 20:00:00", ""},
		"Simple: the chain at night":                  {nil, simple, "schedule", false, "2026-12-24 23:00:00", "2026-12-25 07:30:00"},
		"Simple: Run now outside the hours":           {nil, simple, "manual", false, "2026-12-25 12:00:00", "2026-12-26 07:30:00"},
		"Simple: Run now as the hours close":          {nil, simple, "manual", false, "2026-12-25 07:30:00", "2026-12-26 07:30:00"},
		"Simple: Run now in the minute they closed":   {nil, simple, "manual", false, "2026-12-25 07:30:20", "2026-12-26 07:30:00"},
		"Simple: a recurring run inside the hours":    {nil, simple, "recurring", true, "2026-12-24 23:00:00", "2026-12-25 07:30:00"},
		"Simple: a recurring run outside the hours":   {nil, simple, "recurring", true, "2026-12-25 12:00:00", "2026-12-26 07:30:00"},
		"Simple: a recurring run in the stop minute":  {nil, simple, "recurring", true, "2026-12-25 07:30:20", "2026-12-25 07:30:00"},
		"Simple: 24 hours on one day, the chain":      {nil, oneDay, "schedule", false, "2026-12-25 10:00:00", "2026-12-26 09:00:00"},
		"Simple: 24 hours on one day, a recurring":    {nil, oneDay, "recurring", true, "2026-12-25 10:00:00", ""},
		"Simple: 24 hours on every day, the chain":    {nil, allDays, "schedule", false, "2026-12-25 10:00:00", ""},
		"Simple: no weekday and no stop, Run now":     {nil, nil, "manual", false, "2026-12-25 10:00:00", ""},
		"Simple: a run started directly has no stop":  {nil, simple, "rerun", false, "2026-12-24 23:00:00", ""},
		"Simple under rows is not used, only kept on": {[]string{"Mon 10:00-11:00"}, simple, "manual", false, "2026-12-24 23:00:00", "2026-12-28 11:00:00"},
	} {
		t.Run(name, func(t *testing.T) {
			s := windowSettings(t, "Asia/Jerusalem", test.rows, func(c config) {
				c["budget"]["cutoff"] = "06:00"
				if test.simple != nil {
					test.simple(c)
				}
			})
			now := hoursMoment(t, s, test.now)
			stop, cutoff := (&engine{s: s}).runDeadlines(now, test.trigger, test.recurring)
			if !stop.Equal(hoursMoment(t, s, test.stop)) {
				t.Errorf("stops %s, want %q", stop.In(s.zone).Format(hoursLayout), test.stop)
			}
			if wanted := s.deadline(now, "06:00"); startedDirectly(test.trigger) != cutoff.IsZero() || !cutoff.IsZero() && !cutoff.Equal(wanted) {
				t.Errorf("cutoff %s, want the next 06:00 for every run that is not started directly", cutoff)
			}
		})
	}
}

// TestRunStopWindowsPreview: the dates of a recurring prompt warn in the
// minute its run would stop: with Simple at schedule.stop_after, as before the
// rows. With rows the run of the closing minute itself gets the next hours,
// so the warning is for the seconds before, in which a little work can start.
func TestRunStopWindowsPreview(t *testing.T) {
	const simple = "This is the minute schedule.stop_after closes the window, so the run would not start any work."
	const rows = "The working hours close less than a minute after this, so the run would start hardly any work."
	for name, test := range map[string]struct {
		rows      []string
		at, warns string
	}{
		"Simple, the stop minute":        {nil, "2026-12-25 07:30:00", simple},
		"Simple, an hour before":         {nil, "2026-12-25 06:30:00", ""},
		"rows, the last minute":          {ownersHours, "2026-12-25 22:59:30", rows},
		"rows, the minute after":         {ownersHours, "2026-12-25 23:00:00", ""},
		"rows, Simple's stop means none": {ownersHours, "2026-12-25 07:30:00", ""},
	} {
		s := windowSettings(t, "Asia/Jerusalem", test.rows, func(c config) {
			c["recurring"]["enabled"] = true
			c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"] = everyDay, "17:00", "07:30"
		})
		warnings := previewWarnings(s, "daily", nil, []previewDate{{At: hoursMoment(t, s, test.at)}})
		switch {
		case test.warns == "" && len(warnings) == 0:
		case len(warnings) == 1 && warnings[0] == previewWarning{Code: "window_closing", Message: test.warns, Index: 1}:
		default:
			t.Errorf("%s: warnings %+v, want %q", name, warnings, test.warns)
		}
	}
}
