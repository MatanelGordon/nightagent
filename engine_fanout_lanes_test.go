package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestFanOutCanceledHoldsLane: a canceled step holds its lane until its worker
// has ended, and then the next one starts by itself.
func TestFanOutCanceledHoldsLane(t *testing.T) {
	t.Run("in its run", func(t *testing.T) {
		e := fanEngine(t, 1)
		r := fanRun(t, e, "x a", "y b")
		fanTick(e, r)
		must(t, e.control(r, r.getStep("x.md"), "cancel"))
		for range 2 {
			fanTick(e, r)
			wantFan(t, e, r, "while the worker of x ends", "", "y")
		}
		delete(e.workers, job{r.ID, "x.md"})
		fanTick(e, r)
		wantFan(t, e, r, "after the worker of x ended", "y", "")
	})
	t.Run("in the run before", func(t *testing.T) {
		e := fanEngine(t, 1)
		before := fanRun(t, e, "x a")
		fanTick(e, before)
		must(t, e.control(before, before.getStep("x.md"), "cancel"))
		fanTick(e, before)
		if before.Finished.IsZero() {
			t.Fatal("the run did not finish with its canceled step")
		}
		r := fanRun(t, e, "y a")
		fanTick(e, r)
		wantFan(t, e, r, "while the worker of x ends", "", "y")
		delete(e.workers, job{before.ID, "x.md"})
		fanTick(e, r)
		wantFan(t, e, r, "after the worker of x ended", "y", "")
	})
	t.Run("with real workers", func(t *testing.T) {
		command, out := fanHarness(t, "1")
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = command
			c["chains"]["max_parallel_chains"] = 1
			c["folders"]["schedule_by_name"] = false
		})
		e := engineFor(t, s)
		t.Cleanup(e.close)
		e.mu.Lock()
		id := fanRun(t, e, "x a", "y b").ID
		e.mu.Unlock()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if raw, err := os.ReadFile(out); err == nil && strings.Contains(string(raw), "start Work of x") {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("x did not start")
			}
		}
		locked(e, id, func(r *run) { must(t, e.control(r, r.getStep("x.md"), "cancel")) })
		done := finish(t, e, id, ended)
		if x, y := done.getStep("x.md"), done.getStep("y.md"); x.Status != "canceled" || y.Status != "done" || y.Attempts != 1 {
			t.Fatalf("x is %s and y is %s after %d attempts", x.Status, y.Status, y.Attempts)
		}
	})
}

// TestFanOutLanesLowered: with fewer lanes than steps at work those finish, and
// nothing starts until fewer than the new limit are held.
func TestFanOutLanesLowered(t *testing.T) {
	e := fanEngine(t, 3)
	r := fanRun(t, e, "x a", "y b", "z c", "next d")
	fanTick(e, r)
	wantFan(t, e, r, "with three lanes", "x y z", "next")
	e.s.values["chains"]["max_parallel_chains"] = 1
	fanTick(e, r)
	wantFan(t, e, r, "with one lane", "x y z", "next")
	fanEnd(e, r, "x", "done")
	fanTick(e, r)
	wantFan(t, e, r, "after x", "y z", "next")
	fanEnd(e, r, "y", "retrying")
	fanTick(e, r)
	wantFan(t, e, r, "when y is tried again", "y z", "next")
	fanEnd(e, r, "z", "done")
	fanTick(e, r)
	wantFan(t, e, r, "after z", "y", "next")
	fanEnd(e, r, "y", "done")
	fanTick(e, r)
	wantFan(t, e, r, "after y", "next", "")
}

// TestFanOutSameLetter: lanes count steps, so two that are ready on the same
// letter take two lanes.
func TestFanOutSameLetter(t *testing.T) {
	for lanes, want := range map[int][2]string{1: {"x", "y"}, 2: {"x y", ""}} {
		e := idleEngine(t, quietSettings(t, func(c config) { c["chains"]["max_parallel_chains"] = lanes }))
		e.mu.Lock()
		r := fanRun(t, e, "root a", "x a root", "y a root")
		fanTick(e, r)
		fanEnd(e, r, "root", "done")
		fanTick(e, r)
		running, waiting := fanSteps(e, r, "running"), fanSteps(e, r, "lane")
		e.mu.Unlock()
		if running != want[0] || waiting != want[1] {
			t.Errorf("with %d lanes: running %q, waiting for a lane %q, want %q", lanes, running, waiting, want)
		}
	}
}

// TestFanOutLaunchFails: a launch whose state cannot be saved holds no lane and
// starts nothing else. Once the state can be saved again, every lane is free.
func TestFanOutLaunchFails(t *testing.T) {
	e := fanEngine(t, 2)
	r := fanRun(t, e, "x a", "y b", "z c")
	saved, err := os.ReadFile(e.statePath(r.ID))
	must(t, err)
	folderInPlace(t, e, r.ID)
	fanTick(e, r)
	if held := len(e.workers); e.fault == nil || held != 0 {
		t.Fatalf("fault %v, %d workers", e.fault, held)
	}
	wantFan(t, e, r, "after the launch that failed", "", "")
	must(t, os.RemoveAll(e.statePath(r.ID)))
	must(t, os.WriteFile(e.statePath(r.ID), saved, 0600))
	e.fault = nil
	fanTick(e, r)
	wantFan(t, e, r, "when the state can be saved", "x y", "z")
}

// TestFanOutRetryWaitsForLane: a step that is tried again with Retry while every
// lane is taken waits like the others, and the free lane goes by the order.
func TestFanOutRetryWaitsForLane(t *testing.T) {
	e := fanEngine(t, 1)
	r := fanRun(t, e, "x a", "y b", "z c")
	fanTick(e, r)
	fanEnd(e, r, "x", "failed")
	fanTick(e, r)
	wantFan(t, e, r, "after x failed", "y", "z")
	must(t, e.control(r, r.getStep("x.md"), "retry"))
	fanTick(e, r)
	wantFan(t, e, r, "after Retry of x", "y", "x z")
	fanEnd(e, r, "y", "done")
	fanTick(e, r)
	wantFan(t, e, r, "after y", "x", "z")
}
