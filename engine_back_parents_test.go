package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// backBehindDone makes the run of first.md and b.md, with b.md done and first.md
// as first says, then a run whose c.md waited for b.md and went back to the
// chain when the working hours closed. It gives the IDs of both runs.
func backBehindDone(t *testing.T, first string) (e *engine, s *settings, earlier, later string) {
	t.Helper()
	e, s = chainEngine(t, nil)
	a := queuedPrompt(1, "first.md", "a", "upload", "", "First")
	e.mu.Lock()
	withQueue(t, e, a, queuedPrompt(2, "b.md", "a", "upload", "", "Second", a.entry.ID))
	e.mu.Unlock()
	chainTick(e, saturday(s, "06:00:00"))
	earlier = newestRun(e)
	addAfter(t, e, "c.md", nil, stepRef{earlier, "b.md"})
	stepEnds(t, e, earlier, "first.md", first, saturday(s, "06:10:00"))
	stepEnds(t, e, earlier, "b.md", "done", saturday(s, "06:20:00"))
	chainTick(e, saturday(s, "07:00:00"))
	wantChainRuns(t, e, 2, "c.md")
	later = newestRun(e)
	for _, clock := range []string{"07:30:00", "07:30:05"} { // the second ends the run
		locked(e, later, func(r *run) {
			if e.advance(r, false, saturday(s, clock)) {
				must(t, e.persist(r))
			}
		})
	}
	return e, s, earlier, later
}

// TestChainClosingThenRetryCanceled: a step that went back behind a done
// parent keeps the link, so a Retry or a Rerun of a step before that parent
// holds it: it waits while the step runs again and is blocked once that was
// canceled, as any prompt behind a step of a run.
func TestChainClosingThenRetryCanceled(t *testing.T) {
	next := func(s *settings) time.Time { return saturday(s, "00:00:01").AddDate(0, 0, 1) }
	for _, first := range []string{"failed", "done"} {
		for _, action := range []string{"retry", "rerun"} {
			for _, restart := range []bool{false, true} {
				name := "first " + first + ", " + action
				if restart {
					name += ", after a restart"
				}
				t.Run(name, func(t *testing.T) {
					e, s, earlier, _ := backBehindDone(t, first)
					if restart {
						e.close()
						e = idleEngine(t, s)
					}
					if when := whenOf(t, e, saturday(s, "07:30:10"))["c.md"]; when["code"] != "hours" {
						t.Fatalf("before the Retry, when = %v", when)
					}
					locked(e, earlier, func(r *run) { must(t, e.control(r, r.getStep("first.md"), action)) })
					if when := whenOf(t, e, saturday(s, "07:31:00"))["c.md"]; when["code"] != "after" || fmt.Sprint(when["after"]) != "[b.md]" {
						t.Fatalf("while first runs again, when = %v", when)
					}
					e.mu.Lock()
					waiting, c := heldByLinks(e.queue, e.stepLinks(e.queue)), e.queue.Entries[0].ID
					e.mu.Unlock()
					if issue, held := waiting[c]; !held || issue != "" {
						t.Fatalf("while first runs again a start leaves %v in the chain, want c.md without an issue", waiting)
					}
					cancelStep(t, e, earlier, "first.md")
					locked(e, earlier, func(r *run) {
						if e.advance(r, false, saturday(s, "07:32:00")) {
							must(t, e.persist(r))
						}
					})
					when := whenOf(t, e, saturday(s, "07:32:10"))["c.md"]
					// A Rerun queued b again and the run skipped it, so b is the step that holds c.
					cause := map[string]string{"retry": "first was canceled", "rerun": "b was skipped"}[action]
					if issue, _ := when["issue"].(string); when["code"] != "blocked" || when["reason"] != "parent_skipped" || !strings.Contains(issue, cause) {
						t.Fatalf("after first was canceled, when = %v", when)
					}
					chainTick(e, next(s))
					wantChainRuns(t, e, 2)
				})
			}
		}
	}
	for _, restart := range []bool{false, true} {
		name := "a Retry that ends done lets it start on its line"
		if restart {
			name += ", after a restart"
		}
		t.Run(name, func(t *testing.T) {
			e, s, earlier, later := backBehindDone(t, "failed")
			var line runLine
			var branch string
			locked(e, later, func(r *run) { line, branch = lineOf(r, r.getStep("c.md")), stepBranch(e.s, r, r.getStep("c.md")) })
			if restart {
				e.close()
				e = idleEngine(t, s)
			}
			locked(e, earlier, func(r *run) { must(t, e.control(r, r.getStep("first.md"), "retry")) })
			stepEnds(t, e, earlier, "first.md", "done", saturday(s, "07:40:00"))
			chainTick(e, next(s))
			wantChainRuns(t, e, 3, "c.md")
			e.mu.Lock()
			defer e.mu.Unlock()
			r := e.runs[0]
			if got, branchNow := lineOf(r, r.getStep("c.md")), stepBranch(e.s, r, r.getStep("c.md")); got != line || branchNow != branch || branch == "" {
				t.Fatalf("the line of c.md is %+v and its branch %q, before it went back %+v and %q", got, branchNow, line, branch)
			}
		})
	}
}

// TestChainClosingKeepsDoneParent: a prompt that went back behind a done
// parent says "hours", and starts by itself in the next hours with the link on
// its step.
func TestChainClosingKeepsDoneParent(t *testing.T) {
	e, s, earlier, _ := backBehindDone(t, "done")
	e.mu.Lock()
	links := slices.Clone(e.queue.Entries[0].AfterSteps)
	e.mu.Unlock()
	if !slices.Equal(links, []stepRef{{earlier, "b.md"}}) {
		t.Fatalf("the prompt waits for %v", links)
	}
	if when := whenOf(t, e, saturday(s, "07:30:10"))["c.md"]; when["code"] != "hours" {
		t.Fatalf("when = %v", when)
	}
	chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
	wantChainRuns(t, e, 3, "c.md")
	e.mu.Lock()
	defer e.mu.Unlock()
	if got := e.runs[0].getStep("c.md").AfterSteps; !slices.Equal(got, []stepRef{{earlier, "b.md"}}) {
		t.Fatalf("its step waits for %v", got)
	}
}
