package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// requiresRun is a run whose steps are the prompts, each named "<name>.md",
// with the statuses set. A status "old:<status>" is a step from before the key.
func requiresRun(t *testing.T, e *engine, items []prompt, statuses []string) *run {
	t.Helper()
	for i := range items {
		items[i].Raw = []byte("Work of " + items[i].Name)
		if items[i].Chain == "" {
			items[i].Chain = "a"
		}
	}
	r, err := e.createRun(time.Now(), items, nil, nil, "manual")
	must(t, err)
	for i, status := range statuses {
		if old, ok := strings.CutPrefix(status, "old:"); ok {
			r.Steps[i].RequiresSuccess, status = nil, old
		}
		r.Steps[i].Status = status
	}
	return r
}

func runStatuses(r *run) []string {
	var statuses []string
	for _, p := range r.Steps {
		statuses = append(statuses, p.Status)
	}
	return statuses
}

func TestAdvanceAfterFailure(t *testing.T) {
	chain := func(requires ...bool) []prompt {
		items := []prompt{{Name: "a.md"}}
		for i, value := range requires {
			name := string(rune('b'+i)) + ".md"
			items = append(items, prompt{Name: name, After: []string{items[i].Name}, RequiresSuccess: value})
		}
		return items
	}
	join := func(requires bool) []prompt {
		return []prompt{{Name: "left.md", Chain: "a"}, {Name: "right.md", Chain: "b"}, {Name: "join.md", Chain: "a", After: []string{"left.md", "right.md"}, RequiresSuccess: requires}}
	}
	for _, tc := range []struct {
		name     string
		items    []prompt
		statuses []string
		want     []string
		verdict  parentsVerdict // of the last step, before the run moves
		note     string         // of the last step when it is skipped
		reason   string
		because  string
	}{
		{"by default a step runs after a failure", chain(false), []string{"failed", "queued"}, []string{"failed", "queued"}, verdictRun, "", "", ""},
		{"requires_success skips after a failure", chain(true), []string{"failed", "queued"}, []string{"failed", "skipped"}, verdictSkip, "Skipped: the previous step failed", "parent_failed", "a.md"},
		{"a step runs after a done step", chain(true), []string{"done", "queued"}, []string{"done", "queued"}, verdictRun, "", "", ""},
		{"a canceled step skips by default", chain(false), []string{"canceled", "queued"}, []string{"canceled", "skipped"}, verdictSkip, "Skipped: the previous step was canceled", "parent_canceled", "a.md"},
		{"a canceled step skips with requires_success", chain(true), []string{"canceled", "queued"}, []string{"canceled", "skipped"}, verdictSkip, "Skipped: the previous step was canceled", "parent_canceled", "a.md"},
		{"a skipped step skips by default", chain(true, false), []string{"failed", "skipped", "queued"}, []string{"failed", "skipped", "skipped"}, verdictSkip, "Skipped: the previous step was skipped", "parent_skipped", "a.md"},
		{"a step waits for the step before it to be skipped", chain(true, false), []string{"failed", "queued", "queued"}, []string{"failed", "skipped", "skipped"}, verdictWait, "Skipped: the previous step was skipped", "parent_skipped", "a.md"},
		{"a step waits behind a step that went on in the chain", chain(true, false), []string{"failed", "moved", "queued"}, []string{"failed", "moved", "queued"}, verdictWait, "", "", ""},
		{"a step waits behind a failed step whose parent runs again", chain(false, false), []string{"queued", "failed", "queued"}, []string{"queued", "failed", "queued"}, verdictWait, "", "", ""},
		{"behind a done step that should not have run, the failed step is named", chain(true, true), []string{"old:failed", "old:done", "old:not_started"}, []string{"failed", "done", "skipped"}, verdictSkip, "Skipped: the previous step failed", "parent_failed", "a.md"},
		{"a step that did not start is skipped too", chain(true), []string{"failed", "not_started"}, []string{"failed", "skipped"}, verdictSkip, "Skipped: the previous step failed", "parent_failed", "a.md"},
		{"a step waits while the one before it runs", chain(false), []string{"running", "queued"}, []string{"running", "queued"}, verdictWait, "", "", ""},
		{"the step after one that ran anyway runs", chain(false, true), []string{"failed", "done", "queued"}, []string{"failed", "done", "queued"}, verdictRun, "", "", ""},
		{"a step waits behind a done step whose parent runs again", chain(false, false), []string{"queued", "done", "queued"}, []string{"queued", "done", "queued"}, verdictWait, "", "", ""},
		{"a join runs after a failed and a done step", join(false), []string{"failed", "done", "queued"}, []string{"failed", "done", "queued"}, verdictRun, "", "", ""},
		{"a join with requires_success skips", join(true), []string{"done", "failed", "queued"}, []string{"done", "failed", "skipped"}, verdictSkip, "Skipped: the previous step failed", "parent_failed", "right.md"},
		{"a join waits for its other step after a failure", join(false), []string{"failed", "running", "queued"}, []string{"failed", "running", "queued"}, verdictWait, "", "", ""},
		{"a join skips beside a running step when one was canceled", join(false), []string{"running", "canceled", "queued"}, []string{"running", "canceled", "skipped"}, verdictSkip, "Skipped: the previous step was canceled", "parent_canceled", "right.md"},
		{"a run from before the key keeps the old rule", chain(false), []string{"failed", "old:queued"}, []string{"failed", "skipped"}, verdictSkip, "Skipped: the previous step failed", "parent_failed", "a.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := idleEngine(t, quietSettings(t, func(c config) { c["report"]["url"] = "" }))
			r := requiresRun(t, e, tc.items, tc.statuses)
			last := len(r.Steps) - 1
			if got := runVerdicts(r)[last]; got != tc.verdict {
				t.Fatalf("verdict %d, want %d", got, tc.verdict)
			}
			got := captureEvents(t)
			e.advance(r, false, time.Now())
			if !slices.Equal(runStatuses(r), tc.want) {
				t.Fatalf("statuses %v, want %v", runStatuses(r), tc.want)
			}
			p := r.Steps[last]
			var skipped []record
			for _, record := range got.named("step.skipped") {
				if record.Step == p.Name {
					skipped = append(skipped, record)
				}
			}
			if tc.note == "" {
				if len(skipped) != 0 {
					t.Fatalf("step.skipped: %+v", skipped)
				}
				return
			}
			if note := p.Events[len(p.Events)-1].Note; note != tc.note {
				t.Fatalf("note %q, want %q", note, tc.note)
			}
			if len(skipped) != 1 || !is(skipped[0], "reason", tc.reason) || !is(skipped[0], "because", tc.because) || !is(skipped[0], "requires_success", p.requiresSuccess()) {
				t.Fatalf("step.skipped: %+v", skipped)
			}
		})
	}
}

// TestAdvanceAfterFailureRestart: what a step does after a failure is read
// from the saved run, so a restart between the failure and the next step
// changes nothing.
func TestAdvanceAfterFailureRestart(t *testing.T) {
	s := quietSettings(t, func(c config) { c["report"]["url"] = "" })
	e, err := newEngine(s)
	must(t, err)
	r := requiresRun(t, e, []prompt{{Name: "a.md"}, {Name: "b.md", After: []string{"a.md"}}, {Name: "c.md", After: []string{"b.md"}, RequiresSuccess: true}}, []string{"failed", "queued", "queued"})
	must(t, e.persist(r))
	id := r.ID
	e.close()

	e = idleEngine(t, s)
	e.mu.Lock()
	defer e.mu.Unlock()
	r = e.getRun(id)
	if r == nil {
		t.Fatal("the run is gone after the restart")
	}
	if b, c := r.Steps[1], r.Steps[2]; b.RequiresSuccess == nil || b.requiresSuccess() || !c.requiresSuccess() {
		t.Fatalf("requires_success after the restart: %v, %v", b.RequiresSuccess, c.RequiresSuccess)
	}
	if got := runVerdicts(r); got[1] != verdictRun || got[2] != verdictWait {
		t.Fatalf("verdicts after the restart: %v", got)
	}
}

// TestAdvanceAfterFailureRetry: Retry of a failed step leaves a step alone
// that ran after it, and a step behind a failed one can be retried itself.
func TestAdvanceAfterFailureRetry(t *testing.T) {
	e := idleEngine(t, quietSettings(t, func(c config) { c["report"]["url"] = "" }))
	items := []prompt{{Name: "a.md"}, {Name: "b.md", After: []string{"a.md"}}, {Name: "c.md", After: []string{"b.md"}, RequiresSuccess: true}, {Name: "d.md", After: []string{"c.md"}}}
	r := requiresRun(t, e, items, []string{"failed", "failed", "skipped", "skipped"})
	r.Finished = time.Now()
	must(t, e.persist(r))
	if _, err := e.requeues(r, r.Steps[2], "retry"); err == nil || !strings.Contains(err.Error(), "requeue the first unfinished step before it") {
		t.Fatalf("retry of a step that requires success behind a failed step: %v", err)
	}
	must(t, e.control(r, r.Steps[1], "retry"))
	if got := runStatuses(r); !slices.Equal(got, []string{"failed", "queued", "queued", "queued"}) {
		t.Fatalf("after the retry of a step behind a failed one: %v", got)
	}

	r.Steps[1].Status, r.Steps[2].Status, r.Steps[3].Status = "done", "done", "skipped"
	r.Finished = time.Now()
	must(t, e.persist(r))
	must(t, e.control(r, r.Steps[0], "retry"))
	if got := runStatuses(r); !slices.Equal(got, []string{"queued", "done", "done", "queued"}) {
		t.Fatalf("after the retry of the failed step: %v", got)
	}
	if got := runVerdicts(r); got[3] != verdictWait {
		t.Fatalf("the step behind waits for the retry: %v", got)
	}
}

// TestAdvanceAfterFailureRetryCanceled: a step that ran after a failure does
// not pass the chain on once the retry of the step before it is canceled.
func TestAdvanceAfterFailureRetryCanceled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		requires bool   // of the last step
		second   string // how the step between them ended, after the first failure
		reason   string
		root     string // the step the skip is told with
	}{
		{"behind a failed step", false, "failed", "parent_canceled", "a was"},
		{"behind a done step", false, "done", "parent_canceled", "a was"},
		{"behind a failed step, requires success", true, "failed", "parent_failed", "b failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := idleEngine(t, quietSettings(t, func(c config) { c["report"]["url"] = "" }))
			items := []prompt{{Name: "a.md"}, {Name: "b.md", After: []string{"a.md"}}, {Name: "c.md", After: []string{"b.md"}, RequiresSuccess: tc.requires}, {Name: "d.md", After: []string{"c.md"}}}
			r := requiresRun(t, e, items, []string{"failed", tc.second, "not_started", "not_started"})
			r.Finished = time.Now()
			must(t, e.persist(r))
			must(t, e.control(r, r.Steps[0], "retry"))
			must(t, e.control(r, r.Steps[0], "cancel"))
			got := captureEvents(t)
			for range 2 { // a launch or a skip at the first look, the finish at the latest at the second
				e.advance(r, true, time.Now())
			}
			if want := []string{"canceled", tc.second, "skipped", "skipped"}; !slices.Equal(runStatuses(r), want) {
				t.Fatalf("after the canceled retry: %v, want %v", runStatuses(r), want)
			}
			skipped := got.named("step.skipped")
			if len(skipped) != 2 || !is(skipped[0], "reason", tc.reason) || !is(skipped[0], "because", "a.md") || !strings.Contains(skipped[0].Message, "because "+tc.root) {
				t.Fatalf("step.skipped: %+v", skipped)
			}
			if _, err := e.requeues(r, r.Steps[2], "retry"); err == nil {
				t.Fatal("a step behind a canceled one can be retried past it")
			}
		})
	}
}
