package main

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The rows of schedule.windows: different working hours on different days.
// While there is at least one row, the rows are the working hours, and
// schedule.days, schedule.start and schedule.stop_after are kept and not used.
// Without a row those three are the hours: Simple, which is one row.

const maxWindows = 14

// window is one row of working hours: on each of its days they open at start
// and close at the next stop, which is a day later when it is not after start.
type window struct {
	days        [7]bool // by time.Weekday
	start, stop string  // "15:04"
}

// windowShape parts a row into its days, its start and its stop.
var windowShape = regexp.MustCompile(`^(.*?)\s*([0-9:]*)\s*-\s*([0-9:]*)$`)

// errWindowShape is what a row that cannot be parted has to hear.
var errWindowShape = errors.New(`write it as days and hours, such as "Sun-Thu 18:30-07:30"`)

// parseWindow reads a row however a person writes it: full or short names of
// days in any case, "7:30", an en dash, and white space of any kind, which
// reads as one space, as on the page (hours-windows.ts): what unicode.IsSpace
// says and the byte order mark. The error says what to do, as the text after
// "schedule.windows: row N: ".
func parseWindow(text string) (window, error) {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' }), " ")
	parts := windowShape.FindStringSubmatch(strings.ReplaceAll(text, "–", "-"))
	if parts == nil {
		return window{}, errWindowShape
	}
	days, err := parseDays(parts[1])
	switch {
	case err != nil:
		return window{}, err
	case days == [7]bool{}:
		return window{}, errors.New("pick at least one day")
	case parts[2] == "":
		return window{}, errors.New("pick a start time")
	case parts[3] == "":
		return window{}, errors.New("pick a stop time")
	}
	start, startErr := parseClock(parts[2])
	stop, stopErr := parseClock(parts[3])
	if err := cmp.Or(startErr, stopErr); err != nil {
		return window{}, err
	}
	return window{days, start, stop}, nil
}

// parseClock reads "7:30" or "07:30" as "07:30".
func parseClock(text string) (string, error) {
	at, err := time.Parse("15:04", text)
	if err != nil {
		return "", fmt.Errorf("%q is not a time such as 07:30", text)
	}
	return at.Format("15:04"), nil
}

// parseDays reads the days of a row: "every day", or days and ranges of days
// with commas between. A range runs forward through the week, also over
// Saturday.
func parseDays(text string) (days [7]bool, err error) {
	if strings.EqualFold(strings.Join(strings.Fields(text), " "), "every day") {
		return [7]bool{true, true, true, true, true, true, true}, nil
	}
	for _, part := range strings.Split(text, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		from, to, ranged := strings.Cut(part, "-")
		if !ranged {
			to = from
		}
		var ends [2]int
		for i, name := range []string{strings.TrimSpace(from), strings.TrimSpace(to)} {
			// A day is at least three letters that begin its English name.
			ends[i] = slices.IndexFunc(weekdays, func(day string) bool {
				return len(name) >= 3 && len(name) <= len(day) && strings.EqualFold(day[:len(name)], name)
			})
			if ends[i] < 0 {
				return days, fmt.Errorf("%q is not a day such as Sun", name)
			}
		}
		for day := ends[0]; ; day = (day + 1) % 7 {
			days[day] = true
			if day == ends[1] {
				break
			}
		}
	}
	return days, nil
}

// String is the exact form of a row, which NightAgent stores and shows:
// "Sun-Thu 18:30-07:30". The days begin at the first one, Sunday first, whose
// day before is not chosen, so that a run over Saturday stays whole (Fri-Mon).
func (w window) String() string {
	first := 0
	for first < 7 && (!w.days[first] || w.days[(first+6)%7]) {
		first++
	}
	if first == 7 { // A row has a day, so no day begins a run when all are chosen.
		return "Every day " + w.start + "-" + w.stop
	}
	var runs []string
	for i := 0; i < 7; i++ {
		if !w.days[(first+i)%7] {
			continue
		}
		last := i
		for last < 6 && w.days[(first+last+1)%7] {
			last++
		}
		run := weekdays[(first+i)%7][:3]
		if last > i {
			run += "-" + weekdays[(first+last)%7][:3]
		}
		runs, i = append(runs, run), last
	}
	return strings.Join(runs, ",") + " " + w.start + "-" + w.stop
}

// hoursOf are the hours of this row that open on the date of day, which is
// its noon. They close on the next date when the stop is not after the start
// by the clock. A clock change can leave them without a minute.
func (w window) hoursOf(day time.Time) hours {
	if clockMinutes(w.stop) <= clockMinutes(w.start) {
		return hours{wall(day, w.start), wall(day.AddDate(0, 0, 1), w.stop)}
	}
	return hours{wall(day, w.start), wall(day, w.stop)}
}

// alwaysOpen says whether the rows leave no minute of the week closed, as
// their times say it. Then the working hours never close; a week in which a
// clock change takes a gap away does not say that.
func alwaysOpen(rows []window) bool {
	var spans [][2]int // From and to, in minutes of the week.
	for _, row := range rows {
		from, to := clockMinutes(row.start), clockMinutes(row.stop)
		if to <= from {
			to += minutesPerDay
		}
		for day, on := range row.days {
			if on {
				spans = append(spans, [2]int{day*minutesPerDay + from, day*minutesPerDay + to})
			}
		}
	}
	if len(spans) == 0 {
		return false
	}
	slices.SortFunc(spans, func(a, b [2]int) int { return a[0] - b[0] })
	// No span begins before the first, so the week is covered when the spans
	// that follow it without a gap come round to where it began.
	end := spans[0][1]
	for _, span := range spans {
		if span[0] > end {
			return false
		}
		end = max(end, span[1])
	}
	return end >= spans[0][0]+7*minutesPerDay
}

// simpleHours are the settings of Simple, which are the working hours while
// schedule.windows has no row.
var simpleHours = []string{"schedule.days", "schedule.start", "schedule.stop_after"}

// simpleByEnvironment lets a variable that sets the hours of Simple go before
// the rows of the file: the rows are not used, and the variable holds
// schedule.windows as it holds its own setting, so no page and no assistant
// changes it. The variable of the rows themselves goes before everything.
func (s *settings) simpleByEnvironment() {
	if s.env["schedule.windows"] != "" {
		return
	}
	for _, key := range simpleHours {
		if variable := s.env[key]; variable != "" {
			s.env["schedule.windows"], s.values["schedule"]["windows"] = variable, []string{}
			return
		}
	}
}

// readWindows checks schedule.windows, reads its rows and puts them into
// their exact form. What is stored stays as it was written.
func (s *settings) readWindows() error {
	texts := s.list("schedule", "windows")
	if len(texts) > maxWindows {
		return fmt.Errorf("schedule.windows: at most %d rows", maxWindows)
	}
	rows := make([]window, 0, len(texts))
	for i, text := range texts {
		row, err := parseWindow(text)
		if err != nil {
			return fmt.Errorf("schedule.windows: row %d: %w", i+1, err)
		}
		rows = append(rows, row)
	}
	s.windows, s.values["schedule"]["windows"] = rows, []string{}
	if s.advanced() {
		s.values["schedule"]["windows"] = s.windowTexts()
	}
	return nil
}

// rows are the rows in force: those of schedule.windows, or else the one row
// that Simple says: its days, its start, and its stop or, for 24 hours, the
// start again. Simple without a weekday has none. Simple's row is made from
// its three settings each time, so nothing has to keep the two alike.
func (s *settings) rows() []window {
	if len(s.windows) > 0 {
		return s.windows
	}
	// Both in the exact form: "7:30" is a valid start, and a row says 07:30.
	start, _ := parseClock(s.str("schedule", "start"))
	stop, _ := parseClock(s.str("schedule", "stop_after"))
	simple := window{start: start, stop: cmp.Or(stop, start)}
	for _, name := range s.list("schedule", "days") {
		if day := slices.Index(weekdays, name); day >= 0 {
			simple.days[day] = true
		}
	}
	if simple.days == [7]bool{} {
		return nil
	}
	return []window{simple}
}

// advanced says whether schedule.windows has rows, so that they are the hours.
func (s *settings) advanced() bool { return len(s.windows) > 0 }

// windowTexts are the rows in force in their exact form, never nil.
func (s *settings) windowTexts() []string {
	texts := []string{}
	for _, row := range s.rows() {
		texts = append(texts, row.String())
	}
	return texts
}

// firstStart is the start of the first row in force, or else schedule.start.
func (s *settings) firstStart() string {
	if s.advanced() {
		return s.windows[0].start
	}
	return s.str("schedule", "start")
}

// scheduleForFile is the schedule section as the settings file gets it:
// without schedule.windows while it has no row, so that a file without rows
// can still be read by the release before. The section it was given stays.
func scheduleForFile(schedule map[string]any) map[string]any {
	if rows, _ := schedule["windows"].([]string); len(rows) > 0 {
		return schedule
	}
	written := maps.Clone(schedule)
	delete(written, "windows")
	return written
}
