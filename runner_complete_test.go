package main

import (
	"os"
	"path/filepath"
	"testing"
)

var _ = registerEventLines("step.answer_not_saved warn file source?")

// canceledChain is a run of a.md and b.md (b.md runs after a.md, by default)
// with c.md in the chain behind a.md. a.md is at work and then canceled, and a
// folder with a file in it stands where its answer goes.
func canceledChain(t *testing.T) (e *engine, s *settings, id string) {
	t.Helper()
	e, s = chainEngine(t, nil)
	a := queuedPrompt(1, "a.md", "a", "upload", "", "A")
	b := queuedPrompt(2, "b.md", "a", "upload", "", "B", a.entry.ID)
	e.mu.Lock()
	withQueue(t, e, a, b)
	e.mu.Unlock()
	chainTick(e, saturday(s, "00:01:00"))
	id = newestRun(e)
	addAfter(t, e, "c.md", nil, stepRef{id, "a.md"})
	atWork(e, "a.md")
	cancelStep(t, e, id, "a.md")
	return e, s, id
}

// blockAnswer puts a folder with a file in it where the answer of a step goes.
func blockAnswer(t *testing.T, s *settings, id, name string) {
	t.Helper()
	answer := filepath.Join(s.folder("results"), id, name)
	must(t, os.MkdirAll(answer, 0750))
	write(t, filepath.Join(answer, "keep"), "a folder in place of the answer")
}

// TestCanceledStaysCanceledWhenAnswerNotSaved: cancel means stop. A canceled
// step whose answer cannot be saved stays canceled, so what waits for it does
// not run; only a step that was not canceled fails.
func TestCanceledStaysCanceledWhenAnswerNotSaved(t *testing.T) {
	for _, restart := range []bool{false, true} {
		name := "plain"
		if restart {
			name = "after a restart"
		}
		t.Run(name, func(t *testing.T) {
			got := captureEvents(t)
			e, s, id := canceledChain(t)
			blockAnswer(t, s, id, "a.md")
			e.complete(job{id, "a.md"}, s, outcome{answer: "partial"}, attemptEnd{})
			if restart {
				e.close()
				e = idleEngine(t, s)
			}
			if states := statesOfRun(e); states != "[canceled queued]" {
				t.Fatalf("states after complete: %s", states)
			}
			advanceRun(t, e, saturday(s, "00:05:00"))
			e.mu.Lock()
			r := e.getRun(id)
			b := r.getStep("b.md")
			a := r.getStep("a.md")
			if a.Status != "canceled" || b.Status != "skipped" {
				t.Errorf("a is %s, b is %s", a.Status, b.Status)
			} else if note := b.Events[len(b.Events)-1].Note; note != "Skipped: the previous step was canceled" {
				t.Errorf("note of b: %q", note)
			}
			_, refused := e.requeues(r, b, "retry")
			e.mu.Unlock()
			if refused == nil {
				t.Error("Retry of b is offered behind a canceled step")
			}
			when := whenOf(t, e, saturday(s, "00:05:01"))["c.md"]
			if when["code"] != "blocked" || when["reason"] != "parent_canceled" {
				t.Errorf("when of c.md = %v", when)
			}
			if restart {
				return // the log of the first engine holds the records
			}
			if skipped := oneAbout(t, got, "step.skipped", "b.md"); !is(skipped, "reason", "parent_canceled") {
				t.Errorf("skipped: %+v", skipped)
			}
			saved := oneAbout(t, got, "step.answer_not_saved", "a.md")
			if !is(saved, "file", "a.md") || saved.Data["err"] == nil {
				t.Errorf("answer_not_saved: %+v", saved)
			}
			if failed := about(got, "step.failed", "a.md"); len(failed) != 0 {
				t.Errorf("step.failed about a.md: %+v", failed)
			}
		})
	}
}

// TestCanceledAnswerSaved is the control: a canceled step whose answer is
// saved writes no record about it. A step that was not canceled and cannot
// save its answer still fails.
func TestCanceledAnswerSaved(t *testing.T) {
	t.Run("canceled and saved", func(t *testing.T) {
		got := captureEvents(t)
		e, s, id := canceledChain(t)
		e.complete(job{id, "a.md"}, s, outcome{answer: "partial"}, attemptEnd{})
		if states := statesOfRun(e); states != "[canceled queued]" {
			t.Fatalf("states: %s", states)
		}
		if _, err := os.Stat(filepath.Join(s.folder("results"), id, "a.md")); err != nil {
			t.Errorf("answer: %v", err)
		}
		if saved := about(got, "step.answer_not_saved", "a.md"); len(saved) != 0 {
			t.Errorf("records: %+v", saved)
		}
	})
	t.Run("not canceled and not saved", func(t *testing.T) {
		got := captureEvents(t)
		e, s, id := canceledChain(t)
		e.mu.Lock()
		e.getRun(id).getStep("a.md").Status = "running"
		e.mu.Unlock()
		blockAnswer(t, s, id, "a.md")
		e.complete(job{id, "a.md"}, s, outcome{answer: "partial"}, attemptEnd{})
		if states := statesOfRun(e); states != "[failed queued]" {
			t.Fatalf("states: %s", states)
		}
		if saved := about(got, "step.answer_not_saved", "a.md"); len(saved) != 0 {
			t.Errorf("records: %+v", saved)
		}
		if failed := oneAbout(t, got, "step.failed", "a.md"); !is(failed, "cause", "result_not_saved") {
			t.Errorf("failed: %+v", failed)
		}
	})
}
