package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// branchOf is the {branch} that a step of a run gets.
func branchOf(e *engine, run, name string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(run)
	return stepBranch(e.s, r, r.getStep(name))
}

// addAfter adds a prompt to the chain that waits for prompts of the chain and
// for steps of runs, and gives its ID.
func addAfter(t *testing.T, e *engine, name string, after []string, steps ...stepRef) string {
	t.Helper()
	fields := map[string]any{"name": name, "content": "Work of " + name}
	if len(after) > 0 {
		fields["after"] = after
	}
	if len(steps) > 0 {
		fields["after_steps"] = steps
	}
	body, _ := json.Marshal(fields)
	answer := queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", string(body)), http.StatusCreated, "")
	return answer["entry"].(map[string]any)["id"].(string)
}

// TestChainLineBranch: a chain that grows keeps the {branch} of its line over
// any number of runs, as the steps of one line share it inside one run.
func TestChainLineBranch(t *testing.T) {
	t.Run("a prompt behind a step of a run, and one behind that", func(t *testing.T) {
		e, s, first, _ := linkedChain(t)
		addToChain(t, e, 4, "free.md")
		stepEnds(t, e, first, "first.md", "done", saturday(s, "00:03:00"))
		chainTick(e, saturday(s, "00:03:01"))
		wantChainRuns(t, e, 2, "second.md", "free.md")
		second := newestRun(e)
		addAfter(t, e, "third.md", nil, stepRef{second, "second.md"})
		endRun(t, e, saturday(s, "00:05:00"))
		chainTick(e, saturday(s, "00:05:01"))
		wantChainRuns(t, e, 3, "third.md")
		line := "night/" + first + "/chain-c1"
		if a, b, c := branchOf(e, first, "first.md"), branchOf(e, second, "second.md"), branchOf(e, newestRun(e), "third.md"); a != line || b != line || c != line {
			t.Fatalf("the line has the branches %s, %s and %s, want %s", a, b, c, line)
		}
		if free := branchOf(e, second, "free.md"); free != "night/"+second+"/chain-c4" {
			t.Fatalf("a new line has the branch %s", free)
		}
	})

	t.Run("steps that went on at closing time", func(t *testing.T) {
		e, s := closingChain(t)
		first := newestRun(e)
		advanceRun(t, e, saturday(s, "07:30:00"))
		stepEnds(t, e, first, "first.md", "done", saturday(s, "07:40:00"))
		chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
		wantChainRuns(t, e, 2, "second.md", "third.md")
		for _, name := range []string{"second.md", "third.md"} {
			if branch := branchOf(e, newestRun(e), name); branch != "night/"+first+"/chain-b" {
				t.Fatalf("%s has the branch %s", name, branch)
			}
		}
	})

	t.Run("a prompt that stayed in the chain behind one that a run took", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		first := queuedPrompt(1, "first.md", "a", "upload", "", "First")
		empty := queuedPrompt(2, "empty.md", "a", "upload", "", "", first.entry.ID)
		e.mu.Lock()
		withQueue(t, e, first, empty)
		e.mu.Unlock()
		chainTick(e, saturday(s, "00:01:00"))
		wantChainRuns(t, e, 1, "first.md")
		run := newestRun(e)
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+empty.entry.ID, `{"content":"Now with words"}`), http.StatusOK, "")
		endRun(t, e, saturday(s, "00:02:00"))
		chainTick(e, saturday(s, "00:02:01"))
		wantChainRuns(t, e, 2, "empty.md")
		if branch := branchOf(e, newestRun(e), "empty.md"); branch != "night/"+run+"/chain-a" {
			t.Fatalf("it has the branch %s", branch)
		}
	})

	t.Run("a join of two lines of a run goes on in the first", func(t *testing.T) {
		e, s := closingChain(t)
		run := newestRun(e)
		addAfter(t, e, "join.md", nil, stepRef{run, "first.md"}, stepRef{run, "third.md"})
		endRun(t, e, saturday(s, "07:10:00"))
		chainTick(e, saturday(s, "07:10:01"))
		wantChainRuns(t, e, 2, "join.md")
		if branch := branchOf(e, newestRun(e), "join.md"); branch != "night/"+run+"/chain-a" {
			t.Fatalf("it has the branch %s", branch)
		}
	})

	t.Run("the prompt behind a removed one, and Run anyway, stay on the line", func(t *testing.T) {
		e, s, run, second := linkedChain(t)
		addAfter(t, e, "third.md", []string{second})
		stepEnds(t, e, run, "first.md", "failed", saturday(s, "00:03:00"))
		queueWant(t, queueCall(t, e, http.MethodDelete, "/api/queue/"+second, "{}"), http.StatusOK, "")
		e.mu.Lock()
		third := e.queue.Entries[0].ID
		e.mu.Unlock()
		queueWant(t, queueCall(t, e, http.MethodPut, "/api/queue/"+third, `{"after_steps":[]}`), http.StatusOK, "")
		chainTick(e, saturday(s, "00:03:01"))
		wantChainRuns(t, e, 2, "third.md")
		if branch := branchOf(e, newestRun(e), "third.md"); branch != "night/"+run+"/chain-c1" {
			t.Fatalf("it has the branch %s", branch)
		}
	})
}

// TestChainLineInHarness: the harness of a prompt that carries on a line of an
// earlier run gets the {branch} of that run, in its prompt and its night note.
func TestChainLineInHarness(t *testing.T) {
	dir := t.TempDir()
	harness, note, out := filepath.Join(dir, "echoing"), filepath.Join(dir, "note.txt"), filepath.Join(dir, "got.txt")
	write(t, note, "Use {branch} for commits.")
	must(t, os.WriteFile(harness, []byte(echoing), 0700))
	t.Setenv("ECHO_FILE", out)
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "{prompt}", "{night_note}"}
		c["harness"]["night_note"] = note
		c["chains"]["branch_pattern"] = "night/{date}/chain-{chain}"
		c["folders"]["schedule_by_name"] = false
		c["schedule"]["days"] = []string{}
	})
	e := engineFor(t, s)
	t.Cleanup(e.close)
	add := func(name string, steps ...stepRef) {
		fields := map[string]any{"name": name, "content": name + " on {branch}.", "new_chain": len(steps) == 0}
		if len(steps) > 0 {
			fields["after_steps"] = steps
		}
		body, _ := json.Marshal(fields)
		queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", string(body)), http.StatusCreated, "")
	}
	add("first.md")
	first := startTest(t, e)
	finish(t, e, first, ended)
	add("second.md", stepRef{first, "first.md"})
	finish(t, e, startTest(t, e), ended)
	b, err := os.ReadFile(out)
	must(t, err)
	branch := "night/" + first + "/chain-a"
	for _, name := range []string{"first.md", "second.md"} {
		if want := name + " on " + branch + ".|Use " + branch + " for commits."; !strings.Contains(string(b), want) {
			t.Errorf("the harness of %s did not get %q:\n%s", name, want, b)
		}
	}
}
