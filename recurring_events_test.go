package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The rows of section 3 of tests.md for recurring prompts: the dispatcher, the
// Schedules API and the scheduled folder. A record of the dispatcher is written
// when something is new, never at each scan.

var _ = addEventCases(
	eventCase{event: "schedule.triggered", variant: "recurring", cause: triggerLate},
	eventCase{event: "run.not_started", variant: "recurring", cause: failRecurringRun},
	eventCase{event: "schedule.waiting", cause: waitForOtherRun},
	eventCase{event: "schedule.skipped", cause: skipOverlap},
	eventCase{event: "schedule.evaluated", variant: "next_run", cause: evaluateNextRun},
	eventCase{event: "schedule.evaluated", variant: "changed_meanwhile", cause: evaluateStale},
	eventCase{event: "schedule.eval_failed", variant: "blocked", cause: failEvaluations},
	eventCase{event: "schedule.changed", variant: "folder", cause: changeSchedules},
	eventCase{event: "schedule.invalid", cause: invalidSchedules},
	eventCase{event: "schedule.save_unfinished", cause: unfinishedSave},
	eventCase{event: "schedule.state_repaired", cause: repairState},
	eventCase{event: "schedule.state_damaged", cause: damagedState},
	eventCase{event: "schedule.suspended", variant: "folder", cause: suspendForFolder},
	eventCase{event: "schedule.suspended", variant: "state", cause: suspendForState},
	eventCase{event: "schedule.suspended", variant: "run", cause: failRecurringRun},
	eventCase{event: "schedule.resumed", cause: suspendForFolder},
	eventCase{event: "schedule.missing", variant: "known", cause: missingAtStart},
	eventCase{event: "schedule.missing", variant: "marker_not_written", cause: missingMarkerFails},
)

var _ = registerEventLines("schedule.missing error schedules")

// missingAtStart: a start whose folder has none of the schedules that the
// records know. One record, whatever the scans do afterwards.
func missingAtStart(t *testing.T, got *capturedEvents) {
	s := recurringSettings(t, nil)
	e := idleEngine(t, s)
	must(t, e.startRecurring())
	scheduleByHand(t, e, "nightly", settingsJSON("Nightly", true, farInterval), "Work")
	root := e.recurring.root
	e.close()
	must(t, os.Rename(root, root+"-away"))
	e = idleEngine(t, s)
	must(t, e.startRecurring())
	scanned(e)
	scanned(e)
	missing := one(t, got, "schedule.missing")
	if !same(missing.Data["schedules"], 1) || fieldText(missing.Data["err"]) == "" {
		t.Errorf("missing: %+v", missing.Data)
	}
}

// missingMarkerFails: the mark of the away start cannot be written, and the
// record says so.
func missingMarkerFails(t *testing.T, got *capturedEvents) {
	before := writeAwayMarker
	t.Cleanup(func() { writeAwayMarker = before })
	writeAwayMarker = func(string) error { return errors.New("marker disk is full") }
	s := recurringSettings(t, nil)
	e := idleEngine(t, s)
	must(t, e.startRecurring())
	scheduleByHand(t, e, "nightly", settingsJSON("Nightly", true, farInterval), "Work")
	root := e.recurring.root
	e.close()
	must(t, os.Rename(root, root+"-away"))
	e = idleEngine(t, s)
	must(t, e.startRecurring())
	if missing := one(t, got, "schedule.missing"); !strings.Contains(fieldText(missing.Data["err"]), "marker disk is full") {
		t.Errorf("missing: %+v", missing.Data)
	}
}

// at is a time field as text, whether it is a time or text already.
func at(value any) string {
	if t, ok := value.(time.Time); ok {
		return t.UTC().Format(time.RFC3339)
	}
	return fieldText(value)
}

// same compares a value of a record with the wanted one by its text, so that a
// number is the same whether the log keeps it as an int or a float.
func same(value, want any) bool { return fmt.Sprint(value) == fmt.Sprint(want) }

// number is a numeric value of a record.
func number(value any) (float64, bool) {
	switch n := value.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

// one fails unless exactly one record of the event was written, and returns it.
func one(t *testing.T, got *capturedEvents, event string) record {
	t.Helper()
	found := got.named(event)
	if len(found) != 1 {
		t.Fatalf("%d records of %s: %+v", len(found), event, found)
	}
	return found[0]
}

// triggerLate: a recurring prompt starts 90 seconds after it was due.
func triggerLate(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	revision := m.items["review"].definition.Revision
	m.tick(instant(t, "2026-12-21T09:01:30Z"))
	m.wantRuns("review@2026-12-21T09:00:00Z")
	triggered := one(t, got, "schedule.triggered")
	if triggered.Schedule != "review" || triggered.Run != "" || triggered.Data["kind"] != "recurring" || at(triggered.Data["due_at"]) != "2026-12-21T09:00:00Z" || !same(triggered.Data["late_s"], 90) || triggered.Data["revision"] != revision {
		t.Errorf("triggered: %+v %+v", triggered, triggered.Data)
	}
	names := eventNames(got.all())
	if started := strings.Index(strings.Join(names, " "), "run.started"); started >= 0 && started < strings.Index(strings.Join(names, " "), "schedule.triggered") {
		t.Errorf("run.started came before schedule.triggered: %v", names)
	}
}

// failRecurringRun: a file in place of the archive folder. The start fails
// once with run.not_started and schedule.suspended; its tries during the
// outage write nothing; the first run that is made resumes.
func failRecurringRun(t *testing.T, got *capturedEvents) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	archive := s.folder("archive")
	must(t, os.RemoveAll(archive))
	write(t, archive, "a file in place of the archive")
	due := instant(t, "2026-12-21T09:00:00Z")
	for i := 0; i < 3; i++ {
		m.scan(due.Add(time.Duration(i) * time.Second))
		m.tick(due.Add(time.Duration(i) * time.Second))
	}
	m.wantRuns()
	notStarted := one(t, got, "run.not_started")
	if notStarted.Schedule != "review" || notStarted.Data["trigger"] != "recurring" || notStarted.Data["reason"] != "error" {
		t.Errorf("not started: %+v %+v", notStarted, notStarted.Data)
	}
	if suspended := one(t, got, "schedule.suspended"); suspended.Data["reason"] != "run" {
		t.Errorf("suspended: %+v", suspended.Data)
	}
	one(t, got, "schedule.triggered")
	if resumed := got.named("schedule.resumed"); len(resumed) != 0 {
		t.Fatalf("resumed while no run could be made: %+v", resumed)
	}
	must(t, os.Remove(archive))
	must(t, os.Mkdir(archive, 0750))
	m.scan(due.Add(time.Minute))
	m.tick(due.Add(time.Minute))
	m.wantRuns("review@2026-12-21T09:00:00Z")
	one(t, got, "schedule.resumed")
}

// waitForOtherRun: two schedules are due in the same minute. The second waits,
// and says so once, although the dispatcher runs ten times.
func waitForOtherRun(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	m.add("first", quarterHourly, "Work")
	m.add("second", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	for i := 0; i < 10; i++ {
		m.tick(due.Add(time.Duration(i) * time.Second))
	}
	m.wantRuns("first@2026-12-21T09:00:00Z")
	waiting := one(t, got, "schedule.waiting")
	if waiting.Schedule != "second" || at(waiting.Data["due_at"]) != "2026-12-21T09:00:00Z" || waiting.Data["active_run"] != m.e.runs[0].ID {
		t.Errorf("waiting: %+v %+v", waiting, waiting.Data)
	}
}

// skipOverlap: a date passes while the previous run of the schedule works.
func skipOverlap(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	m.add("build", quarterHourly, "Work")
	started := instant(t, "2026-12-21T08:45:00Z")
	m.settle(started.Add(-5 * time.Minute))
	m.tick(started)
	m.tick(started.Add(15 * time.Minute))
	m.tick(started.Add(15*time.Minute + time.Second))
	skipped := one(t, got, "schedule.skipped")
	if skipped.Schedule != "build" || at(skipped.Data["due_at"]) != "2026-12-21T09:00:00Z" || skipped.Data["previous_run"] != m.e.runs[0].ID {
		t.Errorf("skipped: %+v %+v", skipped, skipped.Data)
	}
}

// scriptSchedule writes a schedule of type script.
func scriptSchedule(t *testing.T, m *manualScheduler, id, source string) {
	writeSchedule(t, m.root, id, scheduleFiles{Settings: []byte(settingsJSON(id, true, `{"type":"script"}`)), Prompt: []byte("Work"), Script: []byte(source)})
}

// evaluateNextRun: a script gives the next date. A daily schedule runs no
// script, so it has no record.
func evaluateNextRun(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	scriptSchedule(t, m, "adaptive", fridayScript)
	m.add("daily", dailyRule, "Work")
	m.settle(instant(t, "2026-12-18T08:00:00Z"))
	evaluated := one(t, got, "schedule.evaluated")
	if evaluated.Schedule != "adaptive" || evaluated.Data["for"] != "next_run" || at(evaluated.Data["next_at"]) != "2026-12-18T11:00:00Z" || evaluated.Data["used"] != true || evaluated.Data["revision"] != m.items["adaptive"].definition.Revision {
		t.Errorf("evaluated: %+v %+v", evaluated, evaluated.Data)
	}
	if took, ok := number(evaluated.Data["duration_ms"]); !ok || took < 0 {
		t.Errorf("duration_ms: %#v", evaluated.Data["duration_ms"])
	}
}

// evaluateStale: the schedule changed while its script ran, so the date is
// not used.
func evaluateStale(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	scriptSchedule(t, m, "adaptive", fridayScript)
	start := instant(t, "2026-12-18T08:00:00Z")
	m.scan(start)
	m.scan(start.Add(settleDelay))
	item := m.items["adaptive"]
	old, reference := item.definition, item.record.Pending
	m.add("adaptive", dailyRule, "Work")
	must(t, os.Remove(filepath.Join(m.root, "adaptive", scheduleScriptFile)))
	m.settle(start.Add(time.Minute))
	m.finishCalculation(old, reference, instant(t, "2026-12-18T11:00:00Z"), nil, time.Millisecond)
	evaluated := got.named("schedule.evaluated")
	if len(evaluated) != 1 || evaluated[0].Data["used"] != false {
		t.Fatalf("evaluated: %+v", evaluated)
	}
	m.wantNext("adaptive", "2026-12-18T09:00:00Z")
}

// failEvaluations: scripts that loop, throw, cannot be read or print no date
// block their schedule.
func failEvaluations(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	now := instant(t, "2026-12-18T08:00:00Z")
	codes := map[string]string{
		"loops":  "script_timeout",
		"throws": "script_error",
		"syntax": "script_syntax",
		"output": "script_output",
	}
	scriptSchedule(t, m, "loops", "while (true) {}")
	restoreTimeout := shortenScriptTimeout(t)
	m.settle(now)
	restoreTimeout()
	for id, source := range map[string]string{
		"throws": "throw new Error('no date today')",
		"syntax": "for (",
		"output": "console.log('tomorrow')",
	} {
		scriptSchedule(t, m, id, source)
	}
	m.settle(now.Add(time.Minute))
	failed := got.named("schedule.eval_failed")
	if len(failed) != len(codes) {
		t.Fatalf("%d records for %d failures: %+v", len(failed), len(codes), failed)
	}
	for _, r := range failed {
		if r.Data["code"] != codes[r.Schedule] || r.Data["effect"] != "blocked" || r.Data["for"] != "next_run" || r.Data["type"] != "script" || r.Data["revision"] != m.items[r.Schedule].definition.Revision {
			t.Errorf("%s: %+v", r.Schedule, r.Data)
		}
		if _, ok := r.Data["duration_ms"]; !ok {
			t.Errorf("%s has no duration_ms", r.Schedule)
		}
		m.wantState(r.Schedule, "blocked", now.Add(time.Minute))
	}
	m.settle(now.Add(5 * time.Minute))
	if again := got.named("schedule.eval_failed"); len(again) != len(codes) {
		t.Errorf("a blocked schedule failed again at a scan: %d records", len(again))
	}
}

// changeSchedules: added, edited, disabled, enabled and removed in the folder.
// A start with an unchanged folder changes nothing.
func changeSchedules(t *testing.T, got *capturedEvents) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	now := instant(t, "2026-12-21T08:00:00Z")
	step := func(change func()) {
		change()
		now = now.Add(time.Minute)
		m.settle(now)
	}
	step(func() { m.add("review", quarterHourly, "Work") })
	step(func() { m.add("review", quarterHourly, "Edited") })
	step(func() {
		writeSchedule(t, m.root, "review", filesFor(settingsJSON("review", false, quarterHourly), "Edited"))
	})
	step(func() {
		writeSchedule(t, m.root, "review", filesFor(settingsJSON("review", true, quarterHourly), "Edited"))
	})
	step(func() { m.add("other", dailyRule, "Work") })
	m.stop()
	m = manual(t, s)
	m.settle(now.Add(time.Minute))
	step(func() { must(t, os.RemoveAll(filepath.Join(m.root, "review"))) })
	var changes []string
	for _, r := range got.named("schedule.changed") {
		changes = append(changes, fmt.Sprint(r.Schedule, " ", r.Data["change"], " ", r.Data["type"]))
		if r.Data["change"] != "removed" && fieldText(r.Data["revision"]) == "" {
			t.Errorf("%s has no revision: %+v", r.Schedule, r.Data)
		}
	}
	want := "review added cron,review edited cron,review disabled cron,review enabled cron,other added daily,review removed cron"
	if strings.Join(changes, ",") != want {
		t.Errorf("changes:\n%s\nwant\n%s", strings.Join(changes, ","), want)
	}
}

// invalidSchedules: a broken settings.json and a loose file are named once,
// whatever the number of scans, and again when the problem changes.
func invalidSchedules(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	writeSchedule(t, m.root, "broken", filesFor("{ broken", "Work"))
	write(t, filepath.Join(m.root, "Notes.txt"), "not a schedule")
	now := instant(t, "2026-12-21T08:00:00Z")
	for i := 0; i < 5; i++ {
		m.scan(now.Add(time.Duration(i) * time.Second))
	}
	invalid := got.named("schedule.invalid")
	if len(invalid) != 2 {
		t.Fatalf("%d records for two problems in five scans: %+v", len(invalid), invalid)
	}
	files := map[string]bool{}
	for _, r := range invalid {
		files[fieldText(r.Data["file"])] = true
		if r.Data["code"] == "" {
			t.Errorf("no code: %+v", r.Data)
		}
	}
	if !files["broken/settings.json"] || !files["Notes.txt"] {
		t.Errorf("files: %v", files)
	}
	writeSchedule(t, m.root, "broken", filesFor(`{"version":1}`, "Work"))
	m.settle(now.Add(time.Minute))
	if again := got.named("schedule.invalid"); len(again) != 3 || again[2].Schedule != "broken" {
		t.Errorf("a changed problem: %+v", again)
	}
}

// unfinishedSave: as TestRecurringFilesStuckTransactionIsIsolated.
func unfinishedSave(t *testing.T, got *capturedEvents) {
	root := t.TempDir()
	files := filesFor(settingsJSON("Review", true, dailyRule), "Work")
	writeSchedule(t, root, "stuck", files)
	write(t, filepath.Join(root, "stuck", ".notes"), "new")
	stuck := filepath.Join(root, transactionsFolder, "stuck"+replacedSuffix)
	must(t, os.MkdirAll(filepath.Join(stuck, ".notes", "old"), 0750))
	must(t, recoverTransactions(root))
	unfinished := one(t, got, "schedule.save_unfinished")
	if unfinished.Schedule != "stuck" || unfinished.Data["folder"] != stuck {
		t.Errorf("unfinished: %+v %+v", unfinished, unfinished.Data)
	}
}

// repairState: as TestRecurringDispatchCrashBetweenRunAndCursor. The run is
// not repeated.
func repairState(t *testing.T, got *capturedEvents) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	before, err := os.ReadFile(m.store.path("review"))
	must(t, err)
	due := instant(t, "2026-12-21T09:00:00Z")
	m.tick(due)
	m.finishRun(m.e.runs[0], "done", due)
	id := m.e.runs[0].ID
	m.stop()
	must(t, os.WriteFile(m.store.path("review"), before, 0600))
	m = manual(t, s)
	m.scan(due.Add(time.Minute))
	m.calculateAll()
	m.tick(due.Add(time.Minute))
	m.wantRuns("review@2026-12-21T09:00:00Z")
	repaired := one(t, got, "schedule.state_repaired")
	if repaired.Schedule != "review" || repaired.Data["last_run"] != id {
		t.Errorf("repaired: %+v %+v", repaired, repaired.Data)
	}
}

// damagedState: as TestRecurringDispatchDamagedRecord. The others still run.
func damagedState(t *testing.T, got *capturedEvents) {
	s := recurringSettings(t, nil)
	m := manual(t, s)
	m.add("review", quarterHourly, "Work")
	m.add("healthy", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	m.stop()
	write(t, m.store.path("review"), "{broken")
	m = manual(t, s)
	due := instant(t, "2026-12-21T09:00:00Z")
	m.settle(due)
	m.tick(due)
	m.wantRuns("healthy@2026-12-21T09:00:00Z")
	damaged := one(t, got, "schedule.state_damaged")
	if damaged.Schedule != "review" || damaged.Data["file"] != m.store.path("review") {
		t.Errorf("damaged: %+v %+v", damaged, damaged.Data)
	}
}

// suspendForFolder: as TestRecurringDispatchOutage. Once suspended however
// many scans fail, and resumed when the folder is back.
func suspendForFolder(t *testing.T, got *capturedEvents) {
	m := manual(t, recurringSettings(t, nil))
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	away := m.root + ".away"
	must(t, os.Rename(m.root, away))
	for i := 0; i < 3; i++ {
		m.scan(due.Add(time.Duration(i) * time.Second))
		m.tick(due.Add(time.Duration(i) * time.Second))
	}
	if suspended := one(t, got, "schedule.suspended"); suspended.Data["reason"] != "folder" {
		t.Errorf("suspended: %+v", suspended.Data)
	}
	if len(got.named("schedule.resumed")) != 0 {
		t.Fatal("resumed while the folder is gone")
	}
	must(t, os.Rename(away, m.root))
	m.scan(due.Add(time.Minute))
	m.scan(due.Add(time.Minute + time.Second))
	resumed := one(t, got, "schedule.resumed")
	if seconds, ok := number(resumed.Data["suspended_s"]); !ok || seconds < 0 {
		t.Errorf("suspended_s: %#v", resumed.Data["suspended_s"])
	}
	m.tick(due.Add(time.Minute))
	m.wantRuns("review@2026-12-21T09:00:00Z")
}

// suspendForState: as TestRecurringDispatchStateCannotBeSaved. No record of
// resuming while the state still cannot be saved.
func suspendForState(t *testing.T, got *capturedEvents) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	m := manual(t, recurringSettings(t, nil))
	m.add("review", quarterHourly, "Work")
	m.settle(instant(t, "2026-12-21T08:50:00Z"))
	due := instant(t, "2026-12-21T09:00:00Z")
	must(t, os.Chmod(m.store.dir, 0500))
	defer os.Chmod(m.store.dir, 0750)
	m.tick(due)
	m.finishRun(m.e.runs[0], "done", due)
	for i := 1; i <= 3; i++ {
		m.scan(due.Add(time.Duration(i) * time.Minute))
		m.tick(due.Add(time.Duration(i) * time.Minute))
	}
	if suspended := one(t, got, "schedule.suspended"); suspended.Data["reason"] != "state" {
		t.Errorf("suspended: %+v", suspended.Data)
	}
	if resumed := got.named("schedule.resumed"); len(resumed) != 0 {
		t.Fatalf("resumed while the state cannot be saved: %+v", resumed)
	}
	must(t, os.Chmod(m.store.dir, 0750))
	m.scan(due.Add(21 * time.Minute))
	one(t, got, "schedule.resumed")
}

// The Schedules API.

var _ = addEventCases(
	eventCase{event: "schedule.evaluated", variant: "save", cause: evaluateSave},
	eventCase{event: "schedule.eval_failed", variant: "save_refused", cause: refuseSaves},
	eventCase{event: "schedule.changed", variant: "recalculated", cause: recalculateSchedule},
	eventCase{event: "schedule.save_failed", cause: failScheduleSave},
)

// scriptBody is the body of a request that saves an enabled script schedule.
func scriptBody(id, source string) string {
	return fmt.Sprintf(`{"id":%q,"prompt":"Work","settings":%s,"script":%q}`, id, settingsJSON(id, true, `{"type":"script"}`), source)
}

const tomorrowScript = `console.log(new Date(Date.parse(process.env.AFTER) + 86400000).toISOString())`

// evaluateSave: saving a script schedule runs its script once. A preview is
// not logged.
func evaluateSave(t *testing.T, got *capturedEvents) {
	c := apiFor(t, nil)
	preview := fmt.Sprintf(`{"timezone":"UTC","schedule":{"type":"script"},"script":%q,"count":2}`, tomorrowScript)
	c.want(c.send("POST", "/api/schedules/preview", preview), 200, "")
	if evaluated := got.named("schedule.evaluated"); len(evaluated) != 0 {
		t.Fatalf("a preview was logged: %+v", evaluated)
	}
	saved := c.want(c.send("POST", "/api/schedules", scriptBody("adaptive", tomorrowScript)), 201, "")
	evaluated := one(t, got, "schedule.evaluated")
	if evaluated.Schedule != "adaptive" || evaluated.Data["for"] != "save" || evaluated.Data["used"] != true || `"`+fieldText(evaluated.Data["revision"])+`"` != saved.Header().Get("ETag") {
		t.Errorf("evaluated: %+v %+v", evaluated, evaluated.Data)
	}
	if changed := got.named("schedule.changed"); len(changed) != 1 || changed[0].Data["change"] != "added" {
		t.Errorf("changed: %+v", changed)
	}
}

// refuseSaves: a script that throws and a cron rule without a date refuse the
// save; the old version stays.
func refuseSaves(t *testing.T, got *capturedEvents) {
	c := apiFor(t, nil)
	c.want(c.send("POST", "/api/schedules", scriptBody("adaptive", "throw new Error('no date today')")), 422, "script_error")
	c.want(c.send("POST", "/api/schedules", scheduleBody("never", settingsJSON("Never", true, `{"type":"cron","expression":"0 9 30 2 *"}`), "Work")), 422, "no_occurrence")
	failed := got.named("schedule.eval_failed")
	var codes []string
	for _, r := range failed {
		codes = append(codes, fmt.Sprint(r.Schedule, " ", r.Data["code"], " ", r.Data["type"]))
		if r.Data["for"] != "save" || r.Data["effect"] != "save_refused" {
			t.Errorf("%s: %+v", r.Schedule, r.Data)
		}
	}
	if strings.Join(codes, ",") != "adaptive script_error script,never no_occurrence cron" {
		t.Errorf("failed: %v", codes)
	}
	if changed := got.named("schedule.changed"); len(changed) != 0 {
		t.Errorf("a refused save changed a schedule: %+v", changed)
	}
}

// recalculateSchedule: a blocked schedule is calculated again from the page.
func recalculateSchedule(t *testing.T, got *capturedEvents) {
	c := apiFor(t, nil)
	tag := c.want(c.send("POST", "/api/schedules", scriptBody("adaptive", tomorrowScript)), 201, "").Header().Get("ETag")
	c.e.mu.Lock()
	item := c.e.recurring.items["adaptive"]
	c.e.recurring.update(item, item.record.recalculate(time.Now()).calculated(time.Time{}, scriptError("script_timeout", "Too slow.")))
	c.e.mu.Unlock()
	c.want(c.send("POST", "/api/schedules/adaptive/recalculate", "{}", "If-Match", tag), 200, "")
	var recalculated []record
	for _, r := range got.named("schedule.changed") {
		if r.Data["change"] == "recalculated" {
			recalculated = append(recalculated, r)
		}
	}
	if len(recalculated) != 1 || recalculated[0].Schedule != "adaptive" || `"`+fieldText(recalculated[0].Data["revision"])+`"` != tag || recalculated[0].Data["type"] != "script" {
		t.Errorf("recalculated: %+v", recalculated)
	}
}

// failScheduleSave: as TestRecurringAPIStorageFailure.
func failScheduleSave(t *testing.T, got *capturedEvents) {
	c := apiFor(t, nil)
	tag := c.want(c.send("POST", "/api/schedules", scheduleBody("review", settingsJSON("Review", true, farInterval), "Before")), 201, "").Header().Get("ETag")
	blocker := filepath.Join(c.root, transactionsFolder)
	must(t, os.RemoveAll(blocker))
	write(t, blocker, "")
	c.want(c.send("PUT", "/api/schedules/review", scheduleBody("review", settingsJSON("Review", true, farInterval), "After"), "If-Match", tag), 503, "storage_unavailable")
	failed := one(t, got, "schedule.save_failed")
	if failed.Schedule != "review" || !strings.Contains(fieldText(failed.Data["err"]), transactionsFolder) {
		t.Errorf("failed: %+v %+v", failed, failed.Data)
	}
	if requests := got.named("request.failed"); len(requests) != 0 {
		t.Errorf("a failed save is also a failed request: %+v", requests)
	}
}
