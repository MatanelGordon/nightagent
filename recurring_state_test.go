package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestRecurringStateTransitions(t *testing.T) {
	start := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	due := start.Add(time.Hour)
	base := parseDefinition("review", filesFor(settingsJSON("Review", true, dailyRule), "Work"))
	renamed := parseDefinition("review", filesFor(settingsJSON("Renamed", true, dailyRule), "Other"))
	retimed := parseDefinition("review", filesFor(settingsJSON("Review", true, `{"type":"daily","at":"10:00"}`), "Work"))

	active := scheduleRecord{ID: "review"}.follow(base, true, start)
	if !active.Pending.Equal(start) || !active.Next.IsZero() {
		t.Fatalf("activation must calculate from now: %+v", active)
	}
	active = active.calculated(due, nil)
	if !active.Next.Equal(due) || !active.Pending.IsZero() {
		t.Fatalf("calculated: %+v", active)
	}
	if active.due(due.Add(-time.Millisecond)) || !active.due(due) {
		t.Fatal("an occurrence is due exactly at its instant")
	}
	late := due.Add(30 * time.Minute)
	if got := active.follow(base, true, late); got != active {
		t.Fatalf("an unchanged scan moved the cursor: %+v", got)
	}
	if got := active.follow(renamed, true, late); !got.Next.Equal(due) || got.Revision != renamed.Revision {
		t.Fatalf("a prompt edit dropped a waiting occurrence: %+v", got)
	}
	if got := active.follow(retimed, true, late); !got.Next.IsZero() || !got.Pending.Equal(late) {
		t.Fatalf("a rule edit must start over from the edit: %+v", got)
	}

	admitted := active.admitted(late)
	if !admitted.Consumed.Equal(late) || !admitted.Pending.Equal(late) || !admitted.Next.IsZero() {
		t.Fatalf("admission: %+v", admitted)
	}
	disabled := admitted.follow(base, false, late)
	if !disabled.Next.IsZero() || !disabled.Pending.IsZero() || !disabled.Consumed.Equal(late) {
		t.Fatalf("disabling must keep only the consumed boundary: %+v", disabled)
	}
	retired := disabled.follow(definition{ID: "review"}, false, late)
	if !retired.Retired {
		t.Fatal("a missing folder did not retire the schedule")
	}
	// A clock that moved backward cannot bring a consumed occurrence back.
	recreated := retired.follow(base, true, start)
	if recreated.Retired || !recreated.Pending.Equal(late) {
		t.Fatalf("recreation ignored the consumed boundary: %+v", recreated)
	}
}

func TestRecurringStateFailedCalculation(t *testing.T) {
	now := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	d := parseDefinition("review", filesFor(settingsJSON("Review", true, dailyRule), "Work"))
	blocked := scheduleRecord{ID: "review"}.follow(d, true, now).calculated(time.Time{}, scriptError("script_timeout", "Too slow."))
	if blocked.Issue == nil || blocked.Issue.Code != "script_timeout" || !blocked.Pending.IsZero() {
		t.Fatalf("a failure must block without retrying: %+v", blocked)
	}
	if got := blocked.follow(d, true, now.Add(time.Hour)); got.Issue == nil {
		t.Fatal("an unchanged scan cleared the failure")
	}
	if got := blocked.recalculate(now.Add(time.Hour)); got.Issue != nil || !got.Pending.Equal(now.Add(time.Hour)) {
		t.Fatalf("recalculate: %+v", got)
	}
	if got := blocked.calculated(time.Time{}, errors.New("private detail")); got.Issue.Message != "The next date could not be calculated." {
		t.Fatalf("an internal error leaked: %s", got.Issue.Message)
	}
}

func TestRecurringStateStore(t *testing.T) {
	store := scheduleStore{t.TempDir() + "/.schedules"}
	records, damaged, err := store.load()
	if err != nil || len(records)+len(damaged) != 0 {
		t.Fatalf("new store: %v %v %v", records, damaged, err)
	}
	saved := scheduleRecord{Version: scheduleRecordVersion, ID: "review", Revision: "r1", Timing: "t1", Next: time.Date(2026, 12, 21, 7, 0, 0, 0, time.UTC), Consumed: time.Date(2026, 12, 18, 8, 0, 0, 5e6, time.UTC)}
	must(t, store.save(saved))
	write(t, store.path("broken"), "{")
	write(t, store.path("other"), `{"version":1,"id":"someone-else"}`)
	write(t, store.path("future"), `{"version":2,"id":"future"}`)
	write(t, store.dir+"/notes.txt", "Ignored")
	records, damaged, err = store.load()
	must(t, err)
	if records["review"] != saved || len(records) != 1 {
		t.Fatalf("records: %+v", records)
	}
	if len(damaged) != 3 {
		t.Fatalf("damaged records were not reported: %v", damaged)
	}
	must(t, os.Remove(store.path("broken")))
	if b, err := os.ReadFile(store.path("other")); err != nil || len(b) == 0 {
		t.Fatal("loading changed a damaged record")
	}
}
