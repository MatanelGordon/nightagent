package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// feedRecord is a record as the log hands it on.
func feedRecord(event, run, step string, data fields) record {
	return record{Time: time.Date(2026, 1, 2, 1, 2, 3, 0, time.UTC), Event: event, Run: run, Step: step, Message: "a text with a prompt in it", Data: data}
}

func feedNamesOf(events []feedEvent) string {
	var names []string
	for _, e := range events {
		names = append(names, e.Event+":"+e.Status)
	}
	return strings.Join(names, " ")
}

func TestFeedMapsTheRegistry(t *testing.T) {
	f := newEventFeed()
	start := f.cursor()
	for _, r := range []record{
		feedRecord("run.started", "r1", "", fields{"steps": 2}),
		feedRecord("step.done", "r1", "1a-x.md", nil),
		feedRecord("step.failed", "r1", "2a-y.md", fields{"err": "a text of the harness"}),
		feedRecord("step.skipped", "r1", "3a-z.md", nil),
		feedRecord("step.not_started", "r1", "4a-z.md", nil),
		feedRecord("step.canceled", "r1", "5a-z.md", nil),
		feedRecord("step.waiting", "r1", "6a-z.md", fields{"retry_at": time.Date(2026, 1, 2, 2, 0, 0, 0, time.UTC)}),
		feedRecord("report.ready", "r1", "1a-x.md", nil),
		feedRecord("run.finished", "r1", "", fields{"done": 1, "failed": 1, "skipped": 1, "canceled": 1, "not_started": 1}),
		feedRecord("run.not_started", "", "", fields{"reason": "invalid_prompt"}),
		feedRecord("request.handled", "", "", nil), // not for a session
	} {
		f.take(r)
	}
	page, err := f.since(start, feedFilter{}, 50)
	must(t, err)
	want := "run_started:started step_finished:done step_finished:failed step_finished:skipped step_finished:not_started step_finished:canceled limit_hit:waiting report_ready:ready run_finished:finished start_failed:invalid_prompt"
	if got := feedNamesOf(page.events); got != want {
		t.Fatalf("events\n got: %s\nwant: %s", got, want)
	}
	views := fmt.Sprint(feedView(page.events[8]), feedView(page.events[6]))
	for _, part := range []string{"done:1", "failed:1", "retry_at:2026-01-02T02:00:00Z"} {
		if !strings.Contains(views, part) {
			t.Errorf("the views lack %s: %s", part, views)
		}
	}
	for _, e := range page.events {
		if text := fmt.Sprint(feedView(e)); strings.Contains(text, "a text") {
			t.Errorf("a view holds a text of the record: %s", text)
		}
	}
}

func TestFeedFilter(t *testing.T) {
	f := newEventFeed()
	start := f.cursor()
	f.take(feedRecord("step.done", "r1", "1a-x.md", nil))
	f.take(feedRecord("step.failed", "r1", "2a-y.md", nil))
	f.take(feedRecord("step.canceled", "r2", "1a-x.md", nil))
	f.take(feedRecord("step.started", "r2", "1a-x.md", nil)) // only for the resources
	f.take(feedRecord("step.folder_waiting", "r2", "1a-x.md", nil))
	f.take(feedRecord("step.folder_answered", "r2", "1a-x.md", nil))
	tests := []struct {
		filter feedFilter
		want   string
	}{
		{feedFilter{}, "step_finished:done step_finished:failed step_finished:canceled"},
		{feedFilter{names: []string{"step_done"}}, "step_finished:done"},
		{feedFilter{names: []string{"step_failed"}}, "step_finished:failed"},
		{feedFilter{names: []string{"step_finished"}, run: "r2"}, "step_finished:canceled"},
		{feedFilter{step: "1a-x.md", status: "done"}, "step_finished:done"},
		{feedFilter{names: []string{"run_finished"}}, ""},
		{feedFilter{names: []string{feedRunChanged}}, "run_changed:running run_changed:running run_changed:running"},
	}
	for _, test := range tests {
		page, err := f.since(start, test.filter, 50)
		must(t, err)
		if got := feedNamesOf(page.events); got != test.want {
			t.Errorf("%+v gave %q, want %q", test.filter, got, test.want)
		}
	}
}

// One end for each time a step runs, whatever the engine records afterwards.
func TestFeedTellsOneEnd(t *testing.T) {
	f := newEventFeed()
	start := f.cursor()
	for _, event := range []string{"step.started", "step.canceled", "step.failed", "report.ready", "step.skipped", "step.requeued", "step.started", "step.waiting", "step.done", "run.finished", "step.failed"} {
		f.take(feedRecord(event, "r1", "1a-x.md", nil))
	}
	page, err := f.since(start, feedFilter{}, 50)
	must(t, err)
	if got, want := feedNamesOf(page.events), "step_finished:canceled report_ready:ready limit_hit:waiting step_finished:done run_finished:finished"; got != want {
		t.Fatalf("events\n got: %s\nwant: %s", got, want)
	}
	f.take(feedRecord("run.finished", "r1", "", nil))
	f.take(feedRecord("run.started", "r2", "", nil))
	if len(f.ended) != 0 {
		t.Errorf("ends of an earlier run are kept: %v", f.ended)
	}
}

// The cursor goes past events that do not match, so that a quiet filter does
// not fall behind, and stops at the last event of a full page.
func TestFeedCursor(t *testing.T) {
	f := newEventFeed()
	start := f.cursor()
	for i := range 5 {
		f.take(feedRecord("step.done", "r1", fmt.Sprintf("%da-x.md", i), nil))
	}
	page, err := f.since(start, feedFilter{}, 2)
	must(t, err)
	if len(page.events) != 2 || !page.more || page.gap {
		t.Fatalf("first page: %+v", page)
	}
	page, err = f.since(page.cursor, feedFilter{}, 10)
	must(t, err)
	if len(page.events) != 3 || page.more || page.events[0].Step != "2a-x.md" || page.cursor != f.cursor() {
		t.Fatalf("second page: %+v", page)
	}
	page, err = f.since(start, feedFilter{run: "another"}, 10)
	must(t, err)
	if len(page.events) != 0 || page.cursor != f.cursor() {
		t.Fatalf("a filter that fits nothing: %+v", page)
	}
	for _, bad := range []string{"x", "12", f.boot + "-", f.boot + "-x", f.boot + "-999", "-1"} {
		if _, err = f.since(bad, feedFilter{}, 10); err == nil {
			t.Errorf("the cursor %q was accepted", bad)
		}
	}
}

// After a restart every event of the new process is new to a client with an old
// cursor, and it is told that some may be missing.
func TestFeedAfterARestart(t *testing.T) {
	before, after := newEventFeed(), newEventFeed()
	old := before.cursor()
	after.take(feedRecord("step.done", "r1", "1a-x.md", nil))
	page, err := after.since(old, feedFilter{}, 10)
	must(t, err)
	if !page.gap || len(page.events) != 1 || page.cursor != after.cursor() {
		t.Fatalf("page: %+v", page)
	}
}

func TestFeedOverrun(t *testing.T) {
	f := newEventFeed()
	start := f.cursor()
	for i := range feedKept + 10 {
		f.take(feedRecord("step.done", "r1", fmt.Sprintf("%d.md", i), nil))
	}
	page, err := f.since(start, feedFilter{}, 1)
	must(t, err)
	if !page.gap || page.events[0].Step != "10.md" {
		t.Fatalf("page: %+v", page)
	}
	page, err = f.since(page.cursor, feedFilter{}, feedKept)
	must(t, err)
	if page.gap || len(page.events) != feedKept-1 {
		t.Fatalf("the rest: gap %v, %d events", page.gap, len(page.events))
	}
}

func TestFeedWakesWaiters(t *testing.T) {
	f := newEventFeed()
	woken := f.changes()
	select {
	case <-woken:
		t.Fatal("woken before anything happened")
	default:
	}
	f.take(feedRecord("request.handled", "", "", nil))
	select {
	case <-woken:
		t.Fatal("woken by an event that is not for sessions")
	default:
	}
	f.take(feedRecord("step.done", "r1", "1a-x.md", nil))
	select {
	case <-woken:
	default:
		t.Fatal("not woken")
	}
}

// forgetEnds lets the runs of a test end again. All tests share one feed, and
// a test that is repeated has the same runs, which the service never has.
func forgetEnds() {
	events.feed.mu.Lock()
	defer events.feed.mu.Unlock()
	clear(events.feed.ended)
	clear(events.feed.over)
}

// What the log writes reaches the feed at any level, and folded events too.
func TestFeedTapsTheLog(t *testing.T) {
	forgetEnds()
	start := events.feed.cursor()
	events.mu.Lock()
	level := events.level
	events.level = "error"
	events.mu.Unlock()
	t.Cleanup(func() { events.mu.Lock(); events.level = level; events.mu.Unlock() })
	events.emit(runPaused, where{Run: "tap-1"}, "paused", nil)
	events.emit(stepCanceled, where{Run: "tap-1", Step: "1a-x.md"}, "canceled", fields{"was": "queued"})
	page, err := events.feed.since(start, feedFilter{run: "tap-1"}, 10)
	must(t, err)
	if got := feedNamesOf(page.events); got != "step_finished:canceled" {
		t.Fatalf("events: %s", got)
	}
}

func TestFeedNamesAreComplete(t *testing.T) {
	for event, kind := range feedKinds {
		if eventNamed(event) == nil {
			t.Errorf("%s is not in the registry", event)
		}
		if kind.event != feedRunChanged && !slices.Contains(feedNames, kind.event) {
			t.Errorf("%s has no public name", kind.event)
		}
	}
}

// A rerun can start behind a run that goes on. A step of that run whose end was
// told does not end again.
func TestFeedKeepsEndsOfOtherRuns(t *testing.T) {
	f := newEventFeed()
	f.take(feedRecord("step.not_started", "r1", "2a-y.md", nil))
	start := f.cursor()
	f.take(feedRecord("run.started", "r2", "", nil))
	f.take(feedRecord("step.skipped", "r1", "2a-y.md", nil))
	page, err := f.since(start, feedFilter{}, 50)
	must(t, err)
	if got := feedNamesOf(page.events); got != "run_started:started" && got != "run_started:running" {
		t.Errorf("events: %s", got)
	}
}
