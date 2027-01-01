package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// laterRun saves two finished runs: one with a.md and b.md behind it, and a
// later one whose c.md waited for that b.md, with d.md behind c.md when second
// has a status for it. first and second are the statuses of their steps, as
// requiresRun takes them; without first there is no earlier run, as after its
// folder was removed. It gives the IDs of both.
func laterRun(t *testing.T, e *engine, first, second []string, requires bool) (earlier, later string) {
	t.Helper()
	earlier = "2026-01-01_0000"
	save := func(r *run) string {
		r.Finished = time.Now()
		must(t, e.persist(r))
		return r.ID
	}
	if first != nil {
		earlier = save(requiresRun(t, e, []prompt{{Name: "a.md"}, {Name: "b.md", After: []string{"a.md"}}}, first))
	}
	items := []prompt{{Name: "c.md", AfterSteps: []stepRef{{earlier, "b.md"}}, RequiresSuccess: requires}, {Name: "d.md", After: []string{"c.md"}}}
	later = save(requiresRun(t, e, items[:len(second)], second))
	if later == earlier {
		t.Fatalf("both runs are %s", later)
	}
	return earlier, later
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
				if offered := e.canRetry(stepRef{later, test.step}); test.action == "retry" && offered != (err == nil) {
					t.Errorf("Retry is offered: %v, and the call says %v", offered, err)
				}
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
