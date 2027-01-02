package main

import (
	"testing"
	"time"
)

// TestChainRowRemoved: every opening of a row has its first start, the newest
// one settles those before it, and when its row is removed the opening before
// it does not start again, also after a restart.
func TestChainRowRemoved(t *testing.T) {
	e, s := chainEngine(t, func(c config) {
		c["folders"]["schedule_by_name"], c["folders"]["snapshot"] = true, "keep"
		c["schedule"]["windows"] = []string{"Sat 08:00-14:00", "Sat 10:00-14:00", "Sat 12:00-14:00"}
	})
	scheduleFile(t, s, "1a-named.md", "By its name")
	for i, opening := range []string{"08:00:03", "10:00:03", "12:00:03"} {
		chainTick(e, saturday(s, opening))
		wantChainRuns(t, e, i+1, "1a-named.md")
		endRun(t, e, saturday(s, opening).Add(time.Minute))
	}
	fewer := *s
	fewer.windows = s.windows[:2]
	e.mu.Lock()
	e.s = &fewer
	e.mu.Unlock()
	chainTick(e, saturday(s, "12:30:00"))
	wantChainRuns(t, e, 3)
	e.mu.Lock()
	e.chain = chainState{} // A restart knows only the file.
	e.mu.Unlock()
	chainTick(e, saturday(s, "12:31:00"))
	wantChainRuns(t, e, 3)
	// The opening of the next Saturday is a new one.
	chainTick(e, saturday(s, "08:00:03").AddDate(0, 0, 7))
	wantChainRuns(t, e, 4, "1a-named.md")
}
