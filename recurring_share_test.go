package main

import (
	"os"
	"testing"
	"time"
)

// A share that goes away while NightAgent runs can leave an empty folder in its
// place. The records of the schedules are not touched, and the same folder
// brings them back.
func TestRecurringShareReplacedByEmptyFolder(t *testing.T) {
	m := manual(t, recurringSettings(t, nil))
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	before, err := os.ReadFile(m.store.path("review"))
	must(t, err)
	due := instant(t, "2026-12-21T09:00:00Z")
	away := m.root + ".away"
	must(t, os.Rename(m.root, away))
	must(t, os.Mkdir(m.root, 0750))
	for i := 0; i < 4; i++ {
		at := due.Add(time.Duration(i) * time.Second)
		m.scan(at)
		m.tick(at)
	}
	after, err := os.ReadFile(m.store.path("review"))
	must(t, err)
	if string(after) != string(before) {
		t.Fatalf("the record changed:\n%s\nwas\n%s", after, before)
	}
	m.wantState("review", "suspended", due)
	m.wantNext("review", "2026-12-21T09:00:00Z")
	m.wantRuns()

	must(t, os.RemoveAll(m.root))
	must(t, os.Rename(away, m.root))
	back := due.Add(time.Minute)
	m.scan(back)
	m.tick(back)
	m.wantRuns("review@2026-12-21T09:00:00Z")
}
