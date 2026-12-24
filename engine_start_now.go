package main

import "time"

// runDeadlines leaves a directly started run open until its selected work ends.
// Ordinary nightly, manual and recurring runs keep their configured execution
// windows.
func (e *engine) runDeadlines(now time.Time, trigger string) (time.Time, time.Time) {
	if startedDirectly(trigger) {
		return time.Time{}, time.Time{}
	}
	return e.s.deadline(now, e.s.str("schedule", "stop_after")), e.s.deadline(now, e.s.str("budget", "cutoff"))
}
