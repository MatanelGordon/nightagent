package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pressRunNow presses Run now.
func pressRunNow(t *testing.T, e *engine, now time.Time) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	_, err := e.trigger("manual", now)
	must(t, err)
}

// TestChainByNameKept: a source that leaves its files where they are gives
// them to the first start of the working hours and to Run now, not to every
// start of the chain.
func TestChainByNameKept(t *testing.T) {
	for _, snapshot := range []string{"keep", "copy"} {
		t.Run(snapshot, func(t *testing.T) {
			e, s := chainEngine(t, func(c config) {
				c["folders"]["schedule_by_name"], c["folders"]["snapshot"] = true, snapshot
			})
			scheduleFile(t, s, "1a-named.md", "By its name")
			chainTick(e, saturday(s, "00:00:03"))
			wantChainRuns(t, e, 1, "1a-named.md")
			endRun(t, e, saturday(s, "00:05:00"))

			for i, name := range []string{"added.md", "another.md"} {
				addToChain(t, e, i+1, name)
				chainTick(e, saturday(s, "00:07:00").Add(time.Duration(i)*time.Minute))
				wantChainRuns(t, e, i+2, name)
				endRun(t, e, saturday(s, "00:07:30").Add(time.Duration(i)*time.Minute))
			}

			pressRunNow(t, e, saturday(s, "00:10:00"))
			e.mu.Lock()
			took := e.runs[0].Steps
			e.mu.Unlock()
			if len(took) != 1 || took[0].Name != "1a-named.md" {
				t.Fatalf("Run now took %d steps", len(took))
			}
			endRun(t, e, saturday(s, "00:11:00"))

			sunday := saturday(s, "00:00:00").AddDate(0, 0, 1)
			chainTick(e, sunday)
			wantChainRuns(t, e, 5, "1a-named.md")
			endRun(t, e, sunday.Add(time.Minute))
			chainTick(e, sunday.Add(2*time.Minute))
			wantChainRuns(t, e, 5)
		})
	}
}

// TestChainClosingByNameKept: a file that stays in its source and whose step
// went on in the chain runs once in the next working hours, as that prompt.
func TestChainClosingByNameKept(t *testing.T) {
	e, s := chainEngine(t, func(c config) {
		c["folders"]["schedule_by_name"], c["folders"]["snapshot"] = true, "keep"
	})
	scheduleFile(t, s, "1a-task.md", "Task")
	scheduleFile(t, s, "2a-then.md", "Then")
	chainTick(e, saturday(s, "07:00:00"))
	wantChainRuns(t, e, 1, "1a-task.md", "2a-then.md")
	atWork(e, "1a-task.md")
	advanceRun(t, e, saturday(s, "07:30:00"))
	stepEnds(t, e, newestRun(e), "1a-task.md", "done", saturday(s, "07:40:00"))
	if states, chain := statesOfRun(e), chainNames(e); states != "[done moved]" || chain != "[2a 2a-then.md]" {
		t.Fatalf("%s, chain %s", states, chain)
	}
	sunday := saturday(s, "00:00:01").AddDate(0, 0, 1)
	chainTick(e, sunday)
	wantChainRuns(t, e, 2, "2a-then.md", "1a-task.md")
	endRun(t, e, sunday.Add(time.Minute))
	addToChain(t, e, 3, "added.md")
	chainTick(e, sunday.Add(2*time.Minute))
	wantChainRuns(t, e, 3, "added.md")
}

// TestChainStopAhead: the stop time of a run that the chain or Run now starts
// lies ahead, also in the minute of schedule.stop_after.
func TestChainStopAhead(t *testing.T) {
	for name, test := range map[string]struct {
		start, stop, at string
		now             bool   // Run now starts it
		stops           string // the day and time, or "" for never
	}{
		"hours that never close":                  {"00:00", "00:00", "00:00:20", false, ""},
		"the chain, a moment before closing time": {"00:00", "07:30", "07:29:40", false, "26 07:30"},
		"Run now inside the hours":                {"00:00", "07:30", "03:00:00", true, "26 07:30"},
		"Run now in the minute they closed":       {"00:00", "23:59", "23:59:30", true, "27 23:59"},
		"Run now outside the hours":               {"00:00", "07:30", "12:00:00", true, "27 07:30"},
	} {
		t.Run(name, func(t *testing.T) {
			e, s := chainEngine(t, func(c config) {
				c["schedule"]["start"], c["schedule"]["stop_after"] = test.start, test.stop
			})
			now := saturday(s, test.at)
			chainTick(e, saturday(s, "00:00:00"))
			addToChain(t, e, 1, "first.md")
			if test.now {
				pressRunNow(t, e, now)
			} else {
				chainTick(e, now)
			}
			for i := range 3 {
				advanceRun(t, e, now.Add(time.Duration(i)*time.Second))
				chainTick(e, now.Add(time.Duration(i)*time.Second))
			}
			e.mu.Lock()
			runs, stop := len(e.runs), e.runs[0].Stop
			e.mu.Unlock()
			stops := ""
			if !stop.IsZero() {
				stops = stop.In(s.zone).Format("02 15:04")
			}
			if states := statesOfRun(e); runs != 1 || states != "[queued]" || stops != test.stops {
				t.Fatalf("%d runs, %s, stops %q, want %q", runs, states, stops, test.stops)
			}
		})
	}
}

// TestChainOpeningBlocked: working hours that open with only prompts that
// cannot run are settled by their first start. Nothing is tried again until
// something changes, and a restart does not find hours without NightAgent.
func TestChainOpeningBlocked(t *testing.T) {
	got := captureEvents(t)
	e, s, run, _ := linkedChain(t)
	stepEnds(t, e, run, "first.md", "failed", saturday(s, "00:03:00"))
	sunday := saturday(s, "00:00:00").AddDate(0, 0, 1)
	for i := range 30 {
		chainTick(e, sunday.Add(time.Duration(i)*time.Minute))
	}
	wantChainRuns(t, e, 1)
	settled, err := os.ReadFile(filepath.Join(s.folder("results"), openingFile))
	must(t, err)
	e.mu.Lock()
	failed := e.chain.failed.at
	e.mu.Unlock()
	if string(settled) != sunday.Format(time.RFC3339) || !failed.IsZero() {
		t.Fatalf("settled %q, a failed start of %s is remembered", settled, failed)
	}
	if tried, refused := got.named("schedule.triggered"), got.named("run.not_started"); len(tried) != 2 || len(refused) != 1 || !is(refused[0], "reason", "invalid_prompt") {
		t.Fatalf("%d starts, refused: %+v", len(tried), refused)
	}
	e.noteMissedHours(sunday.Add(-time.Hour), sunday.Add(8*time.Hour))
	if missed := got.named("schedule.missed"); len(missed) != 0 {
		t.Fatalf("missed: %+v", missed)
	}
}

// TestHeldNightRemoved: the file in which an older release kept a start that
// waited is removed at the start.
func TestHeldNightRemoved(t *testing.T) {
	s := quietSettings(t, nil)
	must(t, s.dirs())
	held := filepath.Join(s.folder("results"), ".waiting-schedule")
	write(t, held, "2026-12-25T00:00:00Z")
	idleEngine(t, s)
	if _, err := os.Stat(held); !os.IsNotExist(err) {
		t.Fatalf("the file is still there: %v", err)
	}
}
