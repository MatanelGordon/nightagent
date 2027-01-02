package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// fanRun is a run that works, from lines such as "x b root", which is the step
// x.md on chain b behind root.md. "x! b root" requires success.
func fanRun(t *testing.T, e *engine, lines ...string) *run {
	t.Helper()
	var items []prompt
	for _, line := range lines {
		parts := strings.Fields(line)
		name, requires := strings.CutSuffix(parts[0], "!")
		item := prompt{Name: name + ".md", Chain: parts[1], RequiresSuccess: requires, Raw: []byte("Work of " + name)}
		for _, parent := range parts[2:] {
			item.After = append(item.After, parent+".md")
		}
		items = append(items, item)
	}
	r, err := e.createRun(time.Now(), items, nil, nil, "manual")
	must(t, err)
	return r
}

// fanEngine is an engine with that many lanes. The test holds its lock, so the
// workers that it starts change nothing.
func fanEngine(t *testing.T, lanes int) *engine {
	t.Helper()
	e := idleEngine(t, quietSettings(t, func(c config) { c["chains"]["max_parallel_chains"] = lanes }))
	e.mu.Lock()
	t.Cleanup(e.mu.Unlock)
	return e
}

func fanTick(e *engine, r *run) { e.advance(r, true, time.Now()) }

// fanEnd ends a step as its worker would.
func fanEnd(e *engine, r *run, name, state string) {
	delete(e.workers, job{r.ID, name + ".md"})
	transition(r, r.getStep(name+".md"), change{state: state}, time.Now())
}

// fanSteps are the steps with that status, or "lane" or "project" for those
// that wait for one, without .md.
func fanSteps(e *engine, r *run, status string) string {
	waits, names := e.startWaits(r), []string{}
	for _, p := range r.Steps {
		if p.Status == status || waits[p.Name].WaitsFor == status {
			names = append(names, stepTitle(p))
		}
	}
	return strings.Join(names, " ")
}

func wantFan(t *testing.T, e *engine, r *run, when, running, lane string) {
	t.Helper()
	if at, waits := fanSteps(e, r, "running"), fanSteps(e, r, "lane"); at != running || waits != lane {
		t.Fatalf("%s: running %q, waiting for a lane %q, want %q and %q", when, at, waits, running, lane)
	}
}

// TestFanOutLanes: the followers of a step start together, as many as there
// are free lanes, and the others in their order as lanes get free.
func TestFanOutLanes(t *testing.T) {
	three := []string{"root a", "x a root", "y b root", "z c root"}
	t.Run("one lane runs them in order", func(t *testing.T) {
		e := fanEngine(t, 1)
		r := fanRun(t, e, append(slices.Clone(three), "deep a x")...)
		for i, name := range []string{"root", "x", "y", "z", "deep"} {
			fanTick(e, r)
			wantFan(t, e, r, name, name, []string{"", "y z", "z deep", "deep", ""}[i])
			fanEnd(e, r, name, "done")
		}
		fanTick(e, r)
		if r.Finished.IsZero() {
			t.Fatalf("the run did not finish: %v", runStatuses(r))
		}
	})
	t.Run("three lanes start all at one tick", func(t *testing.T) {
		e := fanEngine(t, 3)
		r := fanRun(t, e, three...)
		fanTick(e, r)
		fanEnd(e, r, "root", "done")
		fanTick(e, r)
		wantFan(t, e, r, "after the root", "x y z", "")
	})
	t.Run("two lanes", func(t *testing.T) {
		e := fanEngine(t, 2)
		r := fanRun(t, e, three...)
		fanTick(e, r)
		fanEnd(e, r, "root", "done")
		fanTick(e, r)
		wantFan(t, e, r, "after the root", "x y", "z")
		fanEnd(e, r, "y", "done")
		fanTick(e, r)
		wantFan(t, e, r, "after y", "x z", "")
	})
	for _, state := range []string{"waiting_for_budget", "retrying"} {
		t.Run("a step that is "+state+" holds its lane", func(t *testing.T) {
			e := fanEngine(t, 2)
			r := fanRun(t, e, three...)
			fanTick(e, r)
			fanEnd(e, r, "root", "done")
			fanTick(e, r)
			fanEnd(e, r, "x", state)
			r.getStep("x.md").Next = time.Now().Add(time.Hour)
			fanTick(e, r)
			wantFan(t, e, r, "while x waits", "y", "z")
			r.getStep("x.md").Next = time.Time{}
			fanTick(e, r)
			wantFan(t, e, r, "when x goes on", "x y", "z")
		})
	}
	t.Run("a branch at work does not pass an earlier one that is ready", func(t *testing.T) {
		e := fanEngine(t, 2)
		r := fanRun(t, e, append(slices.Clone(three), "deep b y")...)
		fanTick(e, r)
		fanEnd(e, r, "root", "done")
		fanTick(e, r)
		fanEnd(e, r, "y", "done")
		fanTick(e, r)
		wantFan(t, e, r, "after y", "x z", "deep")
	})
	t.Run("a step that ends at its launch frees the lane", func(t *testing.T) {
		e := fanEngine(t, 1)
		r := fanRun(t, e, "x a", "y b")
		fanTick(e, r)
		fanEnd(e, r, "x", "canceled")
		fanTick(e, r)
		wantFan(t, e, r, "after a cancel", "y", "")
	})
}

// TestFanOutWaitsForLane: only a step that would start now but for a lane says
// that it waits for one.
func TestFanOutWaitsForLane(t *testing.T) {
	for name, test := range map[string]struct {
		change func(e *engine, r *run)
		want   string
	}{
		"no lane is free":               {func(*engine, *run) {}, "y z"},
		"a lane is free":                {func(e *engine, r *run) { e.s.values["chains"]["max_parallel_chains"] = 2 }, "z"},
		"the run is paused":             {func(_ *engine, r *run) { r.Paused = true }, ""},
		"the step before it runs again": {func(_ *engine, r *run) { r.getStep("root.md").Status = "running" }, ""},
		"another run works": {func(e *engine, r *run) {
			e.runs = append(e.runs, &run{ID: "older", Started: time.Now().Add(-time.Hour), Steps: []*step{{Name: "other.md", Status: "running"}}})
		}, ""},
		"the stop time came": {func(_ *engine, r *run) { r.Stop = time.Now().Add(-time.Second) }, ""},
		"nothing starts":     {func(e *engine, _ *run) { e.fault = fmt.Errorf("the state was not saved") }, ""},
		"one has a worker":   {func(e *engine, r *run) { e.workers[job{r.ID, "y.md"}] = func() {} }, "z"},
		"one waits for a time": {func(_ *engine, r *run) {
			r.getStep("y.md").Next = time.Now().Add(time.Hour)
		}, "z"},
		"the step before it failed": {func(_ *engine, r *run) {
			r.getStep("root.md").Status = "failed"
			r.getStep("y.md").RequiresSuccess = boolRef(true)
		}, "z"},
	} {
		t.Run(name, func(t *testing.T) {
			e := fanEngine(t, 1)
			r := fanRun(t, e, "root a", "x a root", "y b root", "z c root", "deep b y")
			fanTick(e, r)
			fanEnd(e, r, "root", "done")
			fanTick(e, r)
			test.change(e, r)
			if got := fanSteps(e, r, "lane"); got != test.want {
				t.Fatalf("waiting for a lane: %q, want %q", got, test.want)
			}
		})
	}
}

// TestFanOutFailure: how one follower ends changes only what is behind it.
func TestFanOutFailure(t *testing.T) {
	lines := []string{"root a", "x a root", "y b root", "after a x", "strict! c x", "beside b y"}
	start := func(t *testing.T) (*engine, *run) {
		e := fanEngine(t, 4)
		r := fanRun(t, e, lines...)
		fanTick(e, r)
		fanEnd(e, r, "root", "done")
		fanTick(e, r)
		wantFan(t, e, r, "after the root", "x y", "")
		return e, r
	}
	t.Run("failed", func(t *testing.T) {
		e, r := start(t)
		fanEnd(e, r, "x", "failed")
		fanTick(e, r)
		wantFan(t, e, r, "after x failed", "y after", "")
		if got := fanSteps(e, r, "skipped"); got != "strict" {
			t.Fatalf("skipped: %s", got)
		}
		fanEnd(e, r, "y", "done")
		fanTick(e, r)
		wantFan(t, e, r, "after y", "after beside", "")
	})
	t.Run("canceled", func(t *testing.T) {
		e, r := start(t)
		fanEnd(e, r, "x", "canceled")
		fanTick(e, r)
		wantFan(t, e, r, "after x was canceled", "y", "")
		if got := fanSteps(e, r, "skipped"); got != "after strict" {
			t.Fatalf("skipped: %s", got)
		}
	})
	t.Run("the root failed", func(t *testing.T) {
		e := fanEngine(t, 4)
		r := fanRun(t, e, "root a", "x a root", "y! b root")
		fanTick(e, r)
		fanEnd(e, r, "root", "failed")
		fanTick(e, r)
		wantFan(t, e, r, "after the root failed", "x", "")
		if got := fanSteps(e, r, "skipped"); got != "y" {
			t.Fatalf("skipped: %s", got)
		}
		if failed := r.getStep("x.md").FailedParents; len(failed) != 1 {
			t.Fatalf("x is not told of the failure: %+v", failed)
		}
	})
	t.Run("Retry while the other runs", func(t *testing.T) {
		e, r := start(t)
		fanEnd(e, r, "x", "canceled")
		fanTick(e, r)
		must(t, e.control(r, r.getStep("x.md"), "retry"))
		if got := fmt.Sprint(runStatuses(r)); got != "[done queued running queued queued queued]" {
			t.Fatalf("after Retry: %s", got)
		}
		fanTick(e, r)
		wantFan(t, e, r, "after Retry", "x y", "")
	})
}

// TestFanOutDiamond: a join behind a split waits for all of it.
func TestFanOutDiamond(t *testing.T) {
	for name, test := range map[string]struct {
		join, left string
		want       string
	}{
		"both are done":                {"join", "done", "running"},
		"one failed":                   {"join", "failed", "running"},
		"one failed, requires success": {"join!", "failed", "skipped"},
		"one was canceled":             {"join", "canceled", "skipped"},
	} {
		t.Run(name, func(t *testing.T) {
			e := fanEngine(t, 2)
			r := fanRun(t, e, "root a", "left a root", "right b root", test.join+" a left right")
			fanTick(e, r)
			fanEnd(e, r, "root", "done")
			fanTick(e, r)
			join := r.getStep("join.md")
			if test.left == "done" {
				fanEnd(e, r, "right", "done")
				fanTick(e, r)
				if join.Status != "queued" || fanSteps(e, r, "lane") != "" {
					t.Fatalf("before left ended the join is %s", join.Status)
				}
				fanEnd(e, r, "left", "done")
			} else {
				fanEnd(e, r, "right", "done")
				fanEnd(e, r, "left", test.left)
			}
			fanTick(e, r)
			if join.Status != test.want {
				t.Fatalf("the join is %s, want %s", join.Status, test.want)
			}
			if refs := stepParents(r, join); len(refs) != 2 || refs[0].Step != "left.md" || refs[1].Step != "right.md" {
				t.Fatalf("the join is told of %v", refs)
			}
			if test.want != "running" {
				return
			}
			note, err := joinPreamble(e.s, job{r.ID, join.Name}, attemptInput{parents: stepParents(r, join), lanes: map[string]string{"left.md": "a", "right.md": "b"}})
			must(t, err)
			if !strings.Contains(note, "left") || !strings.Contains(note, "right") {
				t.Fatalf("the note of the join does not name both: %s", note)
			}
			// A join that runs behind a failed parent is told of it, and only of it.
			told, err := parentNote(e.s, e.failedParents(stepParents(r, join)))
			must(t, err)
			if failed := join.FailedParents; test.left != "failed" {
				if len(failed) != 0 || told != "" {
					t.Fatalf("the join is told of a failure that was none: %+v, %q", failed, told)
				}
			} else if len(failed) != 1 || failed[0].Step != "left.md" || failed[0].Status != "failed" || !strings.Contains(told, "- left failed") || strings.Contains(told, "- right ") {
				t.Fatalf("the join is told of %+v: %q", failed, told)
			}
		})
	}
}
