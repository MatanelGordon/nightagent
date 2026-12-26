package main

import "time"

// runDeadlines are the stop time and the cutoff of a new run. A directly
// started run stays open until its selected work ends. A recurring run keeps
// the next schedule.stop_after, also in that very minute, as its page warns.
// A run of the chain stops when the working hours close, and never while they
// never do. Run now outside the hours stops at the next schedule.stop_after
// that lies ahead. So the steps of such a run never go back to the chain the
// moment it is made.
func (e *engine) runDeadlines(now time.Time, trigger string, recurring bool) (stop, cutoff time.Time) {
	if startedDirectly(trigger) {
		return time.Time{}, time.Time{}
	}
	clock := e.s.str("schedule", "stop_after")
	stop, cutoff = e.s.deadline(now, clock), e.s.deadline(now, e.s.str("budget", "cutoff"))
	if recurring {
		return stop, cutoff
	}
	if _, open := e.s.hoursAt(now); open {
		return e.s.openUntil(now), cutoff
	}
	if !stop.IsZero() && !stop.After(now) {
		stop = e.s.deadline(now.Add(time.Minute), clock)
	}
	return stop, cutoff
}
