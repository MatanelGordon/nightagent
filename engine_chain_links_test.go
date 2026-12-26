package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"
)

// newestRun is the ID of the newest run.
func newestRun(e *engine) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runs[0].ID
}

// stepEnds ends a step of a run, and the run with its last step.
func stepEnds(t *testing.T, e *engine, id, name, state string, now time.Time) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(id)
	delete(e.workers, job{id, name})
	transition(r, r.getStep(name), change{state: state}, now)
	r.Finished = now
	for _, p := range r.Steps {
		if !terminal(p.Status) {
			r.Finished = time.Time{}
		}
	}
	must(t, e.persist(r))
}

// afterStep is the body that adds a prompt which waits for a step of a run.
func afterStep(name, run, step string) string {
	body, _ := json.Marshal(map[string]any{"name": name, "content": "Work of " + name, "after_steps": []stepRef{{run, step}}})
	return string(body)
}

// linkedChain has first.md at work in a run, and second.md in the chain behind it.
func linkedChain(t *testing.T) (e *engine, s *settings, run, second string) {
	t.Helper()
	e, s = chainEngine(t, nil)
	addToChain(t, e, 1, "first.md")
	chainTick(e, saturday(s, "00:01:00"))
	wantChainRuns(t, e, 1, "first.md")
	run = newestRun(e)
	answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("second.md", run, "first.md")), http.StatusCreated, "")
	return e, s, run, answer["entry"].(map[string]any)["id"].(string)
}

// TestChainLink: a prompt can wait for a step that already started, so a chain
// grows step by step inside the working hours.
func TestChainLink(t *testing.T) {
	e, s := chainEngine(t, nil)
	addToChain(t, e, 1, "first.md")
	chainTick(e, saturday(s, "00:01:00"))
	run := newestRun(e)
	steps := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["steps"].([]any)
	if pick := steps[0].(map[string]any); len(steps) != 1 || pick["run"] != run || pick["step"] != "first.md" || pick["chain"] != "c1" || pick["number"] != float64(1) || pick["status"] != "queued" {
		t.Fatalf("the steps that can be picked: %v", steps)
	}
	entry := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("second.md", run, "first.md")), http.StatusCreated, "")["entry"].(map[string]any)
	when := entry["when"].(map[string]any)
	if entry["chain"] != "c1" || entry["label"] != "2c1" || when["code"] != "after" || fmt.Sprint(when["after"]) != "[first.md]" {
		t.Fatalf("the prompt behind a step that runs: %v", entry)
	}
	if left := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["steps"].([]any); len(left) != 0 {
		t.Fatalf("a step that a prompt waits for can still be picked: %v", left)
	}
	chainTick(e, saturday(s, "00:02:00"))
	wantChainRuns(t, e, 1, "first.md")
	stepEnds(t, e, run, "first.md", "done", saturday(s, "00:03:00"))
	chainTick(e, saturday(s, "00:03:01"))
	wantChainRuns(t, e, 2, "second.md")
	e.mu.Lock()
	defer e.mu.Unlock()
	if p := e.runs[0].Steps[0]; len(p.AfterSteps) != 1 || p.AfterSteps[0] != (stepRef{run, "first.md"}) || p.Number != 2 || p.Chain != "c1" {
		t.Fatalf("the step keeps what it waited for: %+v", p)
	}
}

// TestChainLinkFailed: the step it waits for failed. The prompt stays and says
// so, what waits for it waits with it, and the rest of the chain goes on. Run
// anyway drops the link.
func TestChainLinkFailed(t *testing.T) {
	got := captureEvents(t)
	e, s, run, second := linkedChain(t)
	body, _ := json.Marshal(map[string]any{"name": "third.md", "content": "Third", "after": []string{second}})
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", string(body)), http.StatusCreated, "")
	addToChain(t, e, 4, "free.md")
	stepEnds(t, e, run, "first.md", "failed", saturday(s, "00:03:00"))
	for i := range 3 {
		chainTick(e, saturday(s, "00:03:01").Add(time.Duration(i)*time.Second))
	}
	wantChainRuns(t, e, 2, "free.md")
	when := whenOf(t, e)
	step, _ := when["second.md"]["step"].(map[string]any)
	if when["second.md"]["code"] != "blocked" || when["second.md"]["issue"] != "first failed" || step["run"] != run || step["step"] != "first.md" || when["second.md"]["retry"] != true || when["third.md"]["code"] != "after" {
		t.Fatalf("when = %v", when)
	}
	if held := got.named("queue.held"); len(held) != 1 || !is(held[0], "file", "second.md") || !is(held[0], "behind", 1) {
		t.Fatalf("held: %+v", held)
	}
	endRun(t, e, saturday(s, "00:04:00"))
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+second, `{"after_steps":[]}`), http.StatusOK, "")
	if when = whenOf(t, e); when["second.md"]["code"] != "next" {
		t.Fatalf("after Run anyway, when = %v", when)
	}
	chainTick(e, saturday(s, "00:04:01"))
	wantChainRuns(t, e, 3, "second.md", "third.md")
}

// TestChainLinkRetry: the failed step is retried, and when it is done the
// prompt behind it starts.
func TestChainLinkRetry(t *testing.T) {
	e, s, run, _ := linkedChain(t)
	stepEnds(t, e, run, "first.md", "failed", saturday(s, "00:03:00"))
	chainTick(e, saturday(s, "00:03:01"))
	e.mu.Lock()
	r := e.getRun(run)
	must(t, e.control(r, r.getStep("first.md"), "retry"))
	e.mu.Unlock()
	if when := whenOf(t, e); when["second.md"]["code"] != "after" {
		t.Fatalf("while the step runs again, when = %v", when)
	}
	chainTick(e, saturday(s, "00:03:02"))
	wantChainRuns(t, e, 1, "first.md")
	stepEnds(t, e, run, "first.md", "done", saturday(s, "00:05:00"))
	chainTick(e, saturday(s, "00:05:01"))
	wantChainRuns(t, e, 2, "second.md")
}

// TestChainLinkGone: the run was removed from the history. The link counts as
// not met, and only Run anyway leads on.
func TestChainLinkGone(t *testing.T) {
	e, s, _, second := linkedChain(t)
	e.mu.Lock()
	e.runs = nil
	e.mu.Unlock()
	when := whenOf(t, e)["second.md"]
	if when["code"] != "blocked" || when["issue"] != "first is no longer in the history" || when["retry"] != nil {
		t.Fatalf("when = %v", when)
	}
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+second, `{"after_steps":[]}`), http.StatusOK, "")
	chainTick(e, saturday(s, "00:05:00"))
	wantChainRuns(t, e, 1, "second.md")
}

// TestChainLinkRefused: what a prompt cannot wait for.
func TestChainLinkRefused(t *testing.T) {
	e, s := chainEngine(t, nil)
	first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
	e.mu.Lock()
	withQueue(t, e, first, queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID), queuedPrompt(3, "other.md", "b", "upload", "", "Other"))
	e.mu.Unlock()
	chainTick(e, saturday(s, "00:01:00"))
	run := newestRun(e)
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("taken.md", run, "other.md")), http.StatusCreated, "")
	for name, c := range map[string]struct {
		run, step, code string
		status          int
	}{
		"a run that does not exist":        {"2020-01-01_0000", "first.md", "unknown_step", http.StatusConflict},
		"a step that does not exist":       {run, "none.md", "unknown_step", http.StatusConflict},
		"a step that is not the last one":  {run, "first.md", "not_last_step", http.StatusConflict},
		"a step another prompt waits for":  {run, "other.md", "not_last_step", http.StatusConflict},
		"a name that is no name of a step": {run, "../x.md", "invalid_request", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("new.md", c.run, c.step)), c.status, c.code)
		})
	}
	stepEnds(t, e, run, "second.md", "failed", saturday(s, "00:02:00"))
	answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("new.md", run, "second.md")), http.StatusConflict, "step_failed")
	if answer["error"] != "second failed, so nothing can wait for it." {
		t.Fatalf("a failed step: %v", answer)
	}
	// A step that is done in the meantime is simply met.
	stepEnds(t, e, run, "first.md", "done", saturday(s, "00:02:00"))
	stepEnds(t, e, run, "other.md", "done", saturday(s, "00:02:00"))
	if when := whenOf(t, e)["taken.md"]; when["code"] != "next" {
		t.Fatalf("behind a step that is done, when = %v", when)
	}
}

// TestChainLinkStays: a start takes a prompt and leaves the one behind it,
// which then waits for the step of that run.
func TestChainLinkStays(t *testing.T) {
	e, s := chainEngine(t, nil)
	first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
	e.mu.Lock()
	withQueue(t, e, first, queuedPrompt(2, "empty.md", "a", "upload", "", "", first.entry.ID))
	e.mu.Unlock()
	chainTick(e, saturday(s, "00:01:00"))
	wantChainRuns(t, e, 1, "first.md")
	e.mu.Lock()
	defer e.mu.Unlock()
	left := e.queue.Entries[0]
	if len(left.After) != 0 || len(left.AfterSteps) != 1 || left.AfterSteps[0] != (stepRef{e.runs[0].ID, "first.md"}) || queueLabels(e.queue)[left.ID] != "2a" {
		t.Fatalf("the prompt that stayed: %+v", left)
	}
}
