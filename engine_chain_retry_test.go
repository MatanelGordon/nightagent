package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// retriedChain is a run in which a.md ended as first and b.md, which ran after
// it, as second. c.md waits for b.md in the chain, and a.md is queued for a
// Retry. old makes the run one from before requires_success.
func retriedChain(t *testing.T, first, second string, requires, old bool) (e *engine, s *settings, id, c string) {
	t.Helper()
	e, s = chainEngine(t, nil)
	a := queuedPrompt(1, "a.md", "a", "upload", "", "A")
	b := queuedPrompt(2, "b.md", "a", "upload", "", "B", a.entry.ID)
	b.entry.RequiresSuccess = first == "done"
	e.mu.Lock()
	withQueue(t, e, a, b)
	e.mu.Unlock()
	chainTick(e, saturday(s, "00:01:00"))
	id = newestRun(e)
	if requires {
		c = queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("c.md", id, "b.md")), http.StatusCreated, "")["entry"].(map[string]any)["id"].(string)
	} else {
		c = addAfter(t, e, "c.md", nil, stepRef{id, "b.md"})
	}
	stepEnds(t, e, id, "a.md", first, saturday(s, "00:02:00"))
	stepEnds(t, e, id, "b.md", second, saturday(s, "00:03:00"))
	locked(e, id, func(r *run) {
		if old {
			r.Steps[0].RequiresSuccess, r.Steps[1].RequiresSuccess = nil, nil
		}
		must(t, e.control(r, r.getStep("a.md"), "retry"))
	})
	return e, s, id, c
}

func cancelStep(t *testing.T, e *engine, id, name string) {
	t.Helper()
	locked(e, id, func(r *run) { must(t, e.control(r, r.getStep(name), "cancel")) })
}

// TestChainLinkRetryCanceled: a prompt behind a step of a run follows the rule
// of that run: the end of b.md counts only while b.md should have run.
func TestChainLinkRetryCanceled(t *testing.T) {
	for _, second := range []string{"done", "failed"} {
		t.Run("behind a step that is "+second, func(t *testing.T) {
			e, s, run, c := retriedChain(t, "failed", second, false, false)
			when := whenOf(t, e, saturday(s, "00:04:00"))["c.md"]
			if after, _ := when["after"].([]any); when["code"] != "after" || len(after) != 1 || after[0] != "b.md" {
				t.Fatalf("while a runs again, when = %v", when)
			}
			e.mu.Lock()
			key := e.linksKey()
			e.mu.Unlock()
			cancelStep(t, e, run, "a.md")
			advanceRun(t, e, saturday(s, "00:05:00"))
			e.mu.Lock()
			changed := key != e.linksKey()
			e.mu.Unlock()
			when = whenOf(t, e, saturday(s, "00:05:01"))["c.md"]
			if issue, _ := when["issue"].(string); !changed || when["code"] != "blocked" || when["reason"] != "parent_skipped" || !strings.Contains(issue, "a was canceled") || when["retry"] != nil {
				t.Fatalf("after the canceled retry, when = %v, a start is tried again: %v", when, changed)
			}
			chainTick(e, saturday(s, "00:05:02"))
			wantChainRuns(t, e, 1)
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("new.md", run, "b.md")), http.StatusConflict, "step_failed")
			queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+c, `{"after_steps":[]}`), http.StatusOK, "")
			chainTick(e, saturday(s, "00:05:03"))
			wantChainRuns(t, e, 2, "c.md")
		})
		t.Run("a retry that is done lets it start behind a step that is "+second, func(t *testing.T) {
			e, s, run, _ := retriedChain(t, "failed", second, false, false)
			stepEnds(t, e, run, "a.md", "done", saturday(s, "00:05:00"))
			chainTick(e, saturday(s, "00:05:01"))
			wantChainRuns(t, e, 2, "c.md")
		})
	}
	t.Run("a failed step keeps its own reason for a prompt that requires success", func(t *testing.T) {
		e, s, run, _ := retriedChain(t, "failed", "failed", true, false)
		for range 2 { // while a runs again, and after that was canceled
			when := whenOf(t, e, saturday(s, "00:04:00"))["c.md"]
			if when["code"] != "blocked" || when["reason"] != "parent_failed" || when["issue"] != "b failed" {
				t.Fatalf("when = %v", when)
			}
			if run != "" {
				cancelStep(t, e, run, "a.md")
				run = ""
			}
		}
	})
}

// TestChainLinkRetryFailed: b.md required the success of a.md, had it, and a.md
// failed in a retry. In a run of this release b.md should not have run then. A
// run from before requires_success keeps what it did, unless a step was canceled.
func TestChainLinkRetryFailed(t *testing.T) {
	for name, test := range map[string]struct {
		old  bool
		ends string
		code string
	}{
		"a run of this release":                 {false, "failed", "blocked"},
		"a run of an earlier release":           {true, "failed", "next"},
		"a canceled step of an earlier release": {true, "canceled", "blocked"},
	} {
		t.Run(name, func(t *testing.T) {
			e, s, run, _ := retriedChain(t, "done", "done", false, test.old)
			stepEnds(t, e, run, "a.md", test.ends, saturday(s, "00:05:00"))
			when := whenOf(t, e, saturday(s, "00:05:01"))["c.md"]
			if issue, _ := when["issue"].(string); when["code"] != test.code || test.code == "blocked" && !strings.Contains(issue, "a ") {
				t.Fatalf("when = %v, want %s", when, test.code)
			}
		})
	}
}

// TestChainLinkRemovedBetween: a prompt that waited for two steps of a run, one
// behind the other, is removed. What waited for it gets only the later step, as
// that implies the earlier one, and keeps a link that a person picked.
func TestChainLinkRemovedBetween(t *testing.T) {
	e, s := chainEngine(t, nil)
	a := queuedPrompt(1, "a.md", "a", "upload", "", "A")
	e.mu.Lock()
	withQueue(t, e, a, queuedPrompt(2, "b.md", "a", "upload", "", "B", a.entry.ID))
	e.mu.Unlock()
	chainTick(e, saturday(s, "00:01:00"))
	first, second := stepRef{newestRun(e), "a.md"}, stepRef{newestRun(e), "b.md"}
	between := addAfter(t, e, "between.md", nil, first, second)
	addAfter(t, e, "last.md", []string{between})
	addAfter(t, e, "picked.md", []string{between}, first)
	queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+between, "{}"), http.StatusOK, "")
	e.mu.Lock()
	defer e.mu.Unlock()
	if last, picked := e.queue.Entries[0], e.queue.Entries[1]; !slices.Equal(last.AfterSteps, []stepRef{second}) || !slices.Equal(picked.AfterSteps, []stepRef{first, second}) {
		t.Fatalf("after the removal: %+v, %+v", last.AfterSteps, picked.AfterSteps)
	}
}

// linkedRuns saves finished runs in which every step is done, one for each list
// of steps, and gives them back to change.
func linkedRuns(t *testing.T, e *engine, runs ...[]*step) []*run {
	t.Helper()
	var made []*run
	for at, steps := range runs {
		for _, p := range steps {
			p.Chain, p.Status = "a", "done"
			if p.After == nil {
				p.After = []string{}
			}
		}
		r := &run{ID: "2026-12-0" + string(rune('1'+at)) + "_0000", Steps: steps}
		e.runs, made = append([]*run{r}, e.runs...), append(made, r)
	}
	return made
}

// TestStepLinkAcrossRuns: what holds a step holds the prompts behind it, over
// any number of runs, and a failure in a run of an earlier release hides no
// canceled step.
func TestStepLinkAcrossRuns(t *testing.T) {
	no, yes := boolRef(false), boolRef(true)
	first := func(name string) []stepRef { return []stepRef{{"2026-12-01_0000", name}} }
	for name, test := range map[string]struct {
		requires *bool             // of c.md
		ends     map[string]string // of the steps of the first run
		old      bool              // one run from before requires_success, a, b and c
		status   string            // what c.md counts as for a prompt behind it
		issue    string
	}{
		"all done":                         {requires: no, status: "done"},
		"a retry canceled two runs back":   {requires: no, ends: map[string]string{"a.md": "canceled"}, status: "skipped", issue: "c should not have run, because a was canceled"},
		"the step before it was canceled":  {requires: no, ends: map[string]string{"b.md": "canceled"}, status: "skipped", issue: "c should not have run, because b was canceled"},
		"a runs again two runs back":       {requires: no, ends: map[string]string{"a.md": "running"}, status: "running"},
		"b failed, which c can go on from": {requires: no, ends: map[string]string{"b.md": "failed"}, status: "done"},
		"b failed, and c requires success": {requires: yes, ends: map[string]string{"b.md": "failed"}, status: "skipped", issue: "c should not have run, because b failed"},
		"a went back to the chain":         {requires: no, ends: map[string]string{"a.md": "moved"}, status: "moved", issue: "a went on in the chain"},
		"old: b failed":                    {old: true, ends: map[string]string{"b.md": "failed"}, status: "done"},
		"old: b failed, a was canceled":    {old: true, ends: map[string]string{"a.md": "canceled", "b.md": "failed"}, status: "skipped", issue: "c should not have run, because a was canceled"},
		"old: b failed, a runs again":      {old: true, ends: map[string]string{"a.md": "running", "b.md": "failed"}, status: "running"},
	} {
		t.Run(name, func(t *testing.T) {
			e := idleEngine(t, quietSettings(t, nil))
			e.mu.Lock()
			defer e.mu.Unlock()
			a, b := &step{Name: "a.md", RequiresSuccess: no}, &step{Name: "b.md", After: []string{"a.md"}, RequiresSuccess: no}
			c := &step{Name: "c.md", RequiresSuccess: test.requires}
			var runs []*run
			if test.old {
				a.RequiresSuccess, b.RequiresSuccess, c.After = nil, nil, []string{"b.md"}
				runs = linkedRuns(t, e, []*step{a, b, c})
			} else {
				c.AfterSteps = first("b.md")
				runs = linkedRuns(t, e, []*step{a, b}, []*step{c})
			}
			for name, status := range test.ends {
				runs[0].getStep(name).Status = status
			}
			if link := e.stepLink(stepRef{runs[len(runs)-1].ID, "c.md"}).as(false); link.status != test.status || link.issue != test.issue {
				t.Fatalf("c counts as %q, %q, want %q, %q", link.status, link.issue, test.status, test.issue)
			}
		})
	}
	t.Run("a removal knows the steps of earlier runs", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		e.mu.Lock()
		defer e.mu.Unlock()
		linkedRuns(t, e, []*step{{Name: "a.md"}}, []*step{{Name: "b.md", AfterSteps: first("a.md")}}, []*step{{Name: "c.md", AfterSteps: []stepRef{{"2026-12-02_0000", "b.md"}}}})
		want := []stepRef{{"2026-12-02_0000", "b.md"}, {"2026-12-01_0000", "a.md"}}
		if got := e.stepsBefore(stepRef{"2026-12-03_0000", "c.md"}); !slices.Equal(got, want) {
			t.Fatalf("before c: %v, want %v", got, want)
		}
	})
}
