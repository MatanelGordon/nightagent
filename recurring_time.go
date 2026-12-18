package main

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	minutesPerDay = 24 * 60
	// Eight years always contain a leap day, even across a year like 2100.
	maxSearchDays   = 8 * 366
	maxScheduleDays = 3650
	maxCronBytes    = 256
)

var (
	clockPattern    = regexp.MustCompile(`^([01]\d|2[0-3]):([0-5]\d)$`)
	everyPattern    = regexp.MustCompile(`^([1-9]\d{0,9})([smhdw])$`)
	zoneAbbreviated = regexp.MustCompile(`^[A-Z0-9]+$`)

	intervalUnits = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour, "w": 7 * 24 * time.Hour}

	// ruleFields lists the settings each rule type requires. Any other is refused.
	ruleFields = map[string][]string{
		"daily": {"at"}, "weekly": {"days", "at"}, "cron": {"expression"}, "interval": {"every", "anchor"}, "script": {},
	}
)

// timeRule returns the earliest occurrence strictly after an instant. Preview
// and dispatch share it, so they always agree.
type timeRule interface {
	next(after time.Time) (time.Time, error)
}

// newTimeRule validates a rule and builds its calculator. A script rule has no
// calculator here because scriptRunner evaluates it in another process.
func newTimeRule(rule scheduleRule, timezone string) (timeRule, *scheduleError) {
	zone, err := loadZone(timezone)
	if err != nil {
		return nil, err
	}
	if err = checkRuleFields(rule); err != nil {
		return nil, err
	}
	switch rule.Type {
	case "daily", "weekly":
		return newClockRule(rule, zone)
	case "cron":
		return newCronRule(rule.Expression, zone)
	case "interval":
		return newIntervalRule(rule)
	}
	return nil, nil
}

func loadZone(name string) (*time.Location, *scheduleError) {
	zone, err := time.LoadLocation(name)
	if err != nil || name == "" || name == "Local" || name != "UTC" && zoneAbbreviated.MatchString(name) {
		return nil, fieldError("invalid_schedule", "timezone", "Use an IANA time zone such as Europe/London, or UTC.")
	}
	return zone, nil
}

func checkRuleFields(rule scheduleRule) *scheduleError {
	allowed, ok := ruleFields[rule.Type]
	if !ok {
		return fieldError("invalid_schedule", "schedule.type", "Choose daily, weekly, cron, interval or script.")
	}
	for _, field := range []struct {
		name string
		set  bool
	}{{"at", rule.At != ""}, {"days", rule.Days != nil}, {"expression", rule.Expression != ""}, {"every", rule.Every != ""}, {"anchor", rule.Anchor != ""}} {
		if required := slices.Contains(allowed, field.name); required != field.set {
			message := fmt.Sprintf("A %s schedule needs %s.", rule.Type, field.name)
			if field.set {
				message = fmt.Sprintf("A %s schedule does not use %s.", rule.Type, field.name)
			}
			return fieldError("invalid_schedule", "schedule."+field.name, message)
		}
	}
	return nil
}

// bits is a set of small numbers, one bit for each.
type bits uint64

func (b bits) has(n int) bool { return b&(1<<n) != 0 }

func bitRange(from, to, step int) bits {
	var b bits
	for n := from; n <= to; n += step {
		b |= 1 << n
	}
	return b
}

var allDays, allMonths, allWeekdays = bitRange(1, 31, 1), bitRange(1, 12, 1), bitRange(0, 6, 1)

// calendarRule matches local wall-clock minutes. Daily, weekly and cron rules
// are all calendar rules.
type calendarRule struct {
	minutes, hours, days, months, weekdays bits
	zone                                   *time.Location
}

func newClockRule(rule scheduleRule, zone *time.Location) (timeRule, *scheduleError) {
	clock := clockPattern.FindStringSubmatch(rule.At)
	if clock == nil {
		return nil, fieldError("invalid_schedule", "schedule.at", "Use a 24-hour time such as 09:00.")
	}
	hour, _ := strconv.Atoi(clock[1])
	minute, _ := strconv.Atoi(clock[2])
	c := calendarRule{minutes: 1 << minute, hours: 1 << hour, days: allDays, months: allMonths, weekdays: allWeekdays, zone: zone}
	if rule.Type == "daily" {
		return c, nil
	}
	c.weekdays = 0
	for _, day := range rule.Days {
		n := slices.Index(weekdays, day)
		if n < 0 || c.weekdays.has(n) {
			return nil, fieldError("invalid_schedule", "schedule.days", "Use each weekday once, Sunday through Saturday.")
		}
		c.weekdays |= 1 << n
	}
	if c.weekdays == 0 {
		return nil, fieldError("invalid_schedule", "schedule.days", "Choose at least one weekday.")
	}
	return c, nil
}

type cronField struct {
	name     string
	min, max int
	names    []string
}

var cronFields = []cronField{
	{"minute", 0, 59, nil},
	{"hour", 0, 23, nil},
	{"day of month", 1, 31, nil},
	{"month", 1, 12, []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}},
	{"day of week", 0, 7, []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}},
}

func newCronRule(expression string, zone *time.Location) (timeRule, *scheduleError) {
	invalid := func(message string) *scheduleError {
		return fieldError("invalid_schedule", "schedule.expression", message)
	}
	if len(expression) > maxCronBytes {
		return nil, invalid(fmt.Sprintf("Use at most %d characters.", maxCronBytes))
	}
	if strings.HasPrefix(expression, "@") {
		return nil, invalid("Cron macros are not supported. Use five fields, or a daily or interval schedule.")
	}
	fields := strings.FieldsFunc(expression, func(c rune) bool { return c == ' ' || c == '\t' })
	if len(fields) != len(cronFields) {
		return nil, invalid("Use five fields: minute, hour, day of month, month and day of week.")
	}
	var sets [5]bits
	for i, spec := range cronFields {
		set, err := spec.parse(fields[i])
		if err != nil {
			return nil, invalid(fmt.Sprintf("The %s field %q is invalid: %v.", spec.name, fields[i], err))
		}
		sets[i] = set
	}
	if sets[4].has(7) { // 7 is another name for Sunday.
		sets[4] = sets[4]&allWeekdays | 1
	}
	c := calendarRule{minutes: sets[0], hours: sets[1], days: sets[2], months: sets[3], weekdays: sets[4], zone: zone}
	// Any rule that can match does so within the search window of a fixed date.
	if _, err := c.next(time.Unix(0, 0)); err != nil {
		return nil, newScheduleError(http.StatusUnprocessableEntity, "no_occurrence", "This cron expression never matches a date.").at("schedule.expression")
	}
	return c, nil
}

// at returns a copy that points to one field.
func (e *scheduleError) at(field string) *scheduleError {
	located := *e
	located.Fields = map[string]string{field: e.Message}
	return &located
}

func (f cronField) parse(text string) (bits, error) {
	var set bits
	for _, part := range strings.Split(text, ",") {
		body, stepText, hasStep := strings.Cut(part, "/")
		first, last, isRange := strings.Cut(body, "-")
		from, to := f.min, f.max
		if body != "*" {
			var err error
			if from, err = f.value(first); err != nil {
				return 0, err
			}
			to = from
			if isRange {
				if to, err = f.value(last); err != nil {
					return 0, err
				}
			}
			if to < from {
				return 0, fmt.Errorf("ranges must go from low to high")
			}
		}
		step := 1
		if hasStep {
			n, err := strconv.ParseUint(stepText, 10, 8)
			if err != nil || n == 0 {
				return 0, fmt.Errorf("a step must be a positive number")
			}
			if body != "*" && !isRange {
				return 0, fmt.Errorf("a step needs a range or *")
			}
			step = int(n)
		}
		set |= bitRange(from, to, step)
	}
	return set, nil
}

func (f cronField) value(text string) (int, error) {
	if i := slices.Index(f.names, strings.ToUpper(text)); i >= 0 {
		return f.min + i, nil
	}
	n, err := strconv.ParseUint(text, 10, 8)
	if err != nil || int(n) < f.min || int(n) > f.max {
		return 0, fmt.Errorf("use values from %d to %d", f.min, f.max)
	}
	return int(n), nil
}

func (c calendarRule) next(after time.Time) (time.Time, error) {
	year, month, day := after.In(c.zone).Date()
	for i := 0; i <= maxSearchDays; i++ {
		date := time.Date(year, month, day+i, 0, 0, 0, 0, time.UTC)
		if !c.matchesDate(date) {
			continue
		}
		if t, ok := c.firstOnDate(date, after); ok {
			return t.UTC(), nil
		}
	}
	return time.Time{}, newScheduleError(http.StatusUnprocessableEntity, "no_occurrence", "The schedule has no occurrence in the next eight years.")
}

// matchesDate follows cron: when both day fields are restricted, either may match.
func (c calendarRule) matchesDate(date time.Time) bool {
	if !c.months.has(int(date.Month())) {
		return false
	}
	day, weekday := c.days.has(date.Day()), c.weekdays.has(int(date.Weekday()))
	if c.days != allDays && c.weekdays != allWeekdays {
		return day || weekday
	}
	return day && weekday
}

// firstOnDate walks the real minutes of a local date. Minutes skipped by a clock
// change count as the first valid minute after them. Repeated minutes count once,
// at the earlier instant.
func (c calendarRule) firstOnDate(date, after time.Time) (time.Time, bool) {
	y, m, d := date.Date()
	covered := 0 // Local minutes of the date already mapped to an instant.
	// Start early because midnight itself can be skipped or repeated.
	for t := time.Date(y, m, d, 0, 0, 0, 0, c.zone).Add(-3 * time.Hour); ; t = t.Add(time.Minute) {
		ty, tm, td := t.Date()
		today := time.Date(ty, tm, td, 0, 0, 0, 0, time.UTC)
		if today.Before(date) {
			continue
		}
		minute := t.Hour()*60 + t.Minute()
		ended := today.After(date)
		if ended {
			if covered == 0 { // The whole date was skipped.
				return time.Time{}, false
			}
			minute = minutesPerDay - 1
		}
		if c.matchesMinutes(covered, minute) && t.After(after) {
			return t, true
		}
		if ended {
			return time.Time{}, false
		}
		covered = max(covered, minute+1)
	}
}

func (c calendarRule) matchesMinutes(from, to int) bool {
	for minute := from; minute <= to; minute++ {
		if c.hours.has(minute/60) && c.minutes.has(minute%60) {
			return true
		}
	}
	return false
}

// shifted reports whether a clock change moved this occurrence.
func (c calendarRule) shifted(at time.Time) bool {
	local := at.In(c.zone)
	minute := local.Hour()*60 + local.Minute()
	return !c.matchesMinutes(minute, minute)
}

// intervalRule counts elapsed time from a fixed anchor, so late runs never move
// the grid. Values are Unix milliseconds, which cannot overflow here.
type intervalRule struct{ anchor, every int64 }

func newIntervalRule(rule scheduleRule) (timeRule, *scheduleError) {
	match := everyPattern.FindStringSubmatch(rule.Every)
	if match == nil {
		return nil, fieldError("invalid_schedule", "schedule.every", "Use a whole number and one unit: s, m, h, d or w. For example 90m.")
	}
	count, _ := strconv.ParseInt(match[1], 10, 64)
	every := count * intervalUnits[match[2]].Milliseconds()
	if every > maxScheduleDays*intervalUnits["d"].Milliseconds() {
		return nil, fieldError("invalid_schedule", "schedule.every", fmt.Sprintf("Use at most %d days.", maxScheduleDays))
	}
	anchor, err := parseInstant(rule.Anchor)
	if err != nil {
		return nil, fieldError("invalid_schedule", "schedule.anchor", "Anchor: "+err.Error()+".")
	}
	return intervalRule{anchor: anchor.UnixMilli(), every: every}, nil
}

func (i intervalRule) next(after time.Time) (time.Time, error) {
	reference := after.UnixMilli()
	if reference < i.anchor {
		return time.UnixMilli(i.anchor).UTC(), nil
	}
	ticks := (reference-i.anchor)/i.every + 1
	return time.UnixMilli(i.anchor + ticks*i.every).UTC(), nil
}
