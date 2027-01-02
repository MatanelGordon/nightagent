package main

import (
	"errors"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// registeredEvents are sections 1 to 8 of events.md: name, level,
// "folds" when it folds, then its fields, with ? when optional. The err of every
// warn and error is not listed.
const registeredEvents = `service.started info version mode address previous_stop runs
service.stopped info mode reason uptime_s
service.failed error phase
server.problem error folds
request.failed error folds method path status
request.handled debug method path status duration_ms
login.refused warn folds address
settings.changed info changes restart_required
settings.key_removed warn key source name?
run.started info trigger steps chains joins? stop_at? cutoff_at? rerun_of?
run.nothing_to_start info trigger waiting?
run.not_started warn trigger reason file? leftover?
run.finished info done failed skipped canceled not_started moved? duration_s
run.paused info
run.resumed info
run.recovered warn steps? reports?
run.state_failed error folds file
run.overview_failed warn folds file
step.started info chain attempt harness model? resuming note? source?
step.done info duration_s attempts waits commits? files_changed? answer_bytes source?
step.waiting warn exit_code? waits retry_at source?
step.retrying warn phase git? exit_code? failures max_retries retry_at last_lines? source?
step.failed error cause phase? git? exit_code? attempts waits duration_s answer_saved last_lines? source?
step.skipped info chain because reason? requires_success? source?
step.not_started warn chain stop_at source?
step.canceled info was source?
step.answer_not_saved warn file source?
step.requeued info action leftover? source?
step.interrupted warn attempt source?
step.session_lost warn harness source?
step.diff_failed warn command
step.log_failed warn file lost_lines source?
step.log_full warn limit_mb source?
worktree.created info chain repo branch path
worktree.cleaned info removed
worktree.kept warn count kept
git.command debug command duration_ms ok
prompt.saved info file source? was? created bytes
prompt.deleted info file source?
prompt.reordered info first second source?
prompt.save_failed error file action source?
prompt.kept warn file why source?
report.ready info duration_s calls prompt_tokens? completion_tokens? model estimated_tokens
report.failed warn folds retry_at calls status?
report.incomplete warn missing
report.requeued info
model.called debug endpoint status? duration_ms prompt_tokens? completion_tokens? purpose
model.test_passed info model duration_ms
model.test_failed warn model status? duration_ms
harness.test_passed info harness duration_ms
harness.test_failed warn harness exit_code? last_lines? duration_ms
chat.answered info calls prompt_tokens completion_tokens duration_ms
chat.failed warn status? kind
schedule.triggered info kind due_at late_s revision?
schedule.waiting info due_at active_run
schedule.missed warn due_at last_record_at
schedule.skipped info due_at previous_run
schedule.evaluated info for next_at duration_ms revision used
schedule.eval_failed error for effect code type revision duration_ms?
schedule.changed info change revision type
schedule.invalid warn code file?
schedule.save_failed error
schedule.save_unfinished warn folder
schedule.state_repaired warn last_run
schedule.state_damaged error file
schedule.state_failed error folds file
schedule.suspended error reason
schedule.resumed info suspended_s
schedule.unavailable error
log.removed info kind files bytes because
log.remove_failed warn kind files paths
log.write_failed error file
log.write_resumed warn missed since_at`

// baseRegisteredEvents is how many lines registeredEvents has. A later feature
// registers its lines with registerEventLines instead, so a line lost from the
// table still fails.
const baseRegisteredEvents = 72

// moreRegisteredEvents are the lines of later features, in the format of
// registeredEvents, from their own test files.
var moreRegisteredEvents []string

// registerEventLines adds lines to the table of TestEventRegistry, as
// var _ = registerEventLines("history.removed info runs files bytes keep_days").
func registerEventLines(lines ...string) bool {
	moreRegisteredEvents = append(moreRegisteredEvents, lines...)
	return true
}

// retiredEventAreas are the areas that only retired events have.
var retiredEventAreas = []string{"worktree", "git"}

// causeHints are the events whose hint depends on one field, with every value of it.
var causeHints = map[string][]string{
	"run.not_started":      {"reason=run_active", "reason=hours_closed", "reason=invalid_prompt", "reason=error"},
	"step.failed":          {"cause=attempt", "cause=stop_time", "cause=cutoff", "cause=result_not_saved"},
	"schedule.eval_failed": {"code=script_timeout", "code=script_limit", "code=script_error", "code=script_syntax", "code=script_output", "code=no_occurrence", "code=runtime_unavailable", "code=calculation_failed"},
}

func TestEventRegistry(t *testing.T) {
	base := strings.Split(registeredEvents, "\n")
	if len(base) != baseRegisteredEvents {
		t.Fatalf("registeredEvents has %d lines, want %d: register a new event with registerEventLines", len(base), baseRegisteredEvents)
	}
	want := map[string]string{}
	wantFolding := 0
	for _, line := range append(base, moreRegisteredEvents...) {
		name, _, _ := strings.Cut(line, " ")
		if _, twice := want[name]; twice {
			t.Errorf("%s is in the table twice", name)
		}
		want[name] = line
		if slices.Contains(strings.Fields(line), "folds") {
			wantFolding++
		}
	}
	if len(want) != len(eventList) {
		t.Fatalf("%d events in the table and %d in the registry", len(want), len(eventList))
	}
	name := regexp.MustCompile(`^([a-z]+)\.[a-z_]+$`)
	seen := map[string]bool{}
	folding := 0
	for _, d := range eventList {
		if seen[d.Name] {
			t.Errorf("%s is defined twice", d.Name)
		}
		seen[d.Name] = true
		parts := name.FindStringSubmatch(d.Name)
		if parts == nil || !slices.Contains(eventAreas, parts[1]) && !(d.Retired && slices.Contains(retiredEventAreas, parts[1])) {
			t.Errorf("%s is not area.word with a known area", d.Name)
		}
		if !slices.Contains(logLevels, d.Level) {
			t.Errorf("%s has the level %q", d.Name, d.Level)
		}
		if d.Meaning == "" {
			t.Errorf("%s has no meaning", d.Name)
		}
		if d.Folds {
			folding++
		}
		if got := registryLine(d); got != want[d.Name] {
			t.Errorf("the registry says\n  %s\nevents.md says\n  %s", got, want[d.Name])
		}
		for _, f := range d.Fields {
			if f.Meaning == "" {
				t.Errorf("%s.%s has no meaning", d.Name, f.Name)
			}
		}
		if d.Level != "warn" && d.Level != "error" {
			continue
		}
		if !d.has("err") || d.Fields[slices.IndexFunc(d.Fields, func(f fieldDef) bool { return f.Name == "err" })].Optional {
			t.Errorf("%s has no err", d.Name)
		}
		causes := causeHints[d.Name]
		var keys []string
		for key, text := range d.Hints {
			if text != "" {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		sorted := slices.Clone(causes)
		sort.Strings(sorted)
		if !slices.Equal(keys, sorted) || causes == nil && d.Hint == "" {
			t.Errorf("%s has the hint %q and the hints %v", d.Name, d.Hint, keys)
		}
	}
	if folding != wantFolding {
		t.Errorf("%d events fold, and the table says %d", folding, wantFolding)
	}
}

// registryLine writes an entry the way registeredEvents does.
func registryLine(d *eventDef) string {
	words := []string{d.Name, d.Level}
	if d.Folds {
		words = append(words, "folds")
	}
	for _, f := range d.Fields {
		if f.Name == "err" && (d.Level == "warn" || d.Level == "error") {
			continue
		}
		words = append(words, f.Name+map[bool]string{true: "?"}[f.Optional])
	}
	return strings.Join(words, " ")
}

func TestFoldKey(t *testing.T) {
	at := where{Run: "2026-12-18_1700", Step: "02a-refactor.md", Schedule: "nightly"}
	data := fields{"err": "KV cache full", "status": 500, "retry_at": "2026-12-18T17:05:00Z", "calls": 3}
	key := reportFailed.foldKey(at, data)
	changed := func(f func(at *where, data fields)) string {
		other, more := at, fields{}
		for k, v := range data {
			more[k] = v
		}
		f(&other, more)
		return reportFailed.foldKey(other, more)
	}
	for name, change := range map[string]func(*where, fields){
		"run":      func(at *where, _ fields) { at.Run = "2026-12-19_1700" },
		"step":     func(at *where, _ fields) { at.Step = "03a-tests.md" },
		"schedule": func(at *where, _ fields) { at.Schedule = "weekly" },
		"err":      func(_ *where, data fields) { data["err"] = "connection refused" },
		"cause":    func(_ *where, data fields) { data["status"] = 502 },
		"no cause": func(_ *where, data fields) { delete(data, "status") },
	} {
		if changed(change) == key {
			t.Errorf("another %s gives the same key", name)
		}
	}
	for name, change := range map[string]func(*where, fields){
		"another field":     func(_ *where, data fields) { data["calls"] = 4; data["retry_at"] = "2026-12-18T17:10:00Z" },
		"err as a value":    func(_ *where, data fields) { data["err"] = errors.New("KV cache full") },
		"cause as its text": func(_ *where, data fields) { data["status"] = "500" },
	} {
		if changed(change) != key {
			t.Errorf("%s gives another key", name)
		}
	}
	if requestFailed.foldKey(at, data) == key {
		t.Error("another event gives the same key")
	}
	for _, d := range []*eventDef{uiError, uiNotice} {
		first := fields{"err": "the page failed", "page": "#runs", "detail": "while loading"}
		otherPage := fields{"err": "the page failed", "page": "#settings", "detail": "while loading"}
		otherDetail := fields{"err": "the page failed", "page": "#runs", "detail": "after loading"}
		if d.foldKey(where{}, first) == d.foldKey(where{}, otherPage) {
			t.Errorf("%s folds the same error from another page", d.Name)
		}
		if d.foldKey(where{}, first) != d.foldKey(where{}, otherDetail) {
			t.Errorf("%s uses detail as a folding cause", d.Name)
		}
	}
	for _, d := range eventList {
		causes := 0
		for _, f := range d.Fields {
			if f.Cause {
				causes++
			}
			if f.Name == "page" && !strings.HasPrefix(d.Name, "ui.") {
				t.Errorf("%s has a page field outside the UI area", d.Name)
			}
		}
		if d.Folds && d.Name != "server.problem" && causes == 0 {
			t.Errorf("%s folds without a field that names its cause", d.Name)
		}
	}
}

// recordingTB is a test that only remembers what it was told.
type recordingTB struct {
	testing.TB
	errors   []string
	cleanups []func()
}

func (r *recordingTB) Helper()                        {}
func (r *recordingTB) Cleanup(f func())               { r.cleanups = append(r.cleanups, f) }
func (r *recordingTB) Errorf(format string, a ...any) { r.errors = append(r.errors, format) }
func (r *recordingTB) finish() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
}

func TestCaptureEvents(t *testing.T) {
	outer := captureEvents(t)
	inner := &recordingTB{TB: t}
	got := captureEvents(inner)
	events.emit(modelCalled, where{}, "One call", fields{"endpoint": "/v1/chat/completions", "duration_ms": 12, "purpose": "test"})
	events.emit(runPaused, where{Run: "r"}, "Paused", fields{"colour": "red"})
	events.emit(stepCanceled, where{Run: "r", Step: "s"}, "Canceled", nil)
	events.emit(stepWaiting, where{Run: "r", Step: "s"}, "Waits", fields{"waits": 1, "retry_at": time.Now()})
	inner.finish()
	if names := recordNames(got.all()); names != "model.called run.paused step.canceled step.waiting" {
		t.Fatalf("captured %s", names)
	}
	if len(got.named("step.waiting")) != 1 || got.named("run.paused")[0].Run != "r" {
		t.Fatal("named gives other records")
	}
	problems := strings.Join(got.problems, "\n")
	for _, want := range []string{"run.paused has the field colour", "step.canceled lacks the field was", "step.waiting lacks the field err", "step.waiting is a warn without err"} {
		if !strings.Contains(problems, want) {
			t.Errorf("no problem %q in\n%s", want, problems)
		}
	}
	if len(inner.errors) != 4 || strings.Contains(problems, "model.called") {
		t.Errorf("reported %d problems:\n%s", len(inner.errors), problems)
	}
	// The outer capture saw them too, and stops at the end of this test without them.
	outer.mu.Lock()
	outer.problems = nil
	outer.mu.Unlock()
	if len(outer.all()) != 4 {
		t.Errorf("the outer capture has %d records", len(outer.all()))
	}
	events.emit(reportRequeued, where{Run: "r", Step: "s"}, "Requeued", nil)
	if len(got.all()) != 4 || len(outer.all()) != 5 {
		t.Error("a finished capture still gets records")
	}
	if _, ok := outer.waitFor("report.requeued", time.Second); !ok {
		t.Error("waitFor missed a record")
	}
	if _, ok := outer.waitFor("report.ready", 50*time.Millisecond); ok {
		t.Error("waitFor found a record that was never written")
	}
}

func recordNames(records []record) string {
	var names []string
	for _, r := range records {
		names = append(names, r.Event)
	}
	return strings.Join(names, " ")
}

func TestWantFolds(t *testing.T) {
	got := captureEvents(t)
	for i := 0; i < 3; i++ {
		events.emit(requestFailed, where{}, "A request failed", fields{"method": "GET", "path": "/api/prompts", "status": 500, "err": errors.New("inbox is a file")})
	}
	wantFolds(t, got.named("request.failed"))
	check := &recordingTB{TB: t}
	events.emit(requestFailed, where{}, "A request failed", fields{"method": "GET", "path": "/api/prompts", "status": 404, "err": "inbox is a file"})
	wantFolds(check, got.named("request.failed"))
	wantFolds(check, got.named("request.failed")[:1])
	if len(check.errors) != 2 {
		t.Errorf("wantFolds reported %d problems, want 2", len(check.errors))
	}
}

// TestEventJournal: until the log writes files, a record goes to the journal as
// one line, at the level of the settings, and every record reaches seen.
func TestEventJournal(t *testing.T) {
	var journal strings.Builder
	l := newEventLog(&journal)
	at := time.Date(2026, 12, 18, 17, 4, 5, 123000000, time.UTC)
	l.now = func() time.Time { return at }
	var seen []record
	l.seen = func(r record) { seen = append(seen, r) }
	l.emit(stepFailed, where{Run: "2026-12-18_1700", Step: "02a-refactor.md"}, "02a-refactor failed after 4 attempts", fields{"cause": "attempt", "exit_code": 1, "err": errors.New("tests failed")})
	l.emit(modelCalled, where{}, "One call", fields{"purpose": "test"})
	want := `ERROR step.failed run=2026-12-18_1700 step=02a-refactor.md 02a-refactor failed after 4 attempts · cause=attempt exit_code=1 err="tests failed"` + "\n"
	if journal.String() != want {
		t.Fatalf("journal:\n%s\nwant:\n%s", journal.String(), want)
	}
	if len(seen) != 2 || seen[1].Level != "debug" || !seen[0].Time.Equal(at) || seen[0].Data["err"] != "tests failed" || !strings.HasPrefix(seen[0].Src, "events_test.go:") || seen[0].def != stepFailed {
		t.Fatalf("seen: %+v", seen)
	}
	s := testSettings(t, func(c config) { c["logs"]["level"] = "error" })
	if previous := l.open(s); previous.Stop != "none" {
		t.Errorf("the last stop was %q", previous.Stop)
	}
	journal.Reset()
	l.emit(stepWaiting, where{}, "Waits", fields{"err": "limit"})
	l.emit(serviceStarted, where{}, "NightAgent 0.1.1 listening on 127.0.0.1:8080", fields{"mode": "serve"})
	s.values["logs"]["level"] = "debug"
	l.configure(s)
	l.emit(modelCalled, where{}, "One call", fields{"purpose": "test"})
	l.tick(at)
	l.close(serviceStopped, "NightAgent stopped", fields{"reason": "signal"})
	l.close(serviceStopped, "NightAgent stopped", fields{"reason": "signal"})
	if got := journal.String(); got != "INFO service.started NightAgent 0.1.1 listening on 127.0.0.1:8080 · mode=serve\nDEBUG model.called One call · purpose=test\nINFO service.stopped NightAgent stopped · reason=signal\n" {
		t.Fatalf("journal:\n%s", got)
	}
	if h := l.health(); !h.Writable {
		t.Errorf("health: %+v", h)
	}
	// Values of other kinds stay readable on one line.
	journal.Reset()
	l.emit(worktreeKept, where{Schedule: "weekly review"}, "Kept", fields{"count": 2, "kept": []map[string]string{{"path": "/w/a"}}, "err": "dirty", "since": at, "extra": nil})
	if got := journal.String(); got != `WARN worktree.kept schedule="weekly review" Kept · count=2 kept="[{\"path\":\"/w/a\"}]" err=dirty extra="" since=2026-12-18T17:04:05.123Z`+"\n" {
		t.Fatalf("journal:\n%s", got)
	}
}

// The scrubber of the log hides the secrets of the settings, also earlier ones,
// and the values of variables whose names look secret.
func TestEventLogScrubber(t *testing.T) {
	t.Setenv("SERVICE_API_TOKEN", "env-secret-value")
	t.Setenv("SHORT_TOKEN", "seven77")
	t.Setenv("PLAIN_NAME", "not-a-secret-at-all")
	l := newEventLog(io.Discard)
	s := testSettings(t, func(c config) {
		c["report"]["token"] = "old-token"
		c["server"]["username"] = "night"
		c["server"]["password"] = "abc"
	})
	l.open(s)
	s.values["report"]["token"] = "new-token"
	l.configure(s)
	got := l.scrubber().line("old-token new-token abc env-secret-value seven77 not-a-secret-at-all")
	if got != "[hidden] [hidden] abc [hidden] seven77 not-a-secret-at-all" {
		t.Fatalf("scrubbed: %q", got)
	}
	if got := newScrubber([]string{"secret", "secret-and-more", ""}).line("a secret-and-more secret"); got != "a [hidden] [hidden]" {
		t.Fatalf("a longer secret: %q", got)
	}
	for _, c := range []struct {
		text  string
		limit int
		want  string
	}{{"abcdef", 3, "ab…"}, {"abc", 3, "abc"}, {"äöüß", 2, "ä…"}, {"abc", 0, ""}} {
		if got := cutText(c.text, c.limit); got != c.want {
			t.Errorf("cutText(%q, %d) = %q", c.text, c.limit, got)
		}
	}
}

// A case of section 3 of tests.md, run by TestEveryEvent, and an example for
// the cases of the other events.
var _ = addEventCases(eventCase{event: "service.stopped", variant: "close", cause: func(t *testing.T, got *capturedEvents) {
	engineFor(t, testSettings(t, nil)).close()
	if stopped := got.named("service.stopped"); len(stopped) != 1 || stopped[0].Data["reason"] != "finished" || stopped[0].Data["mode"] != "run-now" {
		t.Errorf("stopped: %+v", stopped)
	}
}})
