package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A change of a step is saved before its record is written, so the log never
// states what run.json does not hold (review 2, log-1 and log-3).

// TestTransitionSaves: every transition outside recover saves the run first.
func TestTransitionSaves(t *testing.T) {
	files, err := filepath.Glob("*.go")
	must(t, err)
	calls := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		tree, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		must(t, err)
		for _, decl := range tree.Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Body == nil || function.Name.Name == "recover" {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || !isIdent(call.Fun, "transition") || len(call.Args) != 4 {
					return true
				}
				calls++
				if literal, ok := call.Args[2].(*ast.CompositeLit); !ok || !hasKey(literal, "save") {
					t.Errorf("%s, %s: a transition that does not save first", file, function.Name.Name)
				}
				return true
			})
		}
	}
	if calls < 10 {
		t.Fatalf("found only %d calls of transition", calls)
	}
}

func hasKey(literal *ast.CompositeLit, key string) bool {
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok && isIdent(pair.Key, key) {
			return true
		}
	}
	return false
}

// TestSavedBeforeDone: an attempt that ends while run.json cannot be saved
// writes run.state_failed and no step.done. After the restart the step runs
// again and is done once.
func TestSavedBeforeDone(t *testing.T) {
	got := captureEvents(t)
	dir := t.TempDir()
	gate := filepath.Join(dir, "finish")
	must(t, syscall.Mkfifo(gate, 0600))
	script := filepath.Join(dir, "held")
	first := filepath.Join(dir, "first")
	heldAnswer := "#!/bin/sh\necho '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"slow-session\"}'\nif [ ! -e '" + first + "' ]; then touch '" + first + "'; read value < '" + gate + "'; fi\necho '{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"slow-session\",\"result\":\"Done\"}'\n"
	must(t, os.WriteFile(script, []byte(heldAnswer), 0700))
	s := quietSettings(t, func(c config) { c["harness"]["command"] = []string{script, "{prompt}"} })
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	e := engineFor(t, s)
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { p := r.getStep("1a-work.md"); return p.Status == "running" && p.Session != "" })
	saved, err := os.ReadFile(e.statePath(id))
	must(t, err)
	folderInPlace(t, e, id)
	must(t, os.WriteFile(gate, []byte("finish\n"), 0600))
	if _, ok := got.waitFor("run.state_failed", 10*time.Second); !ok {
		t.Fatalf("no run.state_failed: %v", eventNames(got.all()))
	}
	workersGone(t, e)
	if done := got.named("step.done"); len(done) > 0 {
		t.Fatalf("step.done although run.json still says running: %v", eventNames(got.all()))
	}
	e.close()
	must(t, os.RemoveAll(e.statePath(id)))
	must(t, os.WriteFile(e.statePath(id), saved, 0600))
	again := engineFor(t, s)
	t.Cleanup(again.close)
	finish(t, again, id, ended)
	if n := len(got.named("step.done")); n != 1 {
		t.Errorf("%d step.done for one step: %v", n, eventNames(got.all()))
	}
	if n := len(got.named("run.finished")); n != 1 {
		t.Errorf("%d run.finished: %v", n, eventNames(got.all()))
	}
}

// TestSavedBeforeAdvance: steps that a run moves on by itself, and the end of
// the run, are not written when run.json cannot be saved.
func TestSavedBeforeAdvance(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, nil)
	now := time.Now()
	night := run{ID: "2026-12-18_1700", Started: now.Add(-time.Hour), Stop: now.Add(-time.Minute), Steps: []*step{
		{Name: "1a-first.md", Chain: "1", Status: "failed", Attempts: 1, Finished: now.Add(-time.Hour)},
		{Name: "1b-next.md", Chain: "1", Status: "queued"},
		{Name: "2a-other.md", Chain: "2", Status: "queued"},
	}}
	savedRun(t, s, night)
	e := idleEngine(t, s)
	folderInPlace(t, e, night.ID)
	e.mu.Lock()
	e.dispatch(now)
	e.mu.Unlock()
	for _, event := range []string{"step.skipped", "step.not_started", "run.finished"} {
		if found := got.named(event); len(found) > 0 {
			t.Errorf("%s although run.json was not saved: %v", event, eventNames(got.all()))
		}
	}
	if len(got.named("run.state_failed")) == 0 {
		t.Errorf("no run.state_failed: %v", eventNames(got.all()))
	}
}

// TestSavedBeforeControl: what the operator does to a step is written only
// when it was saved, and the page gets the error.
func TestSavedBeforeControl(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, nil)
	now := time.Now()
	night := run{ID: "2026-12-18_1700", Started: now.Add(-time.Hour), Steps: []*step{
		{Name: "1a-done.md", Chain: "1", Status: "done", Attempts: 1, Finished: now.Add(-time.Hour)},
		{Name: "2a-waiting.md", Chain: "2", Status: "queued"},
	}}
	savedRun(t, s, night)
	e := idleEngine(t, s)
	folderInPlace(t, e, night.ID)
	for _, c := range []struct{ step, action string }{{"2a-waiting.md", "cancel"}, {"1a-done.md", "rerun"}, {"", "pause"}} {
		e.mu.Lock()
		r := e.getRun(night.ID)
		var p *step
		if c.step != "" {
			p = r.getStep(c.step)
		}
		err := e.control(r, p, c.action)
		e.fault = nil // so that the next action is tried
		e.mu.Unlock()
		if err == nil {
			t.Errorf("%s: no error although run.json was not saved", c.action)
		}
	}
	for _, event := range []string{"step.canceled", "step.requeued", "run.paused"} {
		if found := got.named(event); len(found) > 0 {
			t.Errorf("%s although run.json was not saved: %v", event, eventNames(got.all()))
		}
	}
}
