package main

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

var _ = registerEventLines("step.moved info chain stop_at entry source?")

// atWork makes a step of the newest run one that made an attempt and runs.
func atWork(e *engine, name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.runs[0]
	p := r.getStep(name)
	p.Status, p.Attempts = "running", 1
	e.workers[job{r.ID, name}] = func() {}
}

// advanceRun moves the steps of the oldest run on, without starting any.
func advanceRun(t *testing.T, e *engine, now time.Time) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.runs[len(e.runs)-1]
	if e.advance(r, false, now) {
		must(t, e.persist(r))
	}
}

// chainNames are the prompts of the chain, in order, with their labels.
func chainNames(e *engine) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	labels := queueLabels(e.queue)
	var names []string
	for _, entry := range e.queue.Entries {
		names = append(names, labels[entry.ID]+" "+entry.Name)
	}
	return fmt.Sprint(names)
}

// statesOfRun are the states of the steps of the oldest run, in order.
func statesOfRun(e *engine) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	var states []string
	for _, p := range e.runs[len(e.runs)-1].Steps {
		states = append(states, p.Status)
	}
	return fmt.Sprint(states)
}

// closingChain has a run of three steps that started at 07:00, half an hour
// before the working hours close: first.md is at work, and second.md and
// third.md behind it on a line of their own made no attempt.
func closingChain(t *testing.T) (*engine, *settings) {
	t.Helper()
	e, s := chainEngine(t, nil)
	second := queuedPrompt(2, "second.md", "b", "upload", "", "Second")
	e.mu.Lock()
	withQueue(t, e, queuedPrompt(1, "first.md", "a", "upload", "", "First"), second, queuedPrompt(3, "third.md", "b", "upload", "", "Third", second.entry.ID))
	e.mu.Unlock()
	chainTick(e, saturday(s, "07:00:00"))
	wantChainRuns(t, e, 1, "first.md", "second.md", "third.md")
	atWork(e, "first.md")
	return e, s
}

// TestChainClosingTime: what made no attempt when the working hours close goes
// back to the front of the chain, with its links, and starts in the next hours
// without a person.
func TestChainClosingTime(t *testing.T) {
	got := captureEvents(t)
	e, s := closingChain(t)
	addToChain(t, e, 4, "later.md")
	advanceRun(t, e, saturday(s, "07:29:59"))
	if states := statesOfRun(e); states != "[running queued queued]" {
		t.Fatalf("before closing time: %s", states)
	}
	advanceRun(t, e, saturday(s, "07:30:00"))
	if states, chain := statesOfRun(e), chainNames(e); states != "[running moved moved]" || chain != "[1b second.md 2b third.md 1c4 later.md]" {
		t.Fatalf("at closing time: %s, chain %s", states, chain)
	}
	e.mu.Lock()
	r := e.runs[0]
	back, behind := e.queue.Entries[0], e.queue.Entries[1]
	note := r.getStep("second.md").Events[len(r.getStep("second.md").Events)-1].Note
	retry := e.control(r, r.getStep("second.md"), "retry")
	finished := r.Finished
	e.mu.Unlock()
	if back.WentOn == nil || *back.WentOn != (stepRef{r.ID, "second.md"}) || back.From != "run" || len(behind.After) != 1 || behind.After[0] != back.ID || note != "The working hours closed before it started" || !finished.IsZero() {
		t.Fatalf("what went on: %+v, %+v, note %q", back, behind, note)
	}
	if retry == nil {
		t.Fatal("a step that went on in the chain can be retried in its run, so it would run twice")
	}
	if moved, missed := got.named("step.moved"), got.named("step.not_started"); len(moved) != 2 || !is(moved[0], "entry", back.ID) || len(missed) != 0 {
		t.Fatalf("moved: %+v, not started: %+v", moved, missed)
	}
	// When they start is the rule of the chain (TestChainWhen); the link between them holds.
	if when := whenOf(t, e, saturday(s, "07:30:00")); fmt.Sprint(when["third.md"]["after"]) != "[1b second.md]" || when["second.md"]["after"] != nil {
		t.Fatalf("when = %v", when)
	}
	stepEnds(t, e, r.ID, "first.md", "done", saturday(s, "07:40:00"))
	advanceRun(t, e, saturday(s, "07:40:01"))
	chainTick(e, saturday(s, "07:40:02"))
	wantChainRuns(t, e, 1)
	chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
	wantChainRuns(t, e, 2, "second.md", "third.md", "later.md")
}

// TestChainClosingRestart: a stop between the two writes. The chain has the
// prompts and the run does not know it yet: nothing is lost and nothing is
// there twice.
func TestChainClosingRestart(t *testing.T) {
	e, s := closingChain(t)
	advanceRun(t, e, saturday(s, "07:30:00"))
	e.mu.Lock()
	for _, p := range e.runs[0].Steps[1:] {
		p.Status, p.Finished = "queued", time.Time{}
	}
	e.mu.Unlock()
	advanceRun(t, e, saturday(s, "07:30:05"))
	if states, chain := statesOfRun(e), chainNames(e); states != "[running moved moved]" || chain != "[1b second.md 2b third.md]" {
		t.Fatalf("after the second time: %s, chain %s", states, chain)
	}
}

// TestChainClosingLink: a step behind one that is still finishing goes on in
// the chain and waits for that step of the run.
func TestChainClosingLink(t *testing.T) {
	e, s := chainEngine(t, nil)
	first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
	e.mu.Lock()
	second := queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID)
	second.entry.RequiresSuccess = true
	withQueue(t, e, first, second)
	e.mu.Unlock()
	chainTick(e, saturday(s, "07:00:00"))
	atWork(e, "first.md")
	advanceRun(t, e, saturday(s, "07:30:00"))
	run := newestRun(e)
	when := whenOf(t, e, saturday(s, "07:30:00"))["second.md"]
	if chain := chainNames(e); chain != "[2a second.md]" || when["code"] != "after" || fmt.Sprint(when["after"]) != "[first.md]" {
		t.Fatalf("chain %s, when = %v", chain, when)
	}
	stepEnds(t, e, run, "first.md", "failed", saturday(s, "07:40:00"))
	if when = whenOf(t, e, saturday(s, "07:40:00"))["second.md"]; when["code"] != "blocked" || when["issue"] != "first failed" {
		t.Fatalf("after the step failed, when = %v", when)
	}
}

// TestChainClosingByName: a file that ran by its name goes on in the chain
// too, and the next start does not take the file a second time.
func TestChainClosingByName(t *testing.T) {
	e, s := chainEngine(t, func(c config) { c["folders"]["schedule_by_name"] = true })
	scheduleFile(t, s, "1a-task.md", "Task")
	chainTick(e, saturday(s, "07:00:00"))
	wantChainRuns(t, e, 1, "1a-task.md")
	advanceRun(t, e, saturday(s, "07:30:00"))
	e.mu.Lock()
	entry := e.queue.Entries[0]
	e.mu.Unlock()
	if entry.Name != "1a-task.md" || entry.File != "1a-task.md" || entry.Chain != "a" {
		t.Fatalf("the file in the chain: %+v", entry)
	}
	advanceRun(t, e, saturday(s, "07:30:01"))
	chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
	wantChainRuns(t, e, 2, "1a-task.md")
}

// TestChainClosingNameTaken: the name is taken in the chain by now.
func TestChainClosingNameTaken(t *testing.T) {
	e, s := closingChain(t)
	addToChain(t, e, 5, "second.md")
	advanceRun(t, e, saturday(s, "07:30:00"))
	if chain := chainNames(e); chain != "[1b second-2.md 2b third.md 1c5 second.md]" {
		t.Fatalf("chain %s", chain)
	}
}

// switchRun pauses or resumes the oldest run, as the operator does.
func switchRun(t *testing.T, e *engine, action string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	must(t, e.control(e.runs[len(e.runs)-1], nil, action))
}

// TestChainClosingPaused: who pauses a run decides when its steps go on.
// Closing time does nothing to a paused run of the chain, also over a restart,
// and the chain stays behind it. Resume applies the rule of that moment.
func TestChainClosingPaused(t *testing.T) {
	t.Run("closing time leaves the steps, the run and the chain behind it", func(t *testing.T) {
		e, s := closingChain(t)
		switchRun(t, e, "pause")
		advanceRun(t, e, saturday(s, "07:30:00"))
		addToChain(t, e, 4, "later.md")
		chainTick(e, saturday(s, "00:31:00").AddDate(0, 0, 1)) // Sunday, inside the next working hours
		e.mu.Lock()
		paused, unfinished, runs := e.runs[len(e.runs)-1].Paused, e.runs[len(e.runs)-1].Finished.IsZero(), len(e.runs)
		e.mu.Unlock()
		if states, chain := statesOfRun(e), chainNames(e); states != "[running queued queued]" || chain != "[1c4 later.md]" || !paused || !unfinished || runs != 1 {
			t.Fatalf("%s, chain %s, paused %v, unfinished %v, %d runs", states, chain, paused, unfinished, runs)
		}
	})
	t.Run("a restart while paused changes nothing, and Resume after the stop time sends them on", func(t *testing.T) {
		e, s := closingChain(t)
		switchRun(t, e, "pause")
		stepEnds(t, e, newestRun(e), "first.md", "done", saturday(s, "07:20:00"))
		advanceRun(t, e, saturday(s, "07:30:00"))
		e.close()
		again := idleEngine(t, s)
		advanceRun(t, again, saturday(s, "09:00:00"))
		if states, chain := statesOfRun(again), chainNames(again); states != "[done queued queued]" || chain != "[]" {
			t.Fatalf("after the restart: %s, chain %s", states, chain)
		}
		switchRun(t, again, "resume")
		advanceRun(t, again, saturday(s, "09:00:05"))
		advanceRun(t, again, saturday(s, "09:00:06"))
		again.mu.Lock()
		finished := !again.runs[0].Finished.IsZero()
		again.mu.Unlock()
		if states, chain := statesOfRun(again), chainNames(again); states != "[done moved moved]" || chain != "[1b second.md 2b third.md]" || !finished {
			t.Fatalf("after Resume: %s, chain %s, finished %v", states, chain, finished)
		}
	})
	t.Run("Resume inside the hours of the run just goes on", func(t *testing.T) {
		e, s := closingChain(t)
		switchRun(t, e, "pause")
		advanceRun(t, e, saturday(s, "07:10:00"))
		switchRun(t, e, "resume")
		advanceRun(t, e, saturday(s, "07:20:00"))
		if states, chain := statesOfRun(e), chainNames(e); states != "[running queued queued]" || chain != "[]" {
			t.Fatalf("%s, chain %s", states, chain)
		}
	})
	t.Run("a paused recurring run keeps its own rule", func(t *testing.T) {
		e, s := closingChain(t)
		e.mu.Lock()
		e.runs[0].Origin = &origin{ScheduleID: "weekly"}
		e.mu.Unlock()
		switchRun(t, e, "pause")
		advanceRun(t, e, saturday(s, "07:30:00"))
		if states := statesOfRun(e); states != "[running not_started not_started]" {
			t.Fatal(states)
		}
	})
}

// TestChainClosingKeeps: what does not go back to the chain.
func TestChainClosingKeeps(t *testing.T) {
	t.Run("a step that a person stopped", func(t *testing.T) {
		e, s := closingChain(t)
		e.mu.Lock()
		r := e.runs[0]
		must(t, e.control(r, r.getStep("second.md"), "cancel"))
		e.mu.Unlock()
		advanceRun(t, e, saturday(s, "07:30:00"))
		if states, chain := statesOfRun(e), chainNames(e); states != "[running canceled skipped]" || chain != "[]" {
			t.Fatalf("%s, chain %s", states, chain)
		}
	})
	t.Run("a recurring run keeps its own rule", func(t *testing.T) {
		e, s := closingChain(t)
		e.mu.Lock()
		e.runs[0].Origin = &origin{ScheduleID: "weekly"}
		e.mu.Unlock()
		advanceRun(t, e, saturday(s, "07:30:00"))
		if states, chain := statesOfRun(e), chainNames(e); states != "[running not_started not_started]" || chain != "[]" {
			t.Fatalf("%s, chain %s", states, chain)
		}
	})
	t.Run("without a weekday they still go on, and say that nothing starts them", func(t *testing.T) {
		e, s := closingChain(t)
		none := *s
		none.values = cloneConfig(s.values)
		none.values["schedule"]["days"] = []string{}
		e.mu.Lock()
		e.s = &none
		e.mu.Unlock()
		advanceRun(t, e, saturday(s, "07:30:00"))
		// The first page asks its known question, Run now, Open settings or Move
		// to drafts, because the status says that no working hours come.
		if states, when := statesOfRun(e), whenOf(t, e, saturday(s, "07:30:00")); states != "[running moved moved]" || when["second.md"]["code"] != "none" || when["third.md"]["code"] != "none" {
			t.Fatalf("%s, %v", states, when)
		}
		if nightly := statusNightly(t, e); nightly["ok"] != false || nightly["code"] != "no_days" {
			t.Fatalf("the status says %v", nightly)
		}
	})
	t.Run("a chain that cannot be saved leaves them to a person", func(t *testing.T) {
		e, s := closingChain(t)
		e.mu.Lock()
		e.queueFault = errors.New("the disk is full")
		e.mu.Unlock()
		advanceRun(t, e, saturday(s, "07:30:00"))
		if states := statesOfRun(e); states != "[running not_started not_started]" {
			t.Fatal(states)
		}
	})
	t.Run("running an earlier step again does not take them back", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
		e.mu.Lock()
		withQueue(t, e, first, queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID))
		e.mu.Unlock()
		chainTick(e, saturday(s, "07:00:00"))
		atWork(e, "first.md")
		advanceRun(t, e, saturday(s, "07:30:00"))
		run := newestRun(e)
		stepEnds(t, e, run, "first.md", "done", saturday(s, "07:40:00"))
		e.mu.Lock()
		r := e.getRun(run)
		must(t, e.control(r, r.getStep("first.md"), "rerun"))
		e.mu.Unlock()
		if states := statesOfRun(e); states != "[queued moved]" {
			t.Fatal(states)
		}
	})
}
