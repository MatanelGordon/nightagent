package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestFanOutRestart: a restart in the middle of a split. What is done stays
// done, the others start, and each answer is made once.
func TestFanOutRestart(t *testing.T) {
	command, out := fanHarness(t, "0")
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = command
		c["chains"]["max_parallel_chains"] = 1
		c["folders"]["schedule_by_name"] = false
	})
	e, err := newEngine(s)
	must(t, err)
	e.mu.Lock()
	r := fanRun(t, e, "root a", "x a root", "y b root", "z c root", "join a x y z")
	for name, state := range map[string]string{"root": "done", "x": "done", "y": "running"} {
		transition(r, r.getStep(name+".md"), change{state: state}, time.Now())
	}
	must(t, e.persist(r))
	e.mu.Unlock()
	e.close()

	again := engineFor(t, s)
	t.Cleanup(again.close)
	done := finish(t, again, r.ID, ended)
	if got := fmt.Sprint(runStatuses(&done)); got != "[done done done done done]" {
		t.Fatalf("after the restart: %s", got)
	}
	raw, err := os.ReadFile(out)
	must(t, err)
	var order []string
	for _, line := range strings.Split(string(raw), "\n") {
		if name, started := strings.CutPrefix(line, "start "); started {
			order = append(order, name)
		}
	}
	if fmt.Sprint(order) != "[Work of y Work of z Work of join]" {
		t.Fatalf("what ran after the restart, with one lane: %q", order)
	}
}

// TestFanOutRestartSession: a sibling that was at work resumes its own session
// after a restart, and the others begin theirs.
func TestFanOutRestartSession(t *testing.T) {
	dir := t.TempDir()
	script, out := filepath.Join(dir, "harness"), filepath.Join(dir, "out.txt")
	must(t, os.WriteFile(script, []byte("#!/bin/sh\ncase \"$*\" in *--resume*) echo \"resumed $*\" | tr '\\n' ' ';; *) echo \"new $(printf '%s' \"$*\" | tail -n 1)\";; esac >> '"+out+"'\necho >> '"+out+"'\necho Done\n"), 0700))
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{script, "{prompt}"}
		c["harness"]["resume_command"] = []string{}
		c["harness"]["resume_args"] = []string{"--resume", "{session_id}"}
		c["chains"]["max_parallel_chains"] = 1
		c["folders"]["schedule_by_name"] = false
	})
	e, err := newEngine(s)
	must(t, err)
	e.mu.Lock()
	r := fanRun(t, e, "root a", "x a root", "y b root", "z c root")
	transition(r, r.getStep("root.md"), change{state: "done"}, time.Now())
	y := r.getStep("y.md")
	y.Attempts, y.Session, y.Harness, y.Started = 1, "session-of-y", harnessName(s), time.Now()
	transition(r, y, change{state: "running"}, time.Now())
	must(t, e.persist(r))
	e.mu.Unlock()
	e.close()

	again := engineFor(t, s)
	t.Cleanup(again.close)
	done := finish(t, again, r.ID, ended)
	if got := fmt.Sprint(runStatuses(&done)); got != "[done done done done]" || done.getStep("y.md").Attempts != 2 || done.getStep("x.md").Attempts != 1 {
		t.Fatalf("after the restart: %s, %+v", got, done.getStep("y.md"))
	}
	raw, err := os.ReadFile(out)
	must(t, err)
	text := string(raw)
	if strings.Count(text, "resumed ") != 1 || strings.Count(text, "session-of-y") != 1 || strings.Count(text, "new ") != 2 || !strings.Contains(text, "new Work of x") || !strings.Contains(text, "new Work of z") {
		t.Fatalf("what ran after the restart:\n%s", text)
	}
}

// TestFanOutClosingTime: what did not start before the working hours closed
// goes back to the chain, siblings together, each on a letter of its own.
func TestFanOutClosingTime(t *testing.T) {
	start := func(t *testing.T) (*engine, *settings, string) {
		e, s := chainEngine(t, nil)
		e.mu.Lock()
		withQueue(t, e, fanPrompts()...)
		e.mu.Unlock()
		chainTick(e, saturday(s, "07:00:00"))
		return e, s, newestRun(e)
	}
	t.Run("both siblings and their join", func(t *testing.T) {
		e, s, run := start(t)
		stepEnds(t, e, run, "root.md", "done", saturday(s, "07:20:00"))
		advanceRun(t, e, saturday(s, "07:30:00"))
		if states, chain := statesOfRun(e), chainNames(e); states != "[done moved moved moved]" || chain != "[2a left.md 2b right.md 3a join.md]" {
			t.Fatalf("at closing time: %s, chain %s", states, chain)
		}
		advanceRun(t, e, saturday(s, "07:30:01"))
		chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
		wantChainRuns(t, e, 2, "left.md", "right.md", "join.md")
		wantBranches(t, e, newestRun(e), map[string]string{"left.md": run + "/chain-a", "right.md": run + "/chain-b", "join.md": run + "/chain-a"})
	})
	t.Run("one sibling still runs", func(t *testing.T) {
		e, s, run := start(t)
		stepEnds(t, e, run, "root.md", "done", saturday(s, "07:20:00"))
		atWork(e, "left.md")
		advanceRun(t, e, saturday(s, "07:30:00"))
		if states, chain := statesOfRun(e), chainNames(e); states != "[done running moved moved]" || chain != "[2b right.md 3b join.md]" {
			t.Fatalf("at closing time: %s, chain %s", states, chain)
		}
		when := whenOf(t, e, saturday(s, "07:30:00"))
		if fmt.Sprint(when["join.md"]["after"]) != "[2b right.md left.md]" || when["right.md"]["code"] != "hours" {
			t.Fatalf("when = %v", when)
		}
	})
	t.Run("a prompt of the chain has the letter by now", func(t *testing.T) {
		e, s, run := start(t)
		addAfter(t, e, "behind.md", nil, stepRef{run, "root.md"})
		addAfter(t, e, "other.md", nil, stepRef{run, "right.md"})
		stepEnds(t, e, run, "root.md", "done", saturday(s, "07:20:00"))
		advanceRun(t, e, saturday(s, "07:30:00"))
		e.mu.Lock()
		defer e.mu.Unlock()
		must(t, queueCheck(e.queue))
		letters := map[string]string{}
		for _, entry := range e.queue.Entries {
			letters[entry.Name] = entry.Chain
		}
		if letters["left.md"] == letters["right.md"] || letters["behind.md"] == letters["left.md"] || len(letters) != 5 {
			t.Fatalf("letters %v", letters)
		}
	})
}

// TestFanOutClosingDoneParent: a step goes back to the chain with all its
// parents, also those that are done, so that it is told of every answer in the
// next run and waits for a parent that is run again.
func TestFanOutClosingDoneParent(t *testing.T) {
	t.Run("a diamond with one sibling done", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		e.mu.Lock()
		withQueue(t, e, fanPrompts()...)
		e.mu.Unlock()
		chainTick(e, saturday(s, "07:00:00"))
		run := newestRun(e)
		stepEnds(t, e, run, "root.md", "done", saturday(s, "07:10:00"))
		stepEnds(t, e, run, "left.md", "done", saturday(s, "07:20:00"))
		advanceRun(t, e, saturday(s, "07:30:00"))
		e.mu.Lock()
		right, join := e.queue.Entries[0], e.queue.Entries[1]
		e.mu.Unlock()
		if len(right.After) != 0 || !slices.Equal(right.AfterSteps, []stepRef{{run, "root.md"}}) || !slices.Equal(join.After, []string{right.ID}) || !slices.Equal(join.AfterSteps, []stepRef{{run, "left.md"}}) {
			t.Fatalf("what went back: %+v, %+v", right, join)
		}
		advanceRun(t, e, saturday(s, "07:30:01"))
		chainTick(e, saturday(s, "00:00:01").AddDate(0, 0, 1))
		wantChainRuns(t, e, 2, "right.md", "join.md")
		write(t, filepath.Join(s.folder("results"), run, "left.md"), "The left answer")
		e.mu.Lock()
		defer e.mu.Unlock()
		parents := stepParents(e.runs[0], e.runs[0].getStep("join.md"))
		note, err := joinPreamble(e.s, job{e.runs[0].ID, "join.md"}, attemptInput{parents: parents, lanes: map[string]string{"left.md": "a", "right.md": "b"}})
		must(t, err)
		if len(parents) != 2 || !strings.Contains(note, "The left answer") || !strings.Contains(note, "right.md") {
			t.Fatalf("the join is told of %v: %s", parents, note)
		}
	})
	t.Run("a join of two steps of an earlier run", func(t *testing.T) {
		e, s := chainEngine(t, nil)
		e.mu.Lock()
		withQueue(t, e, queuedPrompt(1, "x.md", "a", "upload", "", "X"), queuedPrompt(2, "y.md", "b", "upload", "", "Y"))
		e.mu.Unlock()
		chainTick(e, saturday(s, "06:00:00"))
		refs := []stepRef{{newestRun(e), "x.md"}, {newestRun(e), "y.md"}}
		addAfter(t, e, "join.md", nil, refs...)
		addAfter(t, e, "single.md", nil, refs[1])
		endRun(t, e, saturday(s, "06:30:00"))
		chainTick(e, saturday(s, "07:00:00"))
		wantChainRuns(t, e, 2, "join.md", "single.md")
		e.mu.Lock()
		defer e.mu.Unlock()
		e.advance(e.runs[0], false, saturday(s, "07:30:00"))
		if join, single := e.queue.Entries[0], e.queue.Entries[1]; !slices.Equal(join.AfterSteps, refs) || !slices.Equal(single.AfterSteps, refs[1:]) {
			t.Fatalf("what went back: %+v, %+v", join, single)
		}
	})
}

// TestFanOutTaken: a sibling with a mistake stays in the chain behind the step
// that the run took, and the other one starts.
func TestFanOutTaken(t *testing.T) {
	e, s := chainEngine(t, nil)
	items := fanPrompts()
	items[1] = queuedPrompt(2, "left.md", "a", "upload", "", "", fanID("1"))
	e.mu.Lock()
	withQueue(t, e, items...)
	e.mu.Unlock()
	before, err := os.ReadFile(queuePath(s))
	must(t, err)
	chainTick(e, saturday(s, "00:01:00"))
	wantChainRuns(t, e, 1, "root.md", "right.md")
	run := newestRun(e)
	check := func(e *engine) {
		t.Helper()
		e.mu.Lock()
		defer e.mu.Unlock()
		left, join := e.queue.Entries[0], e.queue.Entries[1]
		if labels := queueLabels(e.queue); labels[left.ID] != "2a" || labels[join.ID] != "3a" || !slices.Equal(left.AfterSteps, []stepRef{{run, "root.md"}}) || !slices.Equal(join.AfterSteps, []stepRef{{run, "right.md"}}) || !slices.Equal(join.After, []string{left.ID}) || left.Line == nil || *left.Line != (runLine{run, "a"}) {
			t.Fatalf("what stayed: %v, %+v, %+v", labels, left, join)
		}
	}
	check(e)
	e.close()
	must(t, os.WriteFile(queuePath(s), before, 0600)) // a stop before the chain was saved
	check(idleEngine(t, s))
}

// TestFanOutHistory: a diamond that is scheduled again keeps its links.
func TestFanOutHistory(t *testing.T) {
	for name, test := range map[string]struct{ steps, want string }{
		"all of it":        {`["root.md","left.md","right.md","join.md"]`, "1a root, 2a left<root, 2b right<root, 3a join<left+right"},
		"without its root": {`["left.md","right.md","join.md"]`, "1a left, 1b right, 2a join<left+right"},
		"without a middle": {`["root.md","right.md","join.md"]`, "1a root, 2a right<root, 3a join<right"},
		"only its ends":    {`["root.md","join.md"]`, "1a root, 2a join<root"},
	} {
		t.Run(name, func(t *testing.T) {
			s := quietSettings(t, nil)
			e := idleEngine(t, s)
			e.mu.Lock()
			r := fanRun(t, e, "root a", "left a root", "right b root", "join a left right")
			for _, p := range r.Steps {
				transition(r, p, change{state: "done"}, time.Now())
			}
			r.Finished = time.Now()
			must(t, e.persist(r))
			e.mu.Unlock()
			queueWant(t, queueCall(t, e, http.MethodPost, "/api/queue", fmt.Sprintf(`{"history_steps":{"run":%q,"steps":%s},"new_chain":true}`, r.ID, test.steps)), http.StatusCreated, "")
			e.mu.Lock()
			defer e.mu.Unlock()
			must(t, queueCheck(e.queue))
			labels, names := queueLabels(e.queue), map[string]string{}
			var all []string
			for _, entry := range e.queue.Entries {
				names[entry.ID] = strings.TrimSuffix(entry.Name, ".md")
				var after []string
				for _, parent := range entry.After {
					after = append(after, names[parent])
				}
				text := labels[entry.ID] + " " + names[entry.ID]
				if len(after) > 0 {
					text += "<" + strings.Join(after, "+")
				}
				all = append(all, text)
			}
			if got := strings.Join(all, ", "); got != test.want {
				t.Fatalf("scheduled again: %s, want %s", got, test.want)
			}
		})
	}
}
