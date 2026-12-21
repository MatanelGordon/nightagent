package main

import (
	"os"
	"testing"
	"time"
)

// Dates missed while the service was down combine into one run.
func TestRecurringDispatchMissedTimes(t *testing.T) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("build", quarterHourly, "Work")
	started := instant(t, "2026-12-21T08:45:00Z")
	m.settle(started.Add(-5 * time.Minute))
	m.tick(started)
	m.finishRun(m.e.runs[0], "done", started.Add(5*time.Minute))
	m.wantNext("build", "2026-12-21T09:00:00Z")
	m.stop()

	m = manual(t, s)
	restart := instant(t, "2026-12-21T09:42:00Z")
	m.scan(restart)
	m.calculateAll()
	m.wantState("build", "waiting", restart)
	m.tick(restart)
	m.tick(restart.Add(time.Second))
	m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	m.wantNext("build", "2026-12-21T09:45:00Z")
}

// A schedule never queues behind its own run. Dates that arrive while it is still
// working are skipped, however that run ends.
func TestRecurringDispatchSkipsOverlap(t *testing.T) {
	started := instant(t, "2026-12-21T08:45:00Z")
	begin := func(t *testing.T, s *settings) *manualScheduler {
		m := manual(t, s)
		m.add("build", quarterHourly, "Work")
		m.settle(started.Add(-5 * time.Minute))
		m.tick(started)
		m.wantNext("build", "2026-12-21T09:00:00Z")
		return m
	}
	for _, status := range []string{"done", "failed", "canceled"} {
		t.Run(status, func(t *testing.T) {
			m := begin(t, recurringSettings(t, nil))
			m.tick(started.Add(15 * time.Minute))
			m.wantNext("build", "2026-12-21T09:15:00Z")
			m.tick(started.Add(47 * time.Minute)) // 09:32, past two more dates.
			m.wantNext("build", "2026-12-21T09:45:00Z")
			m.finishRun(m.e.runs[0], status, started.Add(50*time.Minute))
			m.tick(started.Add(50 * time.Minute))
			m.wantRuns("build@2026-12-21T08:45:00Z")
			m.tick(started.Add(time.Hour))
			m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:45:00Z")
		})
	}
	t.Run("retry of an older run", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.finishRun(m.e.runs[0], "failed", started.Add(time.Minute))
		must(t, m.e.control(m.e.runs[0], m.e.runs[0].Steps[0], "retry"))
		m.e.runs[0].Paused = true
		m.tick(started.Add(15 * time.Minute))
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:15:00Z")
	})
	t.Run("finished between two ticks", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.finishRun(m.e.runs[0], "done", started.Add(15*time.Minute))
		m.tick(started.Add(15*time.Minute + time.Second))
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:15:00Z")
	})
	t.Run("finished just in time", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.finishRun(m.e.runs[0], "done", started.Add(15*time.Minute-time.Second))
		m.tick(started.Add(15 * time.Minute))
		m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	})
	t.Run("finished long before an outage ended", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		away := m.root + ".away"
		must(t, os.Rename(m.root, away))
		m.scan(started.Add(10 * time.Minute))
		m.tick(started.Add(15 * time.Minute))
		m.finishRun(m.e.runs[0], "done", started.Add(20*time.Minute)) // 09:05
		must(t, os.Rename(away, m.root))
		back := started.Add(50 * time.Minute)
		m.scan(back)
		m.tick(back) // Skips 09:00 only, because nothing was running at 09:15.
		m.tick(back)
		m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:15:00Z")
		m.wantNext("build", "2026-12-21T09:45:00Z")
	})
	t.Run("end of the run recorded after a restart", func(t *testing.T) {
		s := recurringSettings(t, nil)
		m := begin(t, s)
		transition(m.e.runs[0], m.e.runs[0].Steps[0], change{state: "done"}, started.Add(time.Minute))
		must(t, m.e.persist(m.e.runs[0]))
		m.stop()
		m = manual(t, s)
		restart := instant(t, "2026-12-21T09:42:00Z")
		m.scan(restart)
		m.calculateAll()
		m.tick(restart)
		m.wantRuns("build@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	})
	t.Run("unfinished across a restart", func(t *testing.T) {
		s := recurringSettings(t, nil)
		begin(t, s).stop()
		m := manual(t, s)
		restart := instant(t, "2026-12-21T09:42:00Z")
		m.scan(restart)
		m.calculateAll()
		m.tick(restart)
		m.wantNext("build", "2026-12-21T09:45:00Z")
		m.finishRun(m.e.runs[0], "done", restart)
		m.tick(restart.Add(time.Minute))
		m.wantRuns("build@2026-12-21T08:45:00Z")
	})
	t.Run("while the folder is being edited", func(t *testing.T) {
		m := begin(t, recurringSettings(t, nil))
		m.add("build", quarterHourly, "Edited")
		due := started.Add(15 * time.Minute)
		m.scan(due)
		m.tick(due) // Held, so the date is judged after the edit settles.
		m.wantNext("build", "2026-12-21T09:00:00Z")
		m.finishRun(m.e.runs[0], "done", due.Add(time.Second))
		m.settle(due.Add(2 * time.Second))
		m.tick(due.Add(3 * time.Second))
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:15:00Z")
	})
	t.Run("script", func(t *testing.T) {
		m := manual(t, recurringSettings(t, nil))
		files := filesFor(settingsJSON("build", true, `{"type":"script"}`), "Work")
		files.Script = []byte("console.log(new Date(Date.parse(process.env.AFTER) + 600000).toISOString())")
		writeSchedule(t, m.root, "build", files)
		m.settle(started.Add(-10*time.Minute - settleDelay))
		m.wantNext("build", "2026-12-21T08:45:00Z")
		m.tick(started)
		m.wantNext("build", "2026-12-21T08:55:00Z")
		m.tick(started.Add(12 * time.Minute)) // Asked again from the skipped moment.
		m.wantRuns("build@2026-12-21T08:45:00Z")
		m.wantNext("build", "2026-12-21T09:07:00Z")
	})
}

// Only its own run makes a schedule skip. Another one's run makes it wait.
func TestRecurringDispatchWaitsForOtherSchedule(t *testing.T) {
	m := manual(t, recurringSettings(t, nil))
	m.add("long", `{"type":"daily","at":"08:45"}`, "Work")
	m.add("build", quarterHourly, "Work")
	started := instant(t, "2026-12-21T08:45:00Z")
	m.settle(started.Add(-5 * time.Minute))
	m.tick(started) // Both are due and "build" sorts first.
	m.finishRun(m.e.runs[0], "done", started)
	m.tick(started)
	late := started.Add(40 * time.Minute)
	m.tick(late)
	m.wantState("build", "waiting", late)
	m.finishRun(m.e.runs[0], "done", late)
	m.tick(late)
	m.wantRuns("build@2026-12-21T08:45:00Z", "long@2026-12-21T08:45:00Z", "build@2026-12-21T09:00:00Z")
	m.wantNext("build", "2026-12-21T09:30:00Z")
}
