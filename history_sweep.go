package main

import "time"

// removeOldPrompts removes the prompt copies of runs that ended more than
// history.keep_days ago. The loop calls it after removeStepLogs, without the
// engine's lock. Work package H2 replaces this stub, which removes nothing.
func (e *engine) removeOldPrompts(now time.Time) {}
