package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The rows of section 3 of tests.md that log-runs owns: every record of runs,
// steps, worktrees, reports and the nightly start, caused the way an operator
// would see it.

// quietSettings have no report model, so a run ends with its steps.
func quietSettings(t *testing.T, extra func(config)) *settings {
	t.Helper()
	return testSettings(t, func(c config) {
		c["report"]["url"] = ""
		if extra != nil {
			extra(c)
		}
	})
}

// startNight starts an engine with these prompts and their run. The engine ends with the test.
func startNight(t *testing.T, s *settings, files map[string]string) (*engine, string) {
	t.Helper()
	prompts(t, s, files)
	e := engineFor(t, s)
	t.Cleanup(e.close)
	return e, startTest(t, e)
}

func ended(r *run) bool { return !r.Finished.IsZero() }

// stepIn is true when the step has reached the state.
func stepIn(name, state string) func(*run) bool {
	return func(r *run) bool { return r.getStep(name).Status == state }
}

// locked runs f with the run under the engine's lock.
func locked(e *engine, id string, f func(r *run)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	f(e.getRun(id))
}

// about returns the records of the event about one step.
func about(got *capturedEvents, event, step string) []record {
	var found []record
	for _, r := range got.named(event) {
		if r.Step == step {
			found = append(found, r)
		}
	}
	return found
}

// one returns the only record of the event about the step, or fails the test.
func one(t *testing.T, got *capturedEvents, event, step string) record {
	t.Helper()
	found := about(got, event, step)
	if len(found) != 1 {
		t.Fatalf("%d records of %s about %q: %+v", len(found), event, step, found)
	}
	return found[0]
}

// is compares a field by its text, so that numbers and lists compare whatever
// their type.
func is(r record, key string, want any) bool {
	value, ok := r.Data[key]
	return ok && fmt.Sprint(value) == fmt.Sprint(want)
}

// isTime compares a time field, whether it is a time or its RFC 3339 text.
func isTime(r record, key string, want time.Time) bool {
	switch value := r.Data[key].(type) {
	case time.Time:
		return value.Equal(want)
	case string:
		parsed, err := time.Parse(time.RFC3339Nano, value)
		return err == nil && parsed.Equal(want)
	}
	return false
}

// textList is a field that holds a list of texts.
func textList(value any) []string {
	switch list := value.(type) {
	case []string:
		return list
	case []any:
		var texts []string
		for _, item := range list {
			texts = append(texts, fmt.Sprint(item))
		}
		return texts
	}
	return nil
}

// lacks is true when none of the fields are there.
func lacks(r record, keys ...string) bool {
	for _, key := range keys {
		if _, ok := r.Data[key]; ok {
			return false
		}
	}
	return true
}

// stepRecords are the step.* records about one step, in order.
func stepRecords(got *capturedEvents, step string) []string {
	var names []string
	for _, r := range got.all() {
		if strings.HasPrefix(r.Event, "step.") && r.Step == step {
			names = append(names, r.Event)
		}
	}
	return names
}

// TestTransition: every change of a step's state in the code names its event,
// apart from recover, which writes one run.recovered for the whole run.
func TestTransition(t *testing.T) {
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
			if !ok || function.Body == nil {
				continue
			}
			ast.Inspect(function.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || !isIdent(call.Fun, "transition") {
					return true
				}
				calls++
				if function.Name.Name != "recover" && !namesEvent(call) {
					t.Errorf("%s, %s: a transition without its event", file, function.Name.Name)
				}
				return true
			})
		}
	}
	if calls < 10 {
		t.Fatalf("found only %d calls of transition", calls)
	}
}

func isIdent(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

// namesEvent is true when the change of the call is a literal whose event is set.
func namesEvent(call *ast.CallExpr) bool {
	if len(call.Args) != 4 {
		return false
	}
	literal, ok := call.Args[2].(*ast.CompositeLit)
	if !ok {
		return false
	}
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if ok && isIdent(pair.Key, "event") && !isIdent(pair.Value, "nil") {
			return true
		}
	}
	return false
}

// 3. Steps

var _ = addEventCases(
	eventCase{event: "step.started", variant: "retry", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Fail twice"})
		finish(t, e, id, ended)
		found := about(got, "step.started", "1a-fail.md")
		if len(found) != 2 || !is(found[0], "attempt", 1) || !is(found[1], "attempt", 2) || !is(found[0], "resuming", false) || !is(found[1], "resuming", true) {
			t.Fatalf("started: %+v", found)
		}
		if !is(found[0], "chain", "a") || !is(found[0], "harness", "fake-claude") || !lacks(found[0], "note", "model") || !lacks(found[1], "note") {
			t.Fatalf("started: %+v", found)
		}
	}},
	eventCase{event: "step.started", variant: "another harness", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["backoff"] = "300ms" })
		other := filepath.Join(t.TempDir(), "other-claude")
		must(t, os.Symlink(s.list("harness", "command")[0], other))
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "---\nmodel: night-model\n---\n[FAIL] Fail twice"})
		finish(t, e, id, stepIn("1a-fail.md", "retrying"))
		e.mu.Lock()
		s.values["harness"]["command"] = append([]string{other}, s.list("harness", "command")[1:]...)
		e.mu.Unlock()
		finish(t, e, id, ended)
		found := about(got, "step.started", "1a-fail.md")
		if len(found) != 2 || !lacks(found[0], "note") || !is(found[1], "harness", "other-claude") || !is(found[1], "resuming", false) || !strings.Contains(fmt.Sprint(found[1].Data["note"]), "other-claude") || !is(found[0], "model", "night-model") {
			t.Fatalf("started: %+v", found)
		}
	}},
	eventCase{event: "step.done", variant: "without a repository", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		done := one(t, got, "step.done", "1a-work.md")
		answer, err := os.ReadFile(filepath.Join(s.folder("results"), id, "1a-work.md"))
		must(t, err)
		if !is(done, "answer_bytes", len(answer)) || !is(done, "attempts", 1) || !is(done, "waits", 0) || !lacks(done, "commits", "files_changed") {
			t.Fatalf("done: %+v", done)
		}
	}},
	eventCase{event: "step.waiting", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-limit.md": "[BUDGET:1] Wait once"})
		finish(t, e, id, ended)
		waiting := one(t, got, "step.waiting", "1a-limit.md")
		if !is(waiting, "waits", 1) || !is(waiting, "exit_code", 1) || waiting.Data["retry_at"] == nil {
			t.Fatalf("waiting: %+v", waiting)
		}
		if names := stepRecords(got, "1a-limit.md"); strings.Join(names, " ") != "step.started step.waiting step.started step.done" {
			t.Fatalf("records: %v", names)
		}
	}},
	eventCase{event: "step.retrying", variant: "run", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Fail twice"})
		finish(t, e, id, ended)
		retrying := one(t, got, "step.retrying", "1a-fail.md")
		if !is(retrying, "phase", "run") || !is(retrying, "exit_code", 2) || !is(retrying, "failures", 1) || !is(retrying, "max_retries", 1) || retrying.Data["retry_at"] == nil || !lacks(retrying, "git") {
			t.Fatalf("retrying: %+v", retrying)
		}
		if lines := textList(retrying.Data["last_lines"]); len(lines) == 0 || !strings.Contains(fieldText(retrying.Data["err"]), "Simulated failure") {
			t.Fatalf("retrying: %+v", retrying)
		}
	}},
	eventCase{event: "step.retrying", variant: "no repository", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["repo"] = t.TempDir() })
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		retrying := one(t, got, "step.retrying", "1a-work.md")
		if !is(retrying, "phase", "prepare") || !is(retrying, "git", "worktree") || !lacks(retrying, "exit_code", "last_lines") {
			t.Fatalf("retrying: %+v", retrying)
		}
	}},
	eventCase{event: "step.retrying", variant: "no program", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) {
			c["harness"]["command"] = []string{filepath.Join(t.TempDir(), "missing-harness"), "{prompt}"}
		})
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		retrying := one(t, got, "step.retrying", "1a-work.md")
		if !is(retrying, "phase", "prepare") || !lacks(retrying, "git", "exit_code", "last_lines") {
			t.Fatalf("retrying: %+v", retrying)
		}
	}},
	eventCase{event: "step.failed", variant: "attempt", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Fail once"})
		finish(t, e, id, ended)
		failed := one(t, got, "step.failed", "1a-fail.md")
		if !is(failed, "cause", "attempt") || !is(failed, "phase", "run") || !is(failed, "exit_code", 2) || !is(failed, "attempts", 1) || !is(failed, "answer_saved", true) || failed.Data["last_lines"] == nil {
			t.Fatalf("failed: %+v", failed)
		}
	}},
	eventCase{event: "step.failed", variant: "stop_time", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["backoff"] = "1m" })
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Retry later"})
		finish(t, e, id, stepIn("1a-fail.md", "retrying"))
		locked(e, id, func(r *run) { r.Stop = time.Now().Add(-time.Second) })
		finish(t, e, id, ended)
		failed := one(t, got, "step.failed", "1a-fail.md")
		if !is(failed, "cause", "stop_time") || !lacks(failed, "phase") || !is(failed, "attempts", 1) || !is(failed, "answer_saved", false) {
			t.Fatalf("failed: %+v", failed)
		}
	}},
	eventCase{event: "step.failed", variant: "cutoff", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["retry_minutes"] = 1.0 })
		e, id := startNight(t, s, map[string]string{"1a-limit.md": "[BUDGET:9] Wait long"})
		finish(t, e, id, stepIn("1a-limit.md", "waiting_for_budget"))
		locked(e, id, func(r *run) { r.Cutoff = time.Now().Add(-time.Second) })
		finish(t, e, id, ended)
		failed := one(t, got, "step.failed", "1a-limit.md")
		if !is(failed, "cause", "cutoff") || !lacks(failed, "phase") || !is(failed, "waits", 1) {
			t.Fatalf("failed: %+v", failed)
		}
	}},
	eventCase{event: "step.failed", variant: "result_not_saved", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "[SLEEP:300ms] Work"})
		answer := filepath.Join(s.folder("results"), id, "1a-work.md")
		must(t, os.MkdirAll(answer, 0750))
		write(t, filepath.Join(answer, "keep"), "a folder in place of the answer")
		finish(t, e, id, ended)
		failed := one(t, got, "step.failed", "1a-work.md")
		if !is(failed, "cause", "result_not_saved") || !is(failed, "phase", "save") || !is(failed, "answer_saved", false) {
			t.Fatalf("failed: %+v", failed)
		}
		if names := stepRecords(got, "1a-work.md"); strings.Join(names, " ") != "step.started step.failed" {
			t.Fatalf("records: %v", names)
		}
	}},
	eventCase{event: "step.failed", variant: "time limit", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
		e, id := startNight(t, s, map[string]string{"1a-hang.md": "---\ntimeout: 1s\n---\n[HANG] Never end"})
		finish(t, e, id, ended)
		failed := one(t, got, "step.failed", "1a-hang.md")
		if !is(failed, "cause", "attempt") || !is(failed, "phase", "run") || !strings.Contains(fieldText(failed.Data["err"]), "deadline") {
			t.Fatalf("failed: %+v", failed)
		}
	}},
	eventCase{event: "step.skipped", variant: "after a failure", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Fail", "2a-next.md": "Next", "3a-last.md": "Last"})
		finish(t, e, id, ended)
		for _, name := range []string{"2a-next.md", "3a-last.md"} {
			if skipped := one(t, got, "step.skipped", name); !is(skipped, "because", "1a-fail.md") || !is(skipped, "chain", "a") {
				t.Fatalf("skipped: %+v", skipped)
			}
		}
	}},
	eventCase{event: "step.skipped", variant: "after a cancel", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1b-slow.md": "[SLEEP:5s] Slow", "2b-next.md": "Next"})
		finish(t, e, id, stepIn("1b-slow.md", "running"))
		locked(e, id, func(r *run) { must(t, e.control(r, r.getStep("1b-slow.md"), "cancel")) })
		finish(t, e, id, ended)
		if skipped := one(t, got, "step.skipped", "2b-next.md"); !is(skipped, "because", "1b-slow.md") {
			t.Fatalf("skipped: %+v", skipped)
		}
	}},
	eventCase{event: "step.not_started", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-late.md": "Too late"})
		e := engineFor(t, s)
		t.Cleanup(e.close)
		stop := time.Now().Add(-time.Minute)
		e.mu.Lock()
		r, err := e.trigger("manual", time.Now())
		if err == nil {
			r.Stop = stop
		}
		e.mu.Unlock()
		must(t, err)
		finish(t, e, r.ID, ended)
		late := one(t, got, "step.not_started", "1a-late.md")
		if !isTime(late, "stop_at", stop) || !is(late, "chain", "a") || fieldText(late.Data["err"]) != "stop time reached" {
			t.Fatalf("not started: %+v", late)
		}
	}},
	eventCase{event: "step.canceled", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-slow.md": "[SLEEP:5s] Slow", "2a-next.md": "Next"})
		finish(t, e, id, stepIn("1a-slow.md", "running"))
		locked(e, id, func(r *run) {
			must(t, e.control(r, r.getStep("2a-next.md"), "cancel"))
			must(t, e.control(r, r.getStep("1a-slow.md"), "cancel"))
		})
		finish(t, e, id, ended)
		e.close() // the worker of the first one has ended
		if canceled := one(t, got, "step.canceled", "1a-slow.md"); !is(canceled, "was", "running") {
			t.Fatalf("canceled: %+v", canceled)
		}
		if canceled := one(t, got, "step.canceled", "2a-next.md"); !is(canceled, "was", "queued") {
			t.Fatalf("canceled: %+v", canceled)
		}
		if names := stepRecords(got, "1a-slow.md"); strings.Join(names, " ") != "step.started step.canceled" {
			t.Fatalf("records: %v", names)
		}
	}},
	eventCase{event: "step.requeued", cause: func(t *testing.T, got *capturedEvents) {
		s := testSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work", "2a-next.md": "Next", "1b-fail.md": "[FAIL] Fail"})
		reported := func(r *run) bool {
			return ended(r) && r.getStep("1a-work.md").Report == "ready" && r.getStep("2a-next.md").Report == "ready" && r.getStep("1b-fail.md").Report == "ready"
		}
		finish(t, e, id, reported)
		report := filepath.Join(s.folder("responses"), id, "1a-work.html")
		must(t, os.Remove(report))
		must(t, os.MkdirAll(report, 0750))
		write(t, filepath.Join(report, "keep"), "a folder in place of the old report")
		locked(e, id, func(r *run) { must(t, e.control(r, r.getStep("1b-fail.md"), "retry")) })
		finish(t, e, id, reported)
		locked(e, id, func(r *run) { must(t, e.control(r, r.getStep("1a-work.md"), "rerun")) })
		finish(t, e, id, ended)
		if retried := one(t, got, "step.requeued", "1b-fail.md"); !is(retried, "action", "retry") || !lacks(retried, "leftover") {
			t.Fatalf("requeued: %+v", retried)
		}
		if rerun := one(t, got, "step.requeued", "1a-work.md"); !is(rerun, "action", "rerun") || !is(rerun, "leftover", []string{report}) {
			t.Fatalf("requeued: %+v", rerun)
		}
		if follower := one(t, got, "step.requeued", "2a-next.md"); !is(follower, "action", "rerun") || !lacks(follower, "leftover") {
			t.Fatalf("requeued: %+v", follower)
		}
	}},
	eventCase{event: "step.interrupted", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-slow.md": "[SLEEP:5s] Slow"})
		e := engineFor(t, s)
		id := startTest(t, e)
		finish(t, e, id, stepIn("1a-slow.md", "running"))
		e.close()
		if interrupted := one(t, got, "step.interrupted", "1a-slow.md"); !is(interrupted, "attempt", 1) {
			t.Fatalf("interrupted: %+v", interrupted)
		}
		again, err := newEngine(s)
		must(t, err)
		defer again.close()
		if r := again.getRun(id); r.Steps[0].Status != "queued" || len(got.named("step.failed")) > 0 || len(got.named("run.recovered")) > 0 {
			t.Fatalf("after the start: %+v, %v", r.Steps[0], stepRecords(got, "1a-slow.md"))
		}
	}},
	eventCase{event: "step.session_lost", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-work.md": "Work"})
		e := engineFor(t, s)
		t.Cleanup(e.close)
		e.mu.Lock()
		r, err := e.trigger("manual", time.Now())
		if err == nil {
			r.Steps[0].Session, r.Steps[0].Harness = "gone", "fake-claude"
		}
		e.mu.Unlock()
		must(t, err)
		if done := finish(t, e, r.ID, ended); done.Steps[0].Status != "done" {
			t.Fatalf("step: %+v", done.Steps[0])
		}
		if lost := one(t, got, "step.session_lost", "1a-work.md"); !is(lost, "harness", "fake-claude") {
			t.Fatalf("lost: %+v", lost)
		}
	}},
)
