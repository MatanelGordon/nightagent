package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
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
	body, _ := json.Marshal(map[string]any{"name": name, "content": "Work of " + name, "after_steps": []stepRef{{run, step}}, "requires_success": true})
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
	if left := queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["steps"].([]any); len(left) != 1 || fmt.Sprint(left[0].(map[string]any)["followed_by"]) != "[second.md]" {
		t.Fatalf("a step that a prompt waits for can be picked and says so: %v", left)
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
	when := whenOf(t, e, saturday(s, "00:03:30"))
	step, _ := when["second.md"]["step"].(map[string]any)
	if when["second.md"]["code"] != "blocked" || when["second.md"]["issue"] != "first failed" || step["run"] != run || step["step"] != "first.md" || when["second.md"]["retry"] == true || when["third.md"]["code"] != "after" {
		t.Fatalf("while another run is unfinished, when = %v", when)
	}
	if held := got.named("queue.held"); len(held) != 1 || !is(held[0], "file", "second.md") || !is(held[0], "behind", 1) {
		t.Fatalf("held: %+v", held)
	}
	endRun(t, e, saturday(s, "00:04:00"))
	if when = whenOf(t, e, saturday(s, "00:04:00")); when["second.md"]["retry"] != true {
		t.Fatalf("after that run, when = %v", when)
	}
	queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+second, `{"after_steps":[]}`), http.StatusOK, "")
	if when = whenOf(t, e, saturday(s, "00:04:00")); when["second.md"]["code"] != "next" {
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
	if when := whenOf(t, e, saturday(s, "00:03:01")); when["second.md"]["code"] != "after" {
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
	when := whenOf(t, e, saturday(s, "00:02:00"))["second.md"]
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
		"a name that is no name of a step": {run, "../x.md", "invalid_request", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("new.md", c.run, c.step)), c.status, c.code)
		})
	}
	// A step that something waits for already is no reason to refuse.
	for name, step := range map[string]string{"behind-first.md": "first.md", "behind-other.md": "other.md"} {
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep(name, run, step)), http.StatusCreated, "")
	}
	stepEnds(t, e, run, "second.md", "failed", saturday(s, "00:02:00"))
	answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("new.md", run, "second.md")), http.StatusConflict, "step_failed")
	if answer["error"] != "second failed, so nothing can wait for it." {
		t.Fatalf("a failed step: %v", answer)
	}
	// A step that is done in the meantime is simply met.
	stepEnds(t, e, run, "first.md", "done", saturday(s, "00:02:00"))
	stepEnds(t, e, run, "other.md", "done", saturday(s, "00:02:00"))
	if when := whenOf(t, e, saturday(s, "00:02:00"))["taken.md"]; when["code"] != "next" {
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

// TestChainLinkInherited: a prompt that is removed hands on what it waited
// for. The one behind it takes its number and waits for the same step.
func TestChainLinkInherited(t *testing.T) {
	e, s, run, second := linkedChain(t)
	body, _ := json.Marshal(map[string]any{"name": "third.md", "content": "Third", "after": []string{second}, "requires_success": true})
	queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", string(body)), http.StatusCreated, "")
	stepEnds(t, e, run, "first.md", "failed", saturday(s, "00:03:00"))
	queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+second, "{}"), http.StatusOK, "")
	if when, chain := whenOf(t, e, saturday(s, "00:03:00"))["third.md"], chainNames(e); when["code"] != "blocked" || when["issue"] != "first failed" || chain != "[2c1 third.md]" {
		t.Fatalf("when = %v, chain %s", when, chain)
	}
	chainTick(e, saturday(s, "00:03:01"))
	wantChainRuns(t, e, 1, "first.md")
}

// TestChainLinkAfterStop: NightAgent stopped after it saved a run and before
// it took the prompts of that run out of the chain. The prompt that stayed
// behind one of them waits for its step, as it would without the stop.
func TestChainLinkAfterStop(t *testing.T) {
	e, s := chainEngine(t, nil)
	first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
	e.mu.Lock()
	withQueue(t, e, first, queuedPrompt(2, "empty.md", "a", "upload", "", "", first.entry.ID))
	e.mu.Unlock()
	before, err := os.ReadFile(queuePath(s))
	must(t, err)
	chainTick(e, saturday(s, "00:01:00"))
	wantChainRuns(t, e, 1, "first.md")
	run := newestRun(e)
	e.close()
	must(t, os.WriteFile(queuePath(s), before, 0600))

	again := idleEngine(t, s)
	again.mu.Lock()
	defer again.mu.Unlock()
	if left := again.queue.Entries; len(left) != 1 || left[0].Name != "empty.md" || len(left[0].After) != 0 || len(left[0].AfterSteps) != 1 || left[0].AfterSteps[0] != (stepRef{run, "first.md"}) || left[0].Number != 2 {
		t.Fatalf("the chain after the restart: %+v", left)
	}
}

// TestChainLinkRetryOffered: Retry is offered for the step a prompt waits for
// only while the step can be retried.
func TestChainLinkRetryOffered(t *testing.T) {
	for name, test := range map[string]struct {
		change func(t *testing.T, e *engine, s *settings, r *run)
		retry  bool
	}{
		"the step failed": {func(*testing.T, *engine, *settings, *run) {}, true},
		"the prompts of its run were removed": {func(_ *testing.T, _ *engine, _ *settings, r *run) {
			r.Archive = &outputState{KeepDays: 7}
		}, false},
		"its copy is missing from the archive": {func(t *testing.T, _ *engine, s *settings, r *run) {
			must(t, os.Remove(filepath.Join(s.folder("archive"), r.ID, "second.md")))
		}, false},
		"the step before it is not done": {func(_ *testing.T, _ *engine, _ *settings, r *run) {
			r.getStep("first.md").Status = "failed"
		}, false},
		"another run is active": {func(_ *testing.T, e *engine, _ *settings, r *run) {
			other := *r
			other.ID, other.Finished = "other", time.Time{}
			e.runs = append([]*run{&other}, e.runs...)
		}, false},
		"a step of an earlier run that it waited for should not have run": {func(t *testing.T, e *engine, _ *settings, r *run) {
			r.getStep("second.md").AfterSteps = []stepRef{{earlierRun(t, e, []string{"canceled", "done"}), "b.md"}}
		}, false},
		"the step of an earlier run that it waited for is done": {func(t *testing.T, e *engine, _ *settings, r *run) {
			r.getStep("second.md").AfterSteps = []stepRef{{earlierRun(t, e, []string{"done", "done"}), "b.md"}}
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			e, s := chainEngine(t, nil)
			first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
			e.mu.Lock()
			second := queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID)
			second.entry.RequiresSuccess = true
			withQueue(t, e, first, second)
			e.mu.Unlock()
			chainTick(e, saturday(s, "00:01:00"))
			run := newestRun(e)
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("third.md", run, "second.md")), http.StatusCreated, "")
			stepEnds(t, e, run, "first.md", "done", saturday(s, "00:02:00"))
			stepEnds(t, e, run, "second.md", "failed", saturday(s, "00:03:00"))
			e.mu.Lock()
			test.change(t, e, s, e.getRun(run))
			e.mu.Unlock()
			when := whenOf(t, e, saturday(s, "00:03:00"))["third.md"]
			if when["code"] != "blocked" || when["issue"] != "second failed" || (when["retry"] == true) != test.retry {
				t.Fatalf("when = %v, want retry %v", when, test.retry)
			}
			e.mu.Lock()
			r := e.getRun(run)
			err := e.control(r, r.getStep("second.md"), "retry")
			e.mu.Unlock()
			if (err == nil) != test.retry {
				t.Fatalf("Retry answers %v", err)
			}
		})
	}
}
