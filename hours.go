package main

import (
	"cmp"
	"slices"
	"time"
)

// hours is one stretch of working hours: from the start of a row on one of
// its days until its next stop. The chain starts its prompts only inside.
type hours struct{ open, close time.Time }

func (h hours) hold(now time.Time) bool { return !now.Before(h.open) && now.Before(h.close) }

// hoursNear are the hours of every row in force on each of its days, from
// ahead days after today back to back days before it: the newest opening
// first, and of two that open together the longer first. Hours that a clock
// change leaves without a minute are no hours.
func (s *settings) hoursNear(now time.Time, ahead, back int) []hours {
	today, rows := noon(now.In(s.zone)), s.rows()
	var found []hours
	for offset := ahead; offset >= -back; offset-- {
		day := today.AddDate(0, 0, offset)
		for _, row := range rows {
			if !row.days[day.Weekday()] {
				continue
			}
			if h := row.hoursOf(day); h.close.After(h.open) {
				found = append(found, h)
			}
		}
	}
	slices.SortStableFunc(found, func(a, b hours) int {
		return cmp.Or(b.open.Compare(a.open), b.close.Compare(a.close))
	})
	return found
}

// hoursAt says whether the working hours are open now, and which: open is
// their newest opening that is not ahead, close is when they really close:
// the end of the stretch of all rows that overlap or touch. close is zero
// when they never close, which the rows say (alwaysOpen).
//
// It runs several times a second, and every hour of a row costs up to 0.2 ms
// (wall), so it looks at yesterday and today, and at a later day only when
// the stretch reaches it.
func (s *settings) hoursAt(now time.Time) (hours, bool) {
	near := s.hoursNear(now, 0, 1)
	var current hours
	for _, h := range near {
		if current.open.IsZero() && !h.open.After(now) {
			current.open = h.open
		}
		if h.hold(now) && h.close.After(current.close) {
			current.close = h.close
		}
	}
	switch {
	case current.close.IsZero():
		return hours{}, false
	case alwaysOpen(s.rows()):
		return hours{open: current.open}, true
	}
	day := noon(now.In(s.zone))
	// A clock change can take the gap of one week away, never of the next one too.
	for range 15 {
		for _, h := range slices.Backward(near) { // The oldest first, so one pass joins them all.
			if !h.open.After(current.close) && h.close.After(current.close) {
				current.close = h.close
			}
		}
		day = day.AddDate(0, 0, 1)
		if current.close.Before(wall(day, "00:00")) {
			break
		}
		near = s.hoursNear(day, 0, 0)
	}
	return current, true
}

// hoursAfter are the hours of the row that opens next after now, also while
// the working hours are open. They are zero when no row has a day.
func (s *settings) hoursAfter(now time.Time) hours {
	next := hours{}
	for _, h := range s.hoursNear(now, 7, 0) {
		if h.open.After(now) {
			next = h
		}
	}
	return next
}

// hoursBefore are the hours of a row that are over and opened last, within a
// week. They are zero when no row has a day.
func (s *settings) hoursBefore(now time.Time) hours {
	for _, h := range s.hoursNear(now, 0, 8) {
		if !h.close.After(now) {
			return h
		}
	}
	return hours{}
}

// openUntil is when the working hours that hold now really close. It is zero
// while they are closed, and when they never close.
func (s *settings) openUntil(now time.Time) time.Time {
	current, _ := s.hoursAt(now)
	return current.close
}

// stopAhead is the stop time of a run that does not end with the hours that
// hold when it starts: a recurring run, and Run now outside the hours.
//
// Simple: the next schedule.stop_after by the clock, as before the rows.
// sameMinute keeps one in the minute of now (a recurring run, as its page
// warns); otherwise one that is not after now moves on a day. Zero without a
// stop time.
//
// With rows: when the hours that hold now close, or else when the next ones
// close. Zero when they never close.
func (s *settings) stopAhead(now time.Time, sameMinute bool) time.Time {
	if !s.advanced() {
		clock := s.str("schedule", "stop_after")
		stop := s.deadline(now, clock)
		if !sameMinute && !stop.IsZero() && !stop.After(now) {
			return s.deadline(now.Add(time.Minute), clock)
		}
		return stop
	}
	current, open := s.hoursAt(now)
	if !open { // Every row has a day, so with rows there is a next opening.
		current, _ = s.hoursAt(s.hoursAfter(now).open)
	}
	return current.close
}
