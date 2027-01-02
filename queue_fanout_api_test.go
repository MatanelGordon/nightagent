package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// followedSteps are the steps that can be picked, as "step:followers".
func followedSteps(t *testing.T, e *engine) string {
	t.Helper()
	var all []string
	for _, item := range queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["steps"].([]any) {
		step, text := item.(map[string]any), ""
		if followers, given := step["followed_by"]; given {
			text = strings.Trim(fmt.Sprint(followers), "[]")
		}
		if waits := step["waits_for"]; waits != nil {
			text += " (" + fmt.Sprint(waits)
			if behind, given := step["behind"].(map[string]any); given {
				text += " " + fmt.Sprint(behind["label"], " ", behind["project"])
			}
			text += ")"
		}
		all = append(all, fmt.Sprint(step["step"])+":"+text)
	}
	return strings.Join(all, ", ")
}

// TestQueueAPIFanOut: several prompts can wait for the same prompt and for the
// same step of a run.
func TestQueueAPIFanOut(t *testing.T) {
	t.Run("prompts of the chain", func(t *testing.T) {
		e := idleEngine(t, quietSettings(t, nil))
		response, body := queuePost(t, e, queueUpload("root.md", "Root", `"new_chain":true`))
		root := queuePostedID(t, response, body)
		left := addAfter(t, e, "left.md", []string{root})
		dry := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("right.md", "Right", `"after":["1a"],"dry_run":true`)), http.StatusOK, "")
		if label := dry["entry"].(map[string]any)["label"]; label != "2b" || chainNames(e) != "[1a root.md 2a left.md]" {
			t.Fatalf("a dry run: %v, chain %s", label, chainNames(e))
		}
		right := addAfter(t, e, "right.md", []string{"1a"})
		addAfter(t, e, "third.md", []string{root})
		addAfter(t, e, "join.md", []string{left, right})
		if chain := chainNames(e); chain != "[1a root.md 2a left.md 2b right.md 2c third.md 3a join.md]" {
			t.Fatalf("chain %s", chain)
		}
		last := map[string]any{}
		for _, item := range queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["entries"].([]any) {
			last[item.(map[string]any)["name"].(string)] = item.(map[string]any)["last"]
		}
		if fmt.Sprint(last) != "map[join.md:true left.md:false right.md:false root.md:false third.md:true]" {
			t.Fatalf("last: %v", last)
		}

		before := chainNames(e)
		for name, test := range map[string]struct {
			after  string
			status int
			code   string
		}{
			"an unknown entry": {`["ffffffffffffffff"]`, http.StatusConflict, "unknown_step"},
			"its own name":     {`["new.md"]`, http.StatusConflict, "unknown_step"},
			"one entry twice":  {`["1a","1a"]`, http.StatusBadRequest, "invalid_request"},
			"by label and ID":  {`["1a","` + root + `"]`, http.StatusBadRequest, "invalid_request"},
		} {
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", queueUpload("new.md", "New", `"after":`+test.after)), test.status, test.code)
			if chainNames(e) != before {
				t.Fatalf("%s changed the chain", name)
			}
		}
		stale := httptest.NewRequest(http.MethodPost, "/api/queue", strings.NewReader(queueUpload("new.md", "New", `"after":["1a"]`)))
		stale.Header.Set("Content-Type", "application/json")
		stale.Header.Set("If-Match", `"0123456789abcdef"`)
		answer := httptest.NewRecorder()
		e.handler().ServeHTTP(answer, stale)
		queueWant(t, answer, http.StatusPreconditionFailed, "queue_changed")

		queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+left, "{}"), http.StatusOK, "")
		if chain := chainNames(e); chain != "[1a root.md 2a right.md 2c third.md 3a join.md]" {
			t.Fatalf("without left.md: %s", chain)
		}
	})

	t.Run("steps of a run", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
		e.mu.Lock()
		withQueue(t, e, first, queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID), queuedPrompt(3, "beside.md", "b", "upload", "", "Beside", first.entry.ID))
		e.mu.Unlock()
		chainTick(e, saturday(s, "00:01:00"))
		run := newestRun(e)
		if steps := followedSteps(t, e); steps != "first.md:second.md beside.md, second.md:, beside.md:" {
			t.Fatalf("steps: %s", steps)
		}
		addAfter(t, e, "third.md", nil, stepRef{run, "second.md"})
		addAfter(t, e, "fourth.md", nil, stepRef{run, "second.md"})
		addAfter(t, e, "fifth.md", nil, stepRef{run, "first.md"})
		if steps := followedSteps(t, e); steps != "first.md:second.md beside.md fifth.md, second.md:third.md fourth.md, beside.md:" {
			t.Fatalf("steps with followers in the chain: %s", steps)
		}
		if chain := chainNames(e); chain != "[3a third.md 3c fourth.md 2d fifth.md]" {
			t.Fatalf("chain %s", chain)
		}
		for name, test := range map[string]struct {
			steps  []stepRef
			status int
			code   string
		}{
			"an unknown step": {[]stepRef{{run, "none.md"}}, http.StatusConflict, "unknown_step"},
			"one step twice":  {[]stepRef{{run, "first.md"}, {run, "first.md"}}, http.StatusBadRequest, "invalid_request"},
		} {
			body, _ := json.Marshal(map[string]any{"name": "new.md", "content": "New", "after_steps": test.steps})
			if answer := queueCall(t, e, http.MethodPost, "/api/queue", string(body)); answer.Code != test.status || !strings.Contains(answer.Body.String(), test.code) {
				t.Errorf("%s answered %d %s", name, answer.Code, answer.Body)
			}
		}
		stepEnds(t, e, run, "first.md", "done", saturday(s, "00:02:00"))
		stepEnds(t, e, run, "second.md", "failed", saturday(s, "00:03:00"))
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", afterStep("new.md", run, "second.md")), http.StatusConflict, "step_failed")
	})
}

// TestQueueAPIStepFacts: a step that can be picked says which steps of its own
// run it waits for, whether it needs their success, and whether something
// carries on its line.
func TestQueueAPIStepFacts(t *testing.T) {
	facts := func(t *testing.T, e *engine) map[string]string {
		t.Helper()
		said := map[string]string{}
		for _, item := range queueWant(t, queueCall(t, e, http.MethodGet, "/api/queue", ""), http.StatusOK, "")["steps"].([]any) {
			step := item.(map[string]any)
			after, hasAfter := step["after"]
			goesOn, hasGoesOn := step["line_goes_on"]
			text := fmt.Sprint(step["requires_success"])
			if hasAfter {
				text += " " + fmt.Sprint(after)
			}
			if hasGoesOn {
				text += " " + fmt.Sprint(goesOn)
			}
			said[step["step"].(string)] = text
		}
		return said
	}
	e, s := chainEngine(t, nil)
	items := fanPrompts()
	items[2].entry.RequiresSuccess = true
	e.mu.Lock()
	withQueue(t, e, items...)
	e.mu.Unlock()
	chainTick(e, saturday(s, "00:01:00"))
	run := newestRun(e)
	want := map[string]string{"root.md": "false true", "left.md": "false [root.md] true", "right.md": "true [root.md]", "join.md": "false [left.md right.md]"}
	if got := facts(t, e); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	// A prompt with the name of a step of the run is a follower, never a parent.
	addAfter(t, e, "left.md", nil, stepRef{run, "right.md"})
	want["right.md"] += " true"
	if got := facts(t, e); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("with a prompt behind right.md: %v, want %v", got, want)
	}
	// A run from before the links: its steps wait for the one before on their chain.
	e.mu.Lock()
	for _, p := range e.runs[0].Steps {
		p.After, p.RequiresSuccess = nil, nil
	}
	e.mu.Unlock()
	if got := facts(t, e); got["left.md"] != "true [root.md] true" || got["join.md"] != "true [left.md]" || got["right.md"] != "true true" {
		t.Fatalf("steps of a run without after: %v", got)
	}
}
