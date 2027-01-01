package main

import (
	"net/http"
	"testing"
)

// wantBranches checks the {branch} of steps of a run, by name, each without the
// night/ in front.
func wantBranches(t *testing.T, e *engine, run string, want map[string]string) {
	t.Helper()
	for name, line := range want {
		if branch := branchOf(e, run, name); branch != "night/"+line {
			t.Errorf("%s has the branch %s, want night/%s", name, branch, line)
		}
	}
}

// TestChainLineFanOut: of several prompts behind one step the first carries on
// its {branch}, and every other one has a branch of its own.
func TestChainLineFanOut(t *testing.T) {
	t.Run("in one run", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		e.mu.Lock()
		withQueue(t, e, fanPrompts()...)
		e.mu.Unlock()
		chainTick(e, saturday(s, "00:01:00"))
		wantChainRuns(t, e, 1, "root.md", "left.md", "right.md", "join.md")
		run := newestRun(e)
		wantBranches(t, e, run, map[string]string{"root.md": run + "/chain-a", "left.md": run + "/chain-a", "right.md": run + "/chain-b", "join.md": run + "/chain-a"})
	})

	t.Run("two prompts behind a step of a run", func(t *testing.T) {
		e, s, first, _ := linkedChain(t)
		addAfter(t, e, "third.md", nil, stepRef{first, "first.md"})
		if chain := chainNames(e); chain != "[2c1 second.md 2a third.md]" {
			t.Fatalf("chain %s", chain)
		}
		endRun(t, e, saturday(s, "00:03:00"))
		chainTick(e, saturday(s, "00:03:01"))
		wantChainRuns(t, e, 2, "second.md", "third.md")
		second := newestRun(e)
		wantBranches(t, e, second, map[string]string{"second.md": first + "/chain-c1", "third.md": second + "/chain-a"})
		// The line went on in a later run, so nothing else behind it takes it.
		addAfter(t, e, "fourth.md", nil, stepRef{first, "first.md"})
		addAfter(t, e, "fifth.md", nil, stepRef{second, "second.md"})
		endRun(t, e, saturday(s, "00:04:00"))
		chainTick(e, saturday(s, "00:04:01"))
		wantChainRuns(t, e, 3, "fourth.md", "fifth.md")
		third := newestRun(e)
		e.mu.Lock()
		own := lineOf(e.getRun(third), e.getRun(third).getStep("fourth.md"))
		e.mu.Unlock()
		if own.Run != third {
			t.Errorf("fourth.md carries on %+v", own)
		}
		wantBranches(t, e, third, map[string]string{"fifth.md": first + "/chain-c1"})
	})

	t.Run("a prompt behind a step that is followed in its run", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
		e.mu.Lock()
		withQueue(t, e, first, queuedPrompt(2, "second.md", "a", "upload", "", "Second", first.entry.ID))
		e.mu.Unlock()
		chainTick(e, saturday(s, "00:01:00"))
		run := newestRun(e)
		addAfter(t, e, "beside.md", nil, stepRef{run, "first.md"})
		addAfter(t, e, "behind.md", nil, stepRef{run, "second.md"})
		if chain := chainNames(e); chain != "[2b beside.md 3a behind.md]" {
			t.Fatalf("chain %s", chain)
		}
		endRun(t, e, saturday(s, "00:02:00"))
		chainTick(e, saturday(s, "00:02:01"))
		next := newestRun(e)
		wantBranches(t, e, next, map[string]string{"beside.md": next + "/chain-b", "behind.md": run + "/chain-a"})
	})

	t.Run("a join goes on in the first line that is free", func(t *testing.T) {
		e, s := closingChain(t)
		run := newestRun(e)
		addAfter(t, e, "taken.md", nil, stepRef{run, "first.md"})
		addAfter(t, e, "join.md", nil, stepRef{run, "first.md"}, stepRef{run, "third.md"})
		endRun(t, e, saturday(s, "07:10:00"))
		chainTick(e, saturday(s, "07:10:01"))
		wantBranches(t, e, newestRun(e), map[string]string{"taken.md": run + "/chain-a", "join.md": run + "/chain-b"})
	})

	t.Run("PUT after_steps", func(t *testing.T) {
		e, s, run, _ := linkedChain(t)
		late := addAfter(t, e, "late.md", nil, stepRef{run, "first.md"})
		for _, body := range []string{`{"after_steps":[]}`, `{"after_steps":[{"run":"` + run + `","step":"first.md"}]}`} {
			queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+late, body), http.StatusOK, "")
		}
		endRun(t, e, saturday(s, "00:03:00"))
		chainTick(e, saturday(s, "00:03:01"))
		next := newestRun(e)
		wantBranches(t, e, next, map[string]string{"second.md": run + "/chain-c1", "late.md": next + "/chain-a"})
	})

	t.Run("a follower that was removed leaves the line to the next", func(t *testing.T) {
		e, s, run, second := linkedChain(t)
		queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+second, "{}"), http.StatusOK, "")
		addAfter(t, e, "other.md", nil, stepRef{run, "first.md"})
		endRun(t, e, saturday(s, "00:03:00"))
		chainTick(e, saturday(s, "00:03:01"))
		wantBranches(t, e, newestRun(e), map[string]string{"other.md": run + "/chain-c1"})
	})
}
