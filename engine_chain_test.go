package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// chainEngine has the owner's working hours, 00:00 to 07:30 on every day, and
// no loop: a test ticks it. Files do not run by their names unless change says so.
func chainEngine(t *testing.T, change func(config)) (*engine, *settings) {
	t.Helper()
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["schedule"]["days"] = everyDay
		c["schedule"]["start"] = "00:00"
		c["schedule"]["stop_after"] = "07:30"
		if change != nil {
			change(c)
		}
	})
	return idleEngine(t, s), s
}

// saturday is 2026-12-26, a Saturday, at that time in the timezone of the settings.
func saturday(s *settings, clock string) time.Time {
	at, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-26 "+clock, s.zone)
	return at
}

// chainTick is one tick of the rule that starts the chain.
func chainTick(e *engine, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dispatchChain(now)
}

// addToChain puts a prompt of its own chain into the chain.
func addToChain(t *testing.T, e *engine, n int, name string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	withQueue(t, e, queuedPrompt(n, name, fmt.Sprintf("c%d", n), "upload", "", "Work of "+name))
}

// endRun ends the newest run as a run whose steps are done.
func endRun(t *testing.T, e *engine, now time.Time) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.runs[0]
	for _, p := range r.Steps {
		transition(r, p, change{state: "done"}, now)
	}
	r.Finished = now
	must(t, e.persist(r))
}

// wantChainRuns checks how many runs there are, and that the newest one took
// these prompts of the chain.
func wantChainRuns(t *testing.T, e *engine, runs int, newest ...string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.runs) != runs {
		t.Fatalf("%d runs, want %d", len(e.runs), runs)
	}
	if len(newest) == 0 {
		return
	}
	var took []string
	for _, p := range e.runs[0].Steps {
		took = append(took, p.Name)
	}
	if e.runs[0].Trigger != "schedule" || fmt.Sprint(took) != fmt.Sprint(newest) {
		t.Fatalf("the newest run (%s) took %v, want %v", e.runs[0].Trigger, took, newest)
	}
}

// sameInstant says whether two times of an answer are the same moment.
func sameInstant(a, b any) bool {
	first, errA := time.Parse(time.RFC3339, fieldText(a))
	second, errB := time.Parse(time.RFC3339, fieldText(b))
	return errA == nil && errB == nil && first.Equal(second)
}

// whenOf is what the chain says about each of its prompts at now, by name, in
// the words of GET /api/queue. The API asks the real clock, and the working
// hours of a test are not those of the day on which it runs, so a test that
// has hours of its own passes its own clock.
func whenOf(t *testing.T, e *engine, now time.Time) map[string]map[string]any {
	t.Helper()
	e.mu.Lock()
	q := cloneQueue(e.queue)
	e.mu.Unlock()
	labels, facts := queueLabels(q), e.chainFacts(q, now)
	names := make(map[string]string, len(q.Entries))
	for _, entry := range q.Entries {
		names[entry.ID] = labels[entry.ID] + " " + entry.Name
	}
	found := map[string]map[string]any{}
	for _, entry := range q.Entries {
		encoded, err := json.Marshal(facts.when(entry, names))
		must(t, err)
		said := map[string]any{}
		must(t, json.Unmarshal(encoded, &said))
		found[entry.Name] = said
	}
	return found
}

// apiWhen is what GET /api/queue says about each prompt of the chain, by name.
// It asks the real clock: only for working hours that are open all day, that
// are closed around now, or that never come.
func apiWhen(t *testing.T, e *engine) map[string]map[string]any {
	t.Helper()
	found := map[string]map[string]any{}
	for _, raw := range queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["entries"].([]any) {
		entry := raw.(map[string]any)
		found[entry["name"].(string)] = entry["when"].(map[string]any)
	}
	return found
}

// TestChainOwnersNight is the case the owner described: working hours from
// 00:00 to 07:30 on every day. On Saturday at 00:01 a prompt is added, and it
// starts at the next tick, not a day later.
func TestChainOwnersNight(t *testing.T) {
	e, s := chainEngine(t, nil)
	chainTick(e, saturday(s, "00:00:00"))
	wantChainRuns(t, e, 0)

	addToChain(t, e, 1, "tonight.md")
	chainTick(e, saturday(s, "00:01:00"))
	wantChainRuns(t, e, 1, "tonight.md")
	if stop := e.runs[0].Stop; !stop.Equal(saturday(s, "07:30:00")) {
		t.Errorf("the run stops at %s, want the end of the working hours", stop)
	}
	if len(e.queue.Entries) != 0 {
		t.Errorf("the chain still holds %+v", e.queue.Entries)
	}
}

// TestChainStartsAfterTheRun: a prompt added during a run starts right after it.
func TestChainStartsAfterTheRun(t *testing.T) {
	e, s := chainEngine(t, nil)
	addToChain(t, e, 1, "first.md")
	chainTick(e, saturday(s, "00:01:00"))
	wantChainRuns(t, e, 1, "first.md")

	addToChain(t, e, 2, "second.md")
	for i := range 3 {
		chainTick(e, saturday(s, "00:02:00").Add(time.Duration(i)*time.Second))
	}
	wantChainRuns(t, e, 1, "first.md")
	if len(e.runs[0].Steps) != 1 {
		t.Fatal("the prompt was appended to the run that is active")
	}

	endRun(t, e, saturday(s, "00:10:00"))
	chainTick(e, saturday(s, "00:10:00"))
	wantChainRuns(t, e, 2, "second.md")
}

func TestChainRule(t *testing.T) {
	t.Run("outside the hours it starts when they open", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "late.md")
		chainTick(e, saturday(s, "07:30:00"))
		chainTick(e, saturday(s, "23:59:59"))
		wantChainRuns(t, e, 0)
		chainTick(e, saturday(s, "00:00:00").AddDate(0, 0, 1))
		wantChainRuns(t, e, 1, "late.md")
	})

	t.Run("hours that close during a run", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "first.md")
		chainTick(e, saturday(s, "07:29:00"))
		addToChain(t, e, 2, "second.md")
		endRun(t, e, saturday(s, "07:31:00"))
		chainTick(e, saturday(s, "07:31:00"))
		wantChainRuns(t, e, 1, "first.md")
		chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
		wantChainRuns(t, e, 2, "second.md")
	})

	t.Run("a paused run keeps its place", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "first.md")
		chainTick(e, saturday(s, "00:01:00"))
		e.runs[0].Paused = true
		addToChain(t, e, 2, "second.md")
		e.mu.Lock()
		e.dispatch(saturday(s, "00:02:00"))
		e.mu.Unlock()
		wantChainRuns(t, e, 1, "first.md")
	})

	t.Run("a run that a person stops lets the chain go on", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "first.md")
		chainTick(e, saturday(s, "00:01:00"))
		addToChain(t, e, 2, "second.md")
		e.mu.Lock()
		r := e.runs[0]
		r.Paused = true // No step launches in this test.
		must(t, e.control(r, r.Steps[0], "cancel"))
		e.dispatch(saturday(s, "00:02:00"))
		e.mu.Unlock()
		wantChainRuns(t, e, 2, "second.md")
		if e.runs[1].Steps[0].Status != "canceled" || e.runs[1].Finished.IsZero() {
			t.Fatalf("the stopped run: %+v", e.runs[1].Steps[0])
		}
		e.runs[0].Paused = true
	})

	t.Run("a wait for the usage limit holds the chain until the cutoff", func(t *testing.T) {
		e, s := chainEngine(t, func(c config) { c["budget"]["cutoff"] = "06:00" })
		addToChain(t, e, 1, "first.md")
		chainTick(e, saturday(s, "00:01:00"))
		addToChain(t, e, 2, "second.md")
		e.mu.Lock()
		r := e.runs[0]
		p := r.Steps[0]
		p.Status, p.Attempts, p.Next = "waiting_for_budget", 1, saturday(s, "07:00:00")
		e.dispatch(saturday(s, "05:59:59"))
		waiting := len(e.runs) == 1 && r.Finished.IsZero()
		e.dispatch(saturday(s, "06:00:00"))
		e.runs[0].Paused = true
		e.mu.Unlock()
		if !waiting {
			t.Fatal("the chain did not wait behind the usage limit")
		}
		wantChainRuns(t, e, 2, "second.md")
		if p.Status != "failed" {
			t.Fatalf("the step that waited is %s", p.Status)
		}
	})

	t.Run("a restart inside the hours just goes on", func(t *testing.T) {
		got := captureEvents(t)
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "waiting.md")
		e.close()
		again := idleEngine(t, s)
		again.noteMissedHours(saturday(s, "07:00:00").AddDate(0, 0, -3), saturday(s, "03:00:00"))
		chainTick(again, saturday(s, "03:00:00"))
		wantChainRuns(t, again, 1, "waiting.md")
		if missed := got.named("schedule.missed"); len(missed) != 0 || again.missed != nil {
			t.Fatalf("missed inside the working hours: %+v", missed)
		}
	})

	t.Run("two starts in the same tick make one run", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "once.md")
		now := saturday(s, "00:01:00")
		e.mu.Lock()
		_, err := e.trigger("manual", now)
		e.dispatchChain(now)
		e.mu.Unlock()
		must(t, err)
		if len(e.runs) != 1 || e.runs[0].Trigger != "manual" {
			t.Fatalf("runs: %+v", e.runs)
		}
		addToChain(t, e, 2, "twice.md")
		if status, answer := postRuns(t, e, ""); status != http.StatusConflict || answer["code"] != "run_active" {
			t.Fatalf("Run now beside the run answered %d %v", status, answer)
		}
	})

	t.Run("changed hours count at the next tick", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "waiting.md")
		chainTick(e, saturday(s, "08:00:00"))
		wantChainRuns(t, e, 0)
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/settings", `{"schedule":{"stop_after":"09:00"}}`), http.StatusOK, "")
		chainTick(e, saturday(e.s, "08:00:01"))
		wantChainRuns(t, e, 1, "waiting.md")
	})

	t.Run("no weekday, no start", func(t *testing.T) {
		e, s := chainEngine(t, func(c config) { c["schedule"]["days"] = []string{} })
		addToChain(t, e, 1, "waiting.md")
		chainTick(e, saturday(s, "00:01:00"))
		wantChainRuns(t, e, 0)
	})
}

// TestChainFailedStart: a start that fails is tried again when the chain
// changed or after chainRetry, and the log has one record of it.
func TestChainFailedStart(t *testing.T) {
	got := captureEvents(t)
	e, s := chainEngine(t, nil)
	chainTick(e, saturday(s, "00:00:00"))
	addToChain(t, e, 1, "first.md")
	copied := filepath.Join(queueDir(s), e.queue.Entries[0].ID, "prompt.md")
	must(t, os.Rename(copied, copied+".away"))
	failed := saturday(s, "00:01:00")
	for i := range 20 {
		chainTick(e, failed.Add(time.Duration(i)*time.Second))
	}
	wantChainRuns(t, e, 0)
	if refused, tried := got.named("run.not_started"), got.named("schedule.triggered"); len(refused) != 1 || len(tried) != 2 {
		t.Fatalf("%d records of the failed start and %d of a start, want 1 and 2", len(refused), len(tried))
	}
	e.mu.Lock()
	retry := e.retryAt(failed.Add(time.Minute))
	e.mu.Unlock()
	if !retry.Equal(failed.Add(chainRetry)) {
		t.Fatalf("it is tried again at %s, want %s", retry, failed.Add(chainRetry))
	}

	// After the pause it is tried again, quietly while it fails the same way.
	chainTick(e, failed.Add(chainRetry-time.Second))
	chainTick(e, failed.Add(chainRetry))
	if refused := got.named("run.not_started"); len(refused) != 1 || !e.chain.failed.at.Equal(failed.Add(chainRetry)) {
		t.Fatalf("%d records, last try at %s", len(refused), e.chain.failed.at)
	}

	// A changed chain is tried at once.
	must(t, os.Rename(copied+".away", copied))
	addToChain(t, e, 2, "second.md")
	chainTick(e, failed.Add(chainRetry+time.Second))
	wantChainRuns(t, e, 1, "first.md", "second.md")
	if !e.chain.failed.at.IsZero() {
		t.Fatal("the failed start is still remembered")
	}
}

// TestChainInvalidPrompt: a prompt that cannot run stays in the chain with
// those that wait for it. The others start, and nothing is tried again until
// the chain changes.
func TestChainInvalidPrompt(t *testing.T) {
	got := captureEvents(t)
	e, s := chainEngine(t, nil)
	chainTick(e, saturday(s, "00:00:00"))
	empty := queuedPrompt(1, "empty.md", "a", "upload", "", "")
	e.mu.Lock()
	withQueue(t, e, empty, queuedPrompt(2, "behind.md", "a", "upload", "", "Behind", empty.entry.ID), queuedPrompt(3, "free.md", "b", "upload", "", "Free"))
	e.mu.Unlock()
	for i := range 5 {
		chainTick(e, saturday(s, "00:01:00").Add(time.Duration(i)*time.Second))
	}
	wantChainRuns(t, e, 1, "free.md")
	endRun(t, e, saturday(s, "00:02:00"))
	for i := range 5 {
		chainTick(e, saturday(s, "00:02:00").Add(time.Duration(i)*time.Minute))
	}
	wantChainRuns(t, e, 1, "free.md")

	held := got.named("queue.held")
	if len(held) != 1 || !is(held[0], "file", "empty.md") || !is(held[0], "behind", 1) || fieldText(held[0].Data["err"]) == "" {
		t.Fatalf("held: %+v", held)
	}
	if refused := got.named("run.not_started"); len(refused) != 0 {
		t.Fatalf("the start that left a prompt behind was refused: %+v", refused)
	}
	when := whenOf(t, e, saturday(s, "00:07:00"))
	if when["empty.md"]["code"] != "blocked" || when["empty.md"]["issue"] == "" || when["behind.md"]["code"] != "after" {
		t.Fatalf("when = %v", when)
	}

	// Without the prompt that cannot run, the one behind it starts.
	queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+empty.entry.ID, "{}"), http.StatusOK, "")
	chainTick(e, saturday(s, "00:10:00"))
	wantChainRuns(t, e, 2, "behind.md")
}

// TestChainOnlyInvalid: a chain that holds nothing that can run says so once.
func TestChainOnlyInvalid(t *testing.T) {
	got := captureEvents(t)
	e, s := chainEngine(t, nil)
	chainTick(e, saturday(s, "00:00:00"))
	e.mu.Lock()
	withQueue(t, e, queuedPrompt(1, "empty.md", "a", "upload", "", ""))
	e.mu.Unlock()
	for i := range 30 {
		chainTick(e, saturday(s, "00:01:00").Add(time.Duration(i)*time.Minute))
	}
	wantChainRuns(t, e, 0)
	refused, held := got.named("run.not_started"), got.named("queue.held")
	if len(refused) != 1 || !is(refused[0], "reason", "invalid_prompt") || !is(refused[0], "file", "empty.md") || len(held) != 1 {
		t.Fatalf("refused: %+v, held: %+v", refused, held)
	}
	e.mu.Lock()
	_, err := e.trigger("manual", saturday(s, "00:40:00"))
	e.mu.Unlock()
	var failed *startError
	if !errors.As(err, &failed) || failed.Reason != "invalid_prompt" || failed.File != "empty.md" {
		t.Fatalf("Run now: %v", err)
	}
}

// TestChainByName: the first start of the working hours takes the files that
// run by their names, also with an empty chain. A later start takes them along,
// and without one they wait for the next opening.
func TestChainByName(t *testing.T) {
	got := captureEvents(t)
	e, s := chainEngine(t, func(c config) { c["folders"]["schedule_by_name"] = true })
	scheduleFile(t, s, "1a-named.md", "By its name")
	chainTick(e, saturday(s, "00:00:03"))
	wantChainRuns(t, e, 1, "1a-named.md")
	triggered := got.named("schedule.triggered")
	if len(triggered) != 1 || !is(triggered[0], "kind", "nightly") || !is(triggered[0], "late_s", 3) || !isTime(triggered[0], "due_at", saturday(s, "00:00:00")) {
		t.Fatalf("triggered: %+v", triggered)
	}
	endRun(t, e, saturday(s, "00:05:00"))

	scheduleFile(t, s, "1a-later.md", "Later")
	chainTick(e, saturday(s, "00:06:00"))
	wantChainRuns(t, e, 1)

	addToChain(t, e, 1, "added.md")
	chainTick(e, saturday(s, "00:07:00"))
	wantChainRuns(t, e, 2, "added.md", "1a-later.md")
	endRun(t, e, saturday(s, "00:08:00"))

	// The next working hours open with nothing to take, once.
	sunday := saturday(s, "00:00:00").AddDate(0, 0, 1)
	for i := range 3 {
		chainTick(e, sunday.Add(time.Duration(i)*time.Second))
	}
	wantChainRuns(t, e, 2)
	if nothing := got.named("run.nothing_to_start"); len(nothing) != 1 {
		t.Fatalf("%d records of an opening with nothing to take", len(nothing))
	}
}

// TestChainMissedHours: working hours count as missed only when NightAgent ran
// in no part of them, and only prompts that waited make it a note in the status.
func TestChainMissedHours(t *testing.T) {
	for name, test := range map[string]struct {
		last, now string
		waiting   bool
		event     bool
	}{
		"off for the whole night":          {"23:00:00", "08:00:00", true, true},
		"nothing waited":                   {"23:00:00", "08:00:00", false, true},
		"stopped inside the hours":         {"00:30:00", "08:00:00", true, false},
		"started again inside the hours":   {"23:00:00", "03:00:00", true, false},
		"started again the moment they do": {"23:00:00", "00:00:00", true, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			e, s := chainEngine(t, nil)
			if test.waiting {
				addToChain(t, e, 1, "waiting.md")
			}
			last := saturday(s, test.last)
			if test.last > "12:00:00" {
				last = last.AddDate(0, 0, -1)
			}
			e.noteMissedHours(last, saturday(s, test.now))
			missed := got.named("schedule.missed")
			if (len(missed) == 1) != test.event || (e.missed != nil) != (test.event && test.waiting) {
				t.Fatalf("missed: %+v, in the status: %+v", missed, e.missed)
			}
			if test.event && (!isTime(missed[0], "due_at", saturday(s, "00:00:00")) || !isTime(missed[0], "last_record_at", last) || fieldText(missed[0].Data["err"]) != "NightAgent was not running from 00:00 to 07:30") {
				t.Fatalf("missed: %+v", missed[0])
			}
		})
	}

	t.Run("a start that took the chain ends the note", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		addToChain(t, e, 1, "waiting.md")
		e.noteMissedHours(saturday(s, "23:00:00").AddDate(0, 0, -1), saturday(s, "08:00:00"))
		missed, _ := statusNightly(t, e)["missed"].(map[string]any)
		if missed["code"] != "not_running" {
			t.Fatalf("missed = %v", missed)
		}
		chainTick(e, saturday(s, "00:00:00").AddDate(0, 0, 1))
		wantChainRuns(t, e, 1, "waiting.md")
		if missed := statusNightly(t, e)["missed"]; missed != nil {
			t.Fatalf("missed = %v after the start", missed)
		}
	})
}

// TestChainWhen: what the API says about one prompt of the chain, for every
// state of the chain.
func TestChainWhen(t *testing.T) {
	opens := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	retry := time.Date(2026, 12, 26, 0, 6, 0, 0, time.UTC)
	root, child := queueEntry{ID: "a"}, queueEntry{ID: "b", After: []string{"a"}}
	names := map[string]string{"a": "1a first.md", "b": "2a second.md"}
	for name, test := range map[string]struct {
		facts chainFacts
		entry queueEntry
		want  queueWhen
	}{
		"open and free":            {chainFacts{open: true, opens: opens}, root, queueWhen{Code: "next"}},
		"open, behind a run":       {chainFacts{open: true, opens: opens, behind: "2026-12-26_0014"}, root, queueWhen{Code: "next", Behind: "2026-12-26_0014"}},
		"open, after another":      {chainFacts{open: true, opens: opens}, child, queueWhen{Code: "after", After: []string{"1a first.md"}}},
		"closed":                   {chainFacts{opens: opens}, root, queueWhen{Code: "hours", At: &opens}},
		"closed, after another":    {chainFacts{opens: opens}, child, queueWhen{Code: "after", At: &opens, After: []string{"1a first.md"}}},
		"no weekday":               {chainFacts{}, root, queueWhen{Code: "none"}},
		"a fault":                  {chainFacts{open: true, opens: opens, fault: true}, root, queueWhen{Code: "none"}},
		"a start that failed":      {chainFacts{open: true, opens: opens, retry: retry}, root, queueWhen{Code: "retry", At: &retry}},
		"it cannot run":            {chainFacts{open: true, opens: opens, stays: map[string]string{"a": "The prompt is empty", "b": ""}}, root, queueWhen{Code: "blocked", Issue: "The prompt is empty"}},
		"behind one that cannot":   {chainFacts{open: true, opens: opens, stays: map[string]string{"a": "The prompt is empty", "b": ""}}, child, queueWhen{Code: "after", After: []string{"1a first.md"}}},
		"closed and it cannot run": {chainFacts{opens: opens, stays: map[string]string{"a": "The prompt is empty"}}, root, queueWhen{Code: "blocked", Issue: "The prompt is empty"}},
	} {
		if got := test.facts.when(test.entry, names); fmt.Sprintf("%+v %v", got, got.At) != fmt.Sprintf("%+v %v", test.want, test.want.At) {
			t.Errorf("%s: %+v (at %v), want %+v (at %v)", name, got, got.At, test.want, test.want.At)
		}
	}
}

// TestChainWhenOfATakenPrompt: the answer to an addition is made from the chain
// as it was saved. When the run that took the prompt has started by then, the
// prompt does not wait behind its own run. A prompt added later does.
func TestChainWhenOfATakenPrompt(t *testing.T) {
	e, s := chainEngine(t, func(c config) { c["schedule"]["stop_after"] = "" })
	addToChain(t, e, 1, "first.md")
	e.mu.Lock()
	saved := cloneQueue(e.queue)
	e.mu.Unlock()
	chainTick(e, time.Now())
	wantChainRuns(t, e, 1, "first.md")
	view, found := e.queueEntryViewOf(s, saved, saved.Entries[0].ID)
	if got := fmt.Sprintf("%+v", view.When); !found || got != fmt.Sprintf("%+v", queueWhen{Code: "next"}) {
		t.Fatalf("the prompt that the run took: %s", got)
	}
	addToChain(t, e, 2, "second.md")
	if when := apiWhen(t, e)["second.md"]; when["code"] != "next" || when["behind"] != e.runs[0].ID {
		t.Fatalf("the prompt added during the run: %v", when)
	}
}

// TestChainAPI: the status says whether the working hours are open, and the
// chain and a dry run say when each prompt starts.
func TestChainAPI(t *testing.T) {
	t.Run("open all day", func(t *testing.T) {
		e, _ := chainEngine(t, func(c config) { c["schedule"]["stop_after"] = "" })
		status := readStatus(t, e)
		hours := status["hours"].(map[string]any)
		if hours["open"] != true || hours["closes"] != nil || !sameInstant(hours["opens"], status["next"]) {
			t.Fatalf("hours = %v, next = %v", hours, status["next"])
		}
		dry := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true,"dry_run":true`)), http.StatusOK, "")
		if when := dry["entry"].(map[string]any)["when"].(map[string]any); when["code"] != "next" || len(when) != 1 {
			t.Fatalf("a dry run says %v", when)
		}
		id := unfinishedRun(t, e, "immediate")
		_, added := queuePost(t, e, queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true`))
		if when := added["entry"].(map[string]any)["when"].(map[string]any); when["code"] != "next" || when["behind"] != id {
			t.Fatalf("behind a run: %v", when)
		}
		if when := apiWhen(t, e)["plan.md"]; when["behind"] != id || statusNightly(t, e)["behind"] != id {
			t.Fatalf("the chain says %v, the status %v", when, statusNightly(t, e))
		}
	})

	t.Run("closed", func(t *testing.T) {
		later := time.Now().UTC().AddDate(0, 0, 3)
		e, _ := chainEngine(t, func(c config) {
			c["schedule"]["timezone"] = "UTC"
			c["schedule"]["days"] = []string{later.Weekday().String()}
			c["schedule"]["start"], c["schedule"]["stop_after"] = "12:00", "13:00"
		})
		status := readStatus(t, e)
		hours := status["hours"].(map[string]any)
		if hours["open"] != false || hours["closes"] != nil || !sameInstant(hours["opens"], status["next"]) {
			t.Fatalf("hours = %v, next = %v", hours, status["next"])
		}
		_, added := queuePost(t, e, queueUpload("plan.md", "Plan", `"new_chain":true,"require_run":true`))
		if when := added["entry"].(map[string]any)["when"].(map[string]any); when["code"] != "hours" || !sameInstant(when["at"], status["next"]) {
			t.Fatalf("when = %v, next = %v", when, status["next"])
		}
	})

	t.Run("no weekday", func(t *testing.T) {
		e, _ := chainEngine(t, func(c config) { c["schedule"]["days"] = []string{} })
		status := readStatus(t, e)
		if hours := status["hours"].(map[string]any); hours["open"] != false || len(hours) != 1 || status["next"] != nil {
			t.Fatalf("hours = %v, next = %v", hours, status["next"])
		}
		addToChain(t, e, 1, "stranded.md")
		if when := apiWhen(t, e)["stranded.md"]; when["code"] != "none" {
			t.Fatalf("when = %v", when)
		}
	})
}

// TestChainLoop: with the loop running, a prompt that is added inside the
// working hours starts by itself, and one added during that run starts after it.
func TestChainLoop(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["folders"]["schedule_by_name"] = false
		c["schedule"]["days"] = everyDay
		c["schedule"]["start"] = "00:00"
	})
	e := engineFor(t, s)
	t.Cleanup(e.close)
	runs := func() []*run {
		e.mu.Lock()
		defer e.mu.Unlock()
		return append([]*run(nil), e.runs...)
	}
	add := func(name, text string) {
		t.Helper()
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload(name, text, `"new_chain":true,"require_run":true`)), http.StatusCreated, "")
	}
	add("first.md", "[SLEEP:400ms] First")
	eventually(t, "the first prompt starts by itself", func() bool { return len(runs()) == 1 })
	first := runs()[0].ID
	add("second.md", "Second")
	finish(t, e, first, ended)
	eventually(t, "the second prompt starts after the first run", func() bool { return len(runs()) == 2 })
	second := runs()[0]
	if second.Trigger != "schedule" || second.Steps[0].Name != "second.md" || !second.Started.After(finish(t, e, first, ended).Finished.Add(-time.Millisecond)) {
		t.Fatalf("the second run: %+v", second)
	}
	finish(t, e, second.ID, ended)
}
