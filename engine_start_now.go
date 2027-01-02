package main

import "time"

// runDeadlines are the stop time and the cutoff of a new run. A directly
// started run stays open until its selected work ends. A run of the chain,
// and Run now inside the working hours, stop when the hours really close, and
// never while they never do. A recurring run and Run now outside the hours do
// not end with hours that hold when they start (stopAhead). So the steps of
// such a run never go back to the chain the moment it is made.
func (e *engine) runDeadlines(now time.Time, trigger string, recurring bool) (stop, cutoff time.Time) {
	if startedDirectly(trigger) {
		return time.Time{}, time.Time{}
	}
	cutoff = e.s.deadline(now, e.s.str("budget", "cutoff"))
	if h, open := e.s.hoursAt(now); open && !recurring {
		return h.close, cutoff
	}
	return e.s.stopAhead(now, recurring), cutoff
}
