package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// closedRun saves a finished run with these steps, as requiresRun makes them.
func closedRun(t *testing.T, e *engine, items []prompt, statuses []string) *run {
	t.Helper()
	r := requiresRun(t, e, items, statuses)
	r.Finished = time.Now()
	must(t, e.persist(r))
	return r
}

// earlierRun saves a finished run with a.md and b.md behind it, and gives its
// ID. Without statuses there is no such run, as after its folder was removed.
func earlierRun(t *testing.T, e *engine, statuses []string) string {
	t.Helper()
	if statuses == nil {
		return "2026-01-01_0000"
	}
	return closedRun(t, e, []prompt{{Name: "a.md"}, {Name: "b.md", After: []string{"a.md"}}}, statuses).ID
}

// laterRun saves two finished runs: that of earlierRun, and a later one whose
// c.md waited for its b.md, with d.md behind c.md when second has a status for
// it. first and second are the statuses of their steps. It gives the IDs of both.
func laterRun(t *testing.T, e *engine, first, second []string, requires bool) (earlier, later string) {
	t.Helper()
	earlier = earlierRun(t, e, first)
	items := []prompt{{Name: "c.md", AfterSteps: []stepRef{{earlier, "b.md"}}, RequiresSuccess: requires}, {Name: "d.md", After: []string{"c.md"}}}
	later = closedRun(t, e, items[:len(second)], second).ID
	if later == earlier {
		t.Fatalf("both runs are %s", later)
	}
	return earlier, later
}

// goesOnRun makes the finished run id one that is at work again, and saves it.
func goesOnRun(t *testing.T, e *engine, id string) {
	t.Helper()
	r := e.getRun(id)
	r.Finished = time.Time{}
	must(t, e.persist(r))
}

// skippedFor checks that the step was skipped once, with the reason, and that
// its record names the step of the earlier run and what it says about it. The
// note of the step says the same, and not that the previous step was skipped.
func skippedFor(t *testing.T, got *capturedEvents, r *run, name, reason, earlier, issue string) {
	t.Helper()
	skipped := oneAbout(t, got, "step.skipped", name)
	if !is(skipped, "reason", reason) || !is(skipped, "because", "b.md") || !strings.HasSuffix(skipped.Message, " was skipped, because "+issue+" (b is a step of run "+earlier+")") {
		t.Fatalf("step.skipped of %s: %+v, want %s and a message with %q and b as a step of run %s", name, skipped, reason, issue, earlier)
	}
	events := r.getStep(name).Events
	if note, want := events[len(events)-1].Note, "Skipped: "+issue+" (b is a step of run "+earlier+")"; note != want {
		t.Fatalf("the note of %s is %q, want %q", name, note, want)
	}
}

// TestRetryAcrossRuns: Retry and Rerun ask the steps of earlier runs that a
// step waited for, as they ask those of its own run. A step does not start
// behind one that was canceled, that should not have run, or that failed while
// it requires success.
func TestRetryAcrossRuns(t *testing.T) {
	for _, test := range []struct {
		name          string
		first, second []string
		requires      bool // of c.md
		action, step  string
		refused       string // what the refusal names, or "" when it is accepted
	}{
		{"retry canceled", []string{"canceled", "done"}, []string{"not_started"}, false, "retry", "c.md", "b should not have run, because a was canceled"},
		{"same, rerun", []string{"canceled", "done"}, []string{"not_started"}, false, "rerun", "c.md", "b should not have run, because a was canceled"},
		{"behind a done step", []string{"canceled", "done"}, []string{"done", "not_started"}, false, "retry", "d.md", "b should not have run, because a was canceled"},
		{"b failed, c requires success", []string{"done", "failed"}, []string{"failed"}, true, "retry", "c.md", "b failed"},
		{"b failed, c default", []string{"done", "failed"}, []string{"failed"}, false, "retry", "c.md", ""},
		{"earlier run gone", nil, []string{"failed"}, true, "retry", "c.md", ""},
		{"old run, b failed", []string{"done", "failed"}, []string{"old:failed"}, false, "retry", "c.md", ""},
		{"old run, a canceled", []string{"canceled", "done"}, []string{"old:failed"}, false, "retry", "c.md", "b should not have run, because a was canceled"},
		{"old run, a canceled and b failed", []string{"canceled", "failed"}, []string{"old:failed"}, false, "retry", "c.md", "b should not have run, because a was canceled"},
	} {
		for _, restart := range []bool{false, true} {
			name := test.name
			if restart {
				name += ", after a restart"
			}
			t.Run(name, func(t *testing.T) {
				s := quietSettings(t, nil)
				e := idleEngine(t, s)
				e.mu.Lock()
				earlier, later := laterRun(t, e, test.first, test.second, test.requires)
				e.mu.Unlock()
				if restart {
					e.close()
					e = idleEngine(t, s)
				}
				e.mu.Lock()
				defer e.mu.Unlock()
				r := e.getRun(later)
				before := fmt.Sprint(runStatuses(r))
				affected, err := e.requeues(r, r.getStep(test.step), test.action)
				if after := fmt.Sprint(runStatuses(r)); after != before {
					t.Fatalf("the question changed the run: %s, before %s", after, before)
				}
				if test.refused == "" {
					if err != nil || len(affected) != 1 || affected[0].Name != test.step {
						t.Fatalf("%s of %s: %v, %v, want it accepted", test.action, test.step, affected, err)
					}
					return
				}
				if err == nil {
					t.Fatalf("%s of %s is accepted, so it starts behind %q", test.action, test.step, test.refused)
				}
				if !strings.Contains(err.Error(), test.refused) || !strings.Contains(err.Error(), earlier) {
					t.Fatalf("the refusal is %q, want it to name %q and run %s", err, test.refused, earlier)
				}
			})
		}
	}
}

// TestRetryAcrossRunsShapes: the refusal says which run the step that holds the
// step is in, also when the step that was canceled is in a run before that one,
// and gives no advice, since the Retry of the step it names can be refused too.
// In a join the run decides first, and a root beside a held step stays free.
func TestRetryAcrossRunsShapes(t *testing.T) {
	const canceled, held = "b should not have run, because a was canceled", ", so this step does not start (b is a step of run RUN)"
	single := func(waited stepRef) []prompt { return []prompt{{Name: "c.md", AfterSteps: []stepRef{waited}}} }
	join := func(waited stepRef) []prompt {
		return []prompt{{Name: "x.md"}, {Name: "j.md", After: []string{"x.md"}, AfterSteps: []stepRef{waited}}}
	}
	beside := func(waited stepRef) []prompt {
		return []prompt{{Name: "c.md", AfterSteps: []stepRef{waited}}, {Name: "s.md", Chain: "b"}}
	}
	for _, test := range []struct {
		name     string
		first    []string // of a.md and b.md of the earliest run
		between  bool     // a run between the two: its m.md waited for b.md and is done, and the later run waited for m.md
		steps    func(waited stepRef) []prompt
		statuses []string
		step     string
		says     string // the refusal, with RUN for the run of the step that holds it, or "" when it is accepted
	}{
		{"two runs", []string{"canceled", "done"}, false, single, []string{"not_started"}, "c.md", canceled + held},
		{"the step it waited for was skipped behind a canceled one", []string{"canceled", "skipped"}, false, single, []string{"not_started"}, "c.md", "b was skipped" + held},
		{"three runs, canceled two runs back", []string{"canceled", "done"}, true, single, []string{"not_started"}, "c.md", "m should not have run, because a was canceled, so this step does not start (m is a step of run RUN)"},
		{"three runs, all done", []string{"done", "done"}, true, single, []string{"failed"}, "c.md", ""},
		{"a join, held by the earlier run", []string{"canceled", "done"}, false, join, []string{"done", "not_started"}, "j.md", canceled + held},
		{"a join, both parents done", []string{"done", "done"}, false, join, []string{"done", "failed"}, "j.md", ""},
		{"a join, its run decides first", []string{"canceled", "done"}, false, join, []string{"canceled", "skipped"}, "j.md", "requeue the first unfinished step before it"},
		{"a root beside a held step", []string{"canceled", "done"}, false, beside, []string{"not_started", "failed"}, "s.md", ""},
		{"the held step beside that root", []string{"canceled", "done"}, false, beside, []string{"not_started", "failed"}, "c.md", canceled + held},
	} {
		for _, action := range []string{"retry", "rerun"} {
			t.Run(test.name+", "+action, func(t *testing.T) {
				e := idleEngine(t, quietSettings(t, nil))
				e.mu.Lock()
				defer e.mu.Unlock()
				waited := stepRef{earlierRun(t, e, test.first), "b.md"}
				if test.between {
					waited = stepRef{closedRun(t, e, []prompt{{Name: "m.md", AfterSteps: []stepRef{waited}}}, []string{"done"}).ID, "m.md"}
				}
				r := closedRun(t, e, test.steps(waited), test.statuses)
				affected, err := e.requeues(r, r.getStep(test.step), action)
				if says := strings.ReplaceAll(test.says, "RUN", waited.Run); says != "" {
					if err == nil || err.Error() != says {
						t.Fatalf("%s of %s answers %v, want %q", action, test.step, err, says)
					}
				} else if err != nil || len(affected) != 1 || affected[0].Name != test.step {
					t.Fatalf("%s of %s: %v, %v, want it accepted", action, test.step, affected, err)
				}
			})
		}
	}
}

// TestRetryAcrossRunsAPI: the calls answer 409 with the step that holds the
// step and its run, and change nothing.
func TestRetryAcrossRunsAPI(t *testing.T) {
	e := idleEngine(t, quietSettings(t, nil))
	e.mu.Lock()
	earlier, later := laterRun(t, e, []string{"canceled", "done"}, []string{"not_started"}, false)
	e.mu.Unlock()
	for _, action := range []string{"retry", "rerun"} {
		answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/runs/"+later+"/c.md/"+action, "{}"), http.StatusConflict, "")
		if said := fmt.Sprint(answer["error"]); !strings.Contains(said, "b should not have run, because a was canceled") || !strings.Contains(said, earlier) {
			t.Fatalf("%s answered %q, want the canceled step and run %s", action, said, earlier)
		}
	}
	locked(e, later, func(r *run) {
		if r.getStep("c.md").Status != "not_started" || r.Finished.IsZero() {
			t.Fatalf("the refused calls changed the run: %v, finished %v", runStatuses(r), r.Finished)
		}
	})
}

// TestAdvanceAcrossRuns: a run asks the steps of earlier runs before it starts
// a step, as it asks its own. A step that an earlier run holds is skipped with
// the cause, however it came to be queued: by a Retry of a step before it, or
// in a run that goes on after a restart. A step at work is never stopped.
func TestAdvanceAcrossRuns(t *testing.T) {
	const canceled = "b should not have run, because a was canceled"
	for _, test := range []struct {
		name          string
		first         []string
		requires      bool   // of c.md
		want          string // of c.md after the tick
		reason, issue string
	}{
		{"a was canceled", []string{"canceled", "done"}, false, "skipped", "parent_skipped", canceled},
		{"b failed, c requires success", []string{"done", "failed"}, true, "skipped", "parent_failed", "b failed"},
		{"b failed, c default", []string{"done", "failed"}, false, "running", "", ""},
		{"all done", []string{"done", "done"}, true, "running", "", ""},
		{"earlier run gone", nil, true, "running", "", ""},
	} {
		for _, restart := range []bool{false, true} {
			name := "a queued step: " + test.name
			if restart {
				name += ", after a restart"
			}
			t.Run(name, func(t *testing.T) {
				got := captureEvents(t)
				s := quietSettings(t, nil)
				e := idleEngine(t, s)
				e.mu.Lock()
				earlier, later := laterRun(t, e, test.first, []string{"queued", "queued"}, test.requires)
				goesOnRun(t, e, later)
				e.mu.Unlock()
				if restart {
					e.close()
					e = idleEngine(t, s)
				}
				e.mu.Lock()
				t.Cleanup(e.mu.Unlock)
				r := e.getRun(later)
				fanTick(e, r)
				fanTick(e, r)
				c, d := r.getStep("c.md"), r.getStep("d.md")
				if test.want == "running" {
					if skipped := got.named("step.skipped"); c.Status != "running" || d.Status != "queued" || len(skipped) != 0 || len(c.FailedParents) != strings.Count(strings.Join(test.first, " "), "failed") {
						t.Fatalf("c is %s and d is %s, told of %+v, skipped: %+v", c.Status, d.Status, c.FailedParents, skipped)
					}
					return
				}
				if c.Status != "skipped" || d.Status != "skipped" || c.Attempts != 0 || e.workers[job{later, "c.md"}] != nil || r.Finished.IsZero() {
					t.Fatalf("c is %s after %d attempts and d is %s, finished %v", c.Status, c.Attempts, d.Status, r.Finished)
				}
				skippedFor(t, got, r, "c.md", test.reason, earlier, test.issue)
				if behind := oneAbout(t, got, "step.skipped", "d.md"); !is(behind, "reason", "parent_skipped") || !is(behind, "because", "c.md") {
					t.Fatalf("step.skipped of d.md: %+v", behind)
				}
			})
		}
	}
	// Retry of a step queues a step behind it that was not started again, and the
	// run then skips it. A done one stays done, whatever the action: TestRerunKeepsHeldStep.
	for _, again := range [][3]string{{"Retry", "failed", "not_started"}} {
		for _, restart := range []bool{false, true} {
			name := "queued again by the " + again[0] + " of a step before it"
			if restart {
				name += ", after a restart"
			}
			t.Run(name, func(t *testing.T) {
				got := captureEvents(t)
				s := quietSettings(t, nil)
				e := idleEngine(t, s)
				e.mu.Lock()
				earlier := earlierRun(t, e, []string{"canceled", "done"})
				later := closedRun(t, e, []prompt{{Name: "x.md"}, {Name: "c.md", After: []string{"x.md"}, AfterSteps: []stepRef{{earlier, "b.md"}}}}, []string{again[1], again[2]})
				must(t, e.control(later, later.getStep("x.md"), strings.ToLower(again[0])))
				if states := fmt.Sprint(runStatuses(later)); states != "[queued queued]" {
					t.Fatalf("after Retry: %s", states)
				}
				e.mu.Unlock()
				if restart {
					e.close()
					e = idleEngine(t, s)
				}
				e.mu.Lock()
				t.Cleanup(e.mu.Unlock)
				r := e.getRun(later.ID)
				fanTick(e, r)
				fanTick(e, r)
				if states := fmt.Sprint(runStatuses(r)); states != "[running skipped]" {
					t.Fatalf("after the tick: %s", states)
				}
				skippedFor(t, got, r, "c.md", "parent_skipped", earlier, canceled)
			})
		}
	}
	t.Run("the second step behind names the skipped step before it", func(t *testing.T) {
		got := captureEvents(t)
		e := fanEngine(t, 2)
		earlier := earlierRun(t, e, []string{"canceled", "done"})
		later := closedRun(t, e, []prompt{{Name: "x.md"}, {Name: "c.md", Chain: "c", AfterSteps: []stepRef{{earlier, "b.md"}}}, {Name: "d.md", After: []string{"x.md", "c.md"}}, {Name: "f.md", After: []string{"d.md"}}}, []string{"failed", "done", "skipped", "skipped"})
		must(t, e.control(later, later.getStep("x.md"), "retry"))
		fanTick(e, later)
		fanTick(e, later)
		if states := fmt.Sprint(runStatuses(later)); states != "[running done skipped skipped]" {
			t.Fatalf("after the tick: %s", states)
		}
		skippedFor(t, got, later, "d.md", "parent_skipped", earlier, canceled)
		// c.md is done and only passes on what holds it, so f.md names d.md.
		if behind := oneAbout(t, got, "step.skipped", "f.md"); !is(behind, "reason", "parent_skipped") || !is(behind, "because", "d.md") {
			t.Fatalf("step.skipped of f.md: %+v, want because d.md", behind)
		}
	})
	t.Run("a step at work is not stopped, and what is behind it is skipped", func(t *testing.T) {
		got := captureEvents(t)
		e := fanEngine(t, 2)
		earlier, later := laterRun(t, e, []string{"canceled", "done"}, []string{"running", "queued"}, false)
		goesOnRun(t, e, later)
		r, stopped := e.getRun(later), false
		c := r.getStep("c.md")
		c.Attempts = 1
		e.workers[job{later, "c.md"}] = func() { stopped = true }
		fanTick(e, r)
		fanTick(e, r)
		if states := fmt.Sprint(runStatuses(r)); states != "[running queued]" || stopped || len(got.named("step.skipped")) != 0 {
			t.Fatalf("while c runs: %s, stopped %v, skipped %+v", states, stopped, got.named("step.skipped"))
		}
		fanEnd(e, r, "c", "done")
		fanTick(e, r)
		if states := fmt.Sprint(runStatuses(r)); states != "[done skipped]" || stopped || r.Finished.IsZero() {
			t.Fatalf("after c ended: %s, stopped %v, finished %v", states, stopped, r.Finished)
		}
		skippedFor(t, got, r, "d.md", "parent_skipped", earlier, canceled)
	})
	t.Run("it does not wait for a lane", func(t *testing.T) {
		e := fanEngine(t, 1)
		earlier := earlierRun(t, e, []string{"canceled", "done"})
		r := requiresRun(t, e, []prompt{{Name: "x.md"}, {Name: "y.md", Chain: "b"}, {Name: "c.md", Chain: "c", AfterSteps: []stepRef{{earlier, "b.md"}}}, {Name: "d.md", Chain: "c", After: []string{"c.md"}}}, nil)
		if waits := fanSteps(e, r, "lane"); waits != "y" {
			t.Fatalf("waiting for a lane: %q, want y", waits)
		}
	})
}
