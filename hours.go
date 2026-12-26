package main

import (
	"slices"
	"time"
)

// hours is one stretch of working hours: from schedule.start on a chosen day
// until the next schedule.stop_after. The chain starts its prompts only inside.
type hours struct{ open, close time.Time }

func (h hours) hold(now time.Time) bool { return !now.Before(h.open) && now.Before(h.close) }

// opensOn says whether working hours open on the date of day.
func (s *settings) opensOn(day time.Time) bool {
	return slices.Contains(s.list("schedule", "days"), day.Weekday().String())
}

// hoursOf are the working hours that open on the date of day, chosen or not.
// Without a stop time, or with one equal to the start, they last until the
// start time of the next day.
func (s *settings) hoursOf(day time.Time) hours {
	start, stop := s.str("schedule", "start"), s.str("schedule", "stop_after")
	if stop == "" {
		stop = start
	}
	open, next := wall(day, start), day.AddDate(0, 0, 1)
	if close := wall(day, stop); close.After(open) {
		return hours{open, close}
	}
	return hours{open, wall(next, stop)}
}

// hoursNear are the working hours of the chosen days around now, the newest
// first: from ahead days after today back to back days before it.
func (s *settings) hoursNear(now time.Time, ahead, back int) []hours {
	local := now.In(s.zone)
	var found []hours
	for offset := ahead; offset >= -back; offset-- {
		if day := local.AddDate(0, 0, offset); s.opensOn(day) {
			found = append(found, s.hoursOf(day))
		}
	}
	return found
}

// hoursAt are the working hours that hold now: today's, or yesterday's when
// they go past midnight.
func (s *settings) hoursAt(now time.Time) (hours, bool) {
	for _, h := range s.hoursNear(now, 0, 1) {
		if h.hold(now) {
			return h, true
		}
	}
	return hours{}, false
}

// hoursAfter are the next working hours that open after now. They are zero
// when no weekday is chosen.
func (s *settings) hoursAfter(now time.Time) hours {
	next := hours{}
	for _, h := range s.hoursNear(now, 7, 0) {
		if h.open.After(now) {
			next = h
		}
	}
	return next
}

// hoursBefore are the newest working hours that are over, within a week. They
// are zero when no weekday is chosen.
func (s *settings) hoursBefore(now time.Time) hours {
	for _, h := range s.hoursNear(now, 0, 8) {
		if !h.close.After(now) {
			return h
		}
	}
	return hours{}
}

// openUntil is when the working hours that hold now close. Hours that open at
// that very moment go on. It is zero while they are closed, and when they
// never close.
func (s *settings) openUntil(now time.Time) time.Time {
	closes := time.Time{}
	for range 8 {
		h, open := s.hoursAt(now)
		if !open {
			return closes
		}
		closes, now = h.close, h.close
	}
	return time.Time{}
}
