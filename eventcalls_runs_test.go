package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// oneAbout returns the only record of the event about the step, or fails the test.
func oneAbout(t *testing.T, got *capturedEvents, event, step string) record {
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

// TestTransitionSource: a record that transition writes names the line that
// called transition, not a line of transition itself.
func TestTransitionSource(t *testing.T) {
	got := captureEvents(t)
	s := quietSettings(t, nil)
	e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
	finish(t, e, id, ended)
	done := oneAbout(t, got, "step.done", "1a-work.md")
	file, number, _ := strings.Cut(done.Src, ":")
	line, err := strconv.Atoi(number)
	if err != nil {
		t.Fatalf("src: %q", done.Src)
	}
	b, err := os.ReadFile(file)
	must(t, err)
	lines := strings.Split(string(b), "\n")
	if line < 1 || line > len(lines) || !strings.Contains(lines[line-1], "transition(") || !strings.Contains(lines[line-1], "stepDone") {
		t.Fatalf("src %s is the line %q", done.Src, lines[min(max(line, 1), len(lines))-1])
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
		done := oneAbout(t, got, "step.done", "1a-work.md")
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
		waiting := oneAbout(t, got, "step.waiting", "1a-limit.md")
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
		retrying := oneAbout(t, got, "step.retrying", "1a-fail.md")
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
		retrying := oneAbout(t, got, "step.retrying", "1a-work.md")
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
		retrying := oneAbout(t, got, "step.retrying", "1a-work.md")
		if !is(retrying, "phase", "prepare") || !lacks(retrying, "git", "exit_code", "last_lines") {
			t.Fatalf("retrying: %+v", retrying)
		}
	}},
	eventCase{event: "step.failed", variant: "attempt", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Fail once"})
		finish(t, e, id, ended)
		failed := oneAbout(t, got, "step.failed", "1a-fail.md")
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
		failed := oneAbout(t, got, "step.failed", "1a-fail.md")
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
		failed := oneAbout(t, got, "step.failed", "1a-limit.md")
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
		failed := oneAbout(t, got, "step.failed", "1a-work.md")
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
		failed := oneAbout(t, got, "step.failed", "1a-hang.md")
		if !is(failed, "cause", "attempt") || !is(failed, "phase", "run") || !strings.Contains(fieldText(failed.Data["err"]), "deadline") {
			t.Fatalf("failed: %+v", failed)
		}
	}},
	eventCase{event: "step.skipped", variant: "after a failure", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["budget"]["max_retries"] = 0 })
		e, id := startNight(t, s, map[string]string{"1a-fail.md": "[FAIL] Fail", "2a-next.md": "Next", "3a-last.md": "Last"})
		finish(t, e, id, ended)
		for _, name := range []string{"2a-next.md", "3a-last.md"} {
			if skipped := oneAbout(t, got, "step.skipped", name); !is(skipped, "because", "1a-fail.md") || !is(skipped, "chain", "a") {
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
		if skipped := oneAbout(t, got, "step.skipped", "2b-next.md"); !is(skipped, "because", "1b-slow.md") {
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
		late := oneAbout(t, got, "step.not_started", "1a-late.md")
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
		if canceled := oneAbout(t, got, "step.canceled", "1a-slow.md"); !is(canceled, "was", "running") {
			t.Fatalf("canceled: %+v", canceled)
		}
		if canceled := oneAbout(t, got, "step.canceled", "2a-next.md"); !is(canceled, "was", "queued") {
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
		if retried := oneAbout(t, got, "step.requeued", "1b-fail.md"); !is(retried, "action", "retry") || !lacks(retried, "leftover") {
			t.Fatalf("requeued: %+v", retried)
		}
		if rerun := oneAbout(t, got, "step.requeued", "1a-work.md"); !is(rerun, "action", "rerun") || !is(rerun, "leftover", []string{report}) {
			t.Fatalf("requeued: %+v", rerun)
		}
		if follower := oneAbout(t, got, "step.requeued", "2a-next.md"); !is(follower, "action", "rerun") || !lacks(follower, "leftover") {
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
		if interrupted := oneAbout(t, got, "step.interrupted", "1a-slow.md"); !is(interrupted, "attempt", 1) {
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
		if lost := oneAbout(t, got, "step.session_lost", "1a-work.md"); !is(lost, "harness", "fake-claude") {
			t.Fatalf("lost: %+v", lost)
		}
	}},
)

// 2. Runs

// idleEngine is an engine whose loop does not run, so nothing is launched. It
// ends with the test.
func idleEngine(t *testing.T, s *settings) *engine {
	t.Helper()
	e, err := newEngine(s)
	must(t, err)
	t.Cleanup(e.close)
	return e
}

// runRecord returns the only record of the event about the run, or fails the test.
func runRecord(t *testing.T, got *capturedEvents, event, id string) record {
	t.Helper()
	var found []record
	for _, r := range got.named(event) {
		if r.Run == id {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d records of %s about %s: %+v", len(found), event, id, found)
	}
	return found[0]
}

// triggered starts the inbox of an engine by hand or by the schedule.
func triggered(e *engine, by string) (*run, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.trigger(by, time.Now())
}

var _ = addEventCases(
	eventCase{event: "run.started", variant: "manual", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One", "2a-two.md": "Two", "1b-other.md": "Other"})
		r, err := triggered(idleEngine(t, s), "manual")
		must(t, err)
		started := runRecord(t, got, "run.started", r.ID)
		if !is(started, "trigger", "manual") || !is(started, "steps", 3) || !is(started, "chains", 2) || !lacks(started, "stop_at", "cutoff_at") {
			t.Fatalf("started: %+v", started)
		}
	}},
	eventCase{event: "run.started", variant: "schedule", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) {
			c["schedule"]["stop_after"] = "07:30"
			c["budget"]["cutoff"] = "08:00"
		})
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		r, err := triggered(idleEngine(t, s), "schedule")
		must(t, err)
		started := runRecord(t, got, "run.started", r.ID)
		if !is(started, "trigger", "schedule") || !isTime(started, "stop_at", r.Stop) || !isTime(started, "cutoff_at", r.Cutoff) {
			t.Fatalf("started: %+v", started)
		}
	}},
	eventCase{event: "run.started", variant: "recurring", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		e.mu.Lock()
		r, err := e.createRun(time.Now(), []prompt{{Name: "prompt.md", Chain: "a", Order: 1, Raw: []byte("Report")}}, &origin{ScheduleID: "daily"}, nil, "recurring")
		e.mu.Unlock()
		must(t, err)
		started := runRecord(t, got, "run.started", r.ID)
		if !is(started, "trigger", "recurring") || started.Schedule != "daily" || !is(started, "steps", 1) {
			t.Fatalf("started: %+v", started)
		}
	}},
	eventCase{event: "run.nothing_to_start", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		_, empty := triggered(e, "manual")
		prompts(t, s, map[string]string{"notes.md": "Not a prompt"})
		_, ignored := triggered(e, "schedule")
		found := got.named("run.nothing_to_start")
		if empty == nil || ignored == nil || len(found) != 2 || !is(found[0], "trigger", "manual") || !is(found[1], "trigger", "schedule") || len(got.named("run.not_started")) > 0 {
			t.Fatalf("nothing to start: %+v", got.all())
		}
	}},
	eventCase{event: "run.not_started", variant: "run_active", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		_, err := triggered(e, "manual")
		must(t, err)
		prompts(t, s, map[string]string{"1a-one.md": "Again"})
		if _, err = triggered(e, "manual"); err == nil {
			t.Fatal("a second run started")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "run_active") || !is(refused[0], "trigger", "manual") || !lacks(refused[0], "file", "leftover") {
			t.Fatalf("not started: %+v", refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "invalid_prompt", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-open.md": "---\nmodel: x\nThe front matter never closes", "2a-fine.md": "Fine"})
		if _, err := triggered(idleEngine(t, s), "schedule"); err == nil {
			t.Fatal("a broken prompt started")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "invalid_prompt") || !is(refused[0], "file", "1a-open.md") || !is(refused[0], "trigger", "schedule") {
			t.Fatalf("not started: %+v", refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "error", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		must(t, os.RemoveAll(s.folder("archive")))
		write(t, s.folder("archive"), "a file in place of the archive")
		if _, err := triggered(e, "manual"); err == nil {
			t.Fatal("a run started without its archive")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "error") || !lacks(refused[0], "file") {
			t.Fatalf("not started: %+v", refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "leftover", cause: func(t *testing.T, got *capturedEvents) {
		if os.Geteuid() == 0 {
			t.Skip("root removes a locked folder")
		}
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		// A start that fails in a locked folder leaves nothing, so the leftover
		// comes from discardRun on a folder locked afterwards.
		kept := filepath.Join(s.folder("archive"), "2026-12-18_1700")
		must(t, os.MkdirAll(kept, 0750))
		write(t, filepath.Join(kept, "1a-one.md"), "One")
		must(t, os.Chmod(s.folder("archive"), 0500))
		t.Cleanup(func() { os.Chmod(s.folder("archive"), 0750) })
		e.mu.Lock()
		leftover := e.discardRun("2026-12-18_1700")
		e.noteStartError("manual", &startError{Reason: "error", Leftover: leftover, Err: errors.New("the share failed")})
		e.mu.Unlock()
		refused := got.named("run.not_started")
		if len(leftover) != 1 || leftover[0] != kept || len(refused) != 1 || !is(refused[0], "leftover", []string{kept}) {
			t.Fatalf("not started: %v, %+v", leftover, refused)
		}
	}},
	eventCase{event: "run.finished", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["max_parallel_chains"] = 1 })
		e, id := startNight(t, s, map[string]string{
			"1a-done.md": "Done", "1b-fail.md": "---\nmax_retries: 0\n---\n[FAIL] Fail", "2b-skipped.md": "Skipped",
			"1c-cancel.md": "[SLEEP:5s] Canceled", "1d-late.md": "Never started",
		})
		finish(t, e, id, stepIn("1c-cancel.md", "running"))
		locked(e, id, func(r *run) {
			must(t, e.control(r, r.getStep("1c-cancel.md"), "cancel"))
			r.Stop = time.Now().Add(-time.Second)
		})
		finish(t, e, id, ended)
		finished, started := runRecord(t, got, "run.finished", id), runRecord(t, got, "run.started", id)
		total := 0
		for _, key := range []string{"done", "failed", "skipped", "canceled", "not_started"} {
			if !is(finished, key, 1) {
				t.Errorf("%s: %+v", key, finished)
			}
			total++
		}
		if !is(started, "steps", total) || finished.Data["duration_s"] == nil {
			t.Fatalf("finished: %+v, started: %+v", finished, started)
		}
	}},
	eventCase{event: "run.paused", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		r, err := triggered(e, "manual")
		must(t, err)
		locked(e, r.ID, func(r *run) {
			must(t, e.control(r, nil, "pause"))
			must(t, e.control(r, nil, "pause"))
		})
		runRecord(t, got, "run.paused", r.ID)
	}},
	eventCase{event: "run.resumed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		r, err := triggered(e, "manual")
		must(t, err)
		locked(e, r.ID, func(r *run) {
			must(t, e.control(r, nil, "resume"))
			must(t, e.control(r, nil, "pause"))
			must(t, e.control(r, nil, "resume"))
		})
		runRecord(t, got, "run.resumed", r.ID)
	}},
	eventCase{event: "run.recovered", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-busy.md": "Busy", "1b-report.md": "Report"})
		first, err := newEngine(s)
		must(t, err)
		first.mu.Lock()
		busy, err := first.trigger("manual", time.Now())
		if err == nil {
			busy.getStep("1a-busy.md").Status = "running"
			p := busy.getStep("1b-report.md")
			p.Status, p.Report = "done", "generating"
			err = first.persist(busy)
		}
		first.mu.Unlock()
		must(t, err)
		prompts(t, s, map[string]string{"1a-old.md": "Old"})
		first.mu.Lock()
		old, err := first.createRun(time.Now().Add(-time.Hour), []prompt{{Name: "1a-old.md", Chain: "a", Order: 1, Raw: []byte("Old")}}, nil, nil, "manual")
		if err == nil {
			old.Steps[0].Status, old.Finished = "done", time.Now()
			err = first.persist(old)
		}
		first.mu.Unlock()
		must(t, err)
		first.close()
		idleEngine(t, s)
		recovered := runRecord(t, got, "run.recovered", busy.ID)
		if !is(recovered, "steps", []string{"1a-busy.md"}) || !is(recovered, "reports", []string{"1b-report.md"}) || len(got.named("run.recovered")) != 1 {
			t.Fatalf("recovered: %+v", got.named("run.recovered"))
		}
		for _, r := range got.all() {
			if strings.HasPrefix(r.Event, "step.") {
				t.Fatalf("a step record: %+v", r)
			}
		}
	}},
	eventCase{event: "run.state_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "[SLEEP:400ms] Work"})
		finish(t, e, id, stepIn("1a-work.md", "running"))
		state := e.statePath(id)
		must(t, os.Remove(state))
		must(t, os.MkdirAll(state, 0750))
		write(t, filepath.Join(state, "keep"), "a folder in place of run.json")
		if _, ok := got.waitFor("run.state_failed", 5*time.Second); !ok {
			t.Fatal("no record")
		}
		locked(e, id, func(r *run) {
			e.persist(r)
			e.persist(r)
		})
		failed := got.named("run.state_failed")
		if !is(failed[0], "file", state) || failed[0].Run != id {
			t.Fatalf("state failed: %+v", failed)
		}
		wantFolds(t, failed)
	}},
	eventCase{event: "run.overview_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "[SLEEP:300ms] Work"})
		index := filepath.Join(s.folder("responses"), id, "index.html")
		must(t, os.Remove(index))
		must(t, os.MkdirAll(index, 0750))
		write(t, filepath.Join(index, "keep"), "a folder in place of the overview")
		if r := finish(t, e, id, ended); r.Steps[0].Status != "done" {
			t.Fatalf("the run did not go on: %+v", r.Steps[0])
		}
		failed := got.named("run.overview_failed")
		if len(failed) == 0 || !is(failed[0], "file", index) || failed[0].Run != id {
			t.Fatalf("overview failed: %+v", failed)
		}
		wantFolds(t, failed)
	}},
)

// 4. Worktrees and Git

// testRepo makes a repository with one commit beside the settings.
func testRepo(t *testing.T, s *settings) string {
	t.Helper()
	repo := filepath.Join(filepath.Dir(s.file), "repo")
	must(t, os.Mkdir(repo, 0750))
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-q", "--allow-empty", "-m", "Initial"}} {
		command := exec.Command("git", args...)
		command.Dir = repo
		if b, err := command.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	return repo
}

// committing is a harness that commits one new file and answers.
const committing = `#!/bin/sh
sleep 0.2
echo change > made.txt
git add made.txt && git -c user.name=Night -c user.email=night@example.invalid commit -qm "Make a file" >/dev/null 2>&1
echo "Committed one file"
`

// gitShim is Git that fails for the subcommand in FAIL_GIT and is Git otherwise.
const gitShim = `#!/bin/sh
if [ "$3" = "$FAIL_GIT" ]; then echo "fatal: $3 failed on purpose" >&2; exit 128; fi
exec git "$@"
`

// repoSettings run steps in worktrees of a new repository, with a harness that
// commits a file and Git that fails for the subcommand failing names.
func repoSettings(t *testing.T, failing string) *settings {
	t.Helper()
	dir := t.TempDir()
	harness, shim := filepath.Join(dir, "commit"), filepath.Join(dir, "git")
	must(t, os.WriteFile(harness, []byte(committing), 0700))
	must(t, os.WriteFile(shim, []byte(gitShim), 0700))
	t.Setenv("FAIL_GIT", failing)
	s := quietSettings(t, func(c config) {
		c["harness"]["command"] = []string{harness, "{prompt}"}
		c["chains"]["git_command"] = shim
	})
	s.values["chains"]["repo"] = testRepo(t, s)
	return s
}

// diffFailed runs one committing step whose Git fails for a subcommand.
func diffFailed(failing, command string) func(t *testing.T, got *capturedEvents) {
	return func(t *testing.T, got *capturedEvents) {
		s := repoSettings(t, failing)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		if failing == "" {
			patch := filepath.Join(s.folder("results"), id, "1a-work.diff")
			must(t, os.MkdirAll(patch, 0750))
			write(t, filepath.Join(patch, "keep"), "a folder in place of the patch")
		}
		if r := finish(t, e, id, ended); r.Steps[0].Status != "done" {
			t.Fatalf("step: %+v", r.Steps[0])
		}
		if failed := oneAbout(t, got, "step.diff_failed", "1a-work.md"); !is(failed, "command", command) {
			t.Fatalf("diff failed: %+v", failed)
		}
	}
}

var _ = addEventCases(
	eventCase{event: "step.done", variant: "with a repository", cause: func(t *testing.T, got *capturedEvents) {
		s := repoSettings(t, "")
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		if done := oneAbout(t, got, "step.done", "1a-work.md"); !is(done, "commits", 1) || !is(done, "files_changed", 1) || !is(done, "answer_bytes", len("Committed one file")) {
			t.Fatalf("done: %+v", done)
		}
	}},
	eventCase{event: "step.diff_failed", variant: "rev-parse", cause: diffFailed("rev-parse", "rev-parse")},
	eventCase{event: "step.diff_failed", variant: "log", cause: diffFailed("log", "log")},
	eventCase{event: "step.diff_failed", variant: "diff", cause: diffFailed("diff", "diff")},
	eventCase{event: "step.diff_failed", variant: "save", cause: diffFailed("", "save")},
	eventCase{event: "worktree.created", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		repo := testRepo(t, s)
		s.values["chains"]["repo"] = repo
		e, id := startNight(t, s, map[string]string{"1a-first.md": "First", "2a-second.md": "Second"})
		finish(t, e, id, ended)
		created := got.named("worktree.created")
		if len(created) != 1 || created[0].Run != id || !is(created[0], "chain", "a") || !is(created[0], "repo", repo) || !is(created[0], "path", filepath.Join(s.folder("worktrees"), id, "a")) || !strings.Contains(fmt.Sprint(created[0].Data["branch"]), "chain-a") {
			t.Fatalf("created: %+v", created)
		}
	}},
	eventCase{event: "worktree.cleaned", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["cleanup_days"] = 1 })
		repo := testRepo(t, s)
		e := idleEngine(t, s)
		now := time.Now()
		path, _, _, err := prepareWorktree(context.Background(), s, "old", "a", overrides{Repo: repo})
		must(t, err)
		e.mu.Lock()
		e.runs = append(e.runs, &run{ID: "old", Finished: now.AddDate(0, 0, -2)})
		e.cleanup(now)
		e.cleanup(now)
		e.mu.Unlock()
		if cleaned := got.named("worktree.cleaned"); len(cleaned) != 1 || !is(cleaned[0], "removed", 1) {
			t.Fatalf("cleaned: %+v", cleaned)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("the worktree is still there")
		}
	}},
	eventCase{event: "worktree.kept", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["cleanup_days"] = 1 })
		repo := testRepo(t, s)
		e := idleEngine(t, s)
		now := time.Now()
		dirty, _, _, err := prepareWorktree(context.Background(), s, "old", "a", overrides{Repo: repo})
		must(t, err)
		write(t, filepath.Join(dirty, "uncommitted.txt"), "work in progress")
		broken, _, _, err := prepareWorktree(context.Background(), s, "old", "b", overrides{Repo: repo})
		must(t, err)
		metadata := filepath.Join(s.folder("worktrees"), "old", ".b.json")
		write(t, metadata, "{")
		e.mu.Lock()
		e.runs = append(e.runs, &run{ID: "old", Finished: now.AddDate(0, 0, -2)})
		e.cleanup(now)
		e.mu.Unlock()
		kept := got.named("worktree.kept")
		if len(kept) != 1 || !is(kept[0], "count", 2) || len(got.named("worktree.cleaned")) > 0 {
			t.Fatalf("kept: %+v", kept)
		}
		text := fmt.Sprint(kept[0].Data["kept"])
		if !strings.Contains(text, dirty) || !strings.Contains(text, metadata) || !strings.Contains(text, "worktree") {
			t.Fatalf("kept: %s", text)
		}
		for _, path := range []string{dirty, broken} {
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("a kept worktree went: %v", err)
			}
		}
	}},
	eventCase{event: "git.command", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["logs"]["level"] = "debug" })
		repo := testRepo(t, s)
		s.values["chains"]["repo"] = repo
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, ended)
		if _, err := git(context.Background(), s, repo, "rev-parse", "no-such-ref"); err == nil {
			t.Fatal("a missing ref was found")
		}
		commands := got.named("git.command")
		seen := map[string]bool{}
		for _, r := range commands {
			seen[fmt.Sprint(r.Data["command"], " ", r.Data["ok"])] = true
			if strings.Contains(fmt.Sprint(r.Data), "HEAD") || strings.Contains(fmt.Sprint(r.Data), repo) || r.Data["duration_ms"] == nil {
				t.Fatalf("more than the first word: %+v", r)
			}
		}
		for _, want := range []string{"worktree true", "rev-parse true", "log true", "diff true", "rev-parse false"} {
			if !seen[want] {
				t.Errorf("no %s in %v", want, seen)
			}
		}
	}},
)

// 6. Reports and the model

// modelServer is a model server in the test's transport: answer gives the
// status and body for a path.
func modelServer(s *settings, answer func(path string) (int, any)) *reportModel {
	m := newReportModel(s)
	m.client.Transport = transportFunc(func(req *http.Request) (*http.Response, error) {
		io.Copy(io.Discard, req.Body)
		status, body := answer(req.URL.Path)
		response := httptest.NewRecorder()
		response.Header().Set("Content-Type", "application/json")
		response.WriteHeader(status)
		json.NewEncoder(response).Encode(body)
		return response.Result(), nil
	})
	return m
}

// reportedNight runs one step and waits for its report. model makes the
// model of each report.
func reportedNight(t *testing.T, model func(*settings) *reportModel) (*engine, *settings, string) {
	t.Helper()
	s := testSettings(t, nil)
	prompts(t, s, map[string]string{"1a-work.md": "Work"})
	e := engineFor(t, s)
	t.Cleanup(e.close)
	if model != nil {
		e.mu.Lock()
		e.model = model
		e.mu.Unlock()
	}
	id := startTest(t, e)
	finish(t, e, id, func(r *run) bool { return ended(r) && r.Steps[0].Report == "ready" })
	return e, s, id
}

// reportAgain changes the step, asks for a new report and waits for it.
func reportAgain(t *testing.T, got *capturedEvents, e *engine, id string, change func(p *step)) {
	t.Helper()
	before := len(got.named("report.ready"))
	locked(e, id, func(r *run) {
		change(r.Steps[0])
		must(t, e.control(r, r.Steps[0], "report"))
	})
	for deadline := time.Now().Add(10 * time.Second); len(got.named("report.ready")) == before; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no new report")
		}
	}
}

// incomplete causes report.incomplete by a change before a new report.
func incomplete(missing string, change func(t *testing.T, s *settings, id string, p *step)) func(t *testing.T, got *capturedEvents) {
	return func(t *testing.T, got *capturedEvents) {
		e, s, id := reportedNight(t, nil)
		if missing == "summary" {
			e.mu.Lock()
			e.model = func(s *settings) *reportModel { return fakeModel(s, true) }
			e.mu.Unlock()
		}
		reportAgain(t, got, e, id, func(p *step) { change(t, s, id, p) })
		found := got.named("report.incomplete")
		if len(found) != 1 || !is(found[0], "missing", []string{missing}) || found[0].Step != "1a-work.md" {
			t.Fatalf("incomplete: %+v", found)
		}
	}
}

func stateFile(s *settings, id, name string) string {
	return filepath.Join(s.folder("results"), id, ".state", name)
}

var _ = addEventCases(
	eventCase{event: "report.ready", variant: "counted by the server", cause: func(t *testing.T, got *capturedEvents) {
		withUsage := func(s *settings) *reportModel {
			return modelServer(s, func(path string) (int, any) {
				if path == "/tokenize" {
					return 404, map[string]string{"detail": "Not Found"}
				}
				return 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": testSummary}}}, "usage": map[string]int{"prompt_tokens": 120, "completion_tokens": 30}}
			})
		}
		reportedNight(t, withUsage)
		ready := oneAbout(t, got, "report.ready", "1a-work.md")
		if !is(ready, "prompt_tokens", 120) || !is(ready, "completion_tokens", 30) || !is(ready, "estimated_tokens", true) || !is(ready, "model", "test-model") || !is(ready, "calls", 1) || ready.Data["duration_s"] == nil {
			t.Fatalf("ready: %+v", ready)
		}
	}},
	eventCase{event: "report.ready", variant: "not counted", cause: func(t *testing.T, got *capturedEvents) {
		reportedNight(t, nil)
		ready := oneAbout(t, got, "report.ready", "1a-work.md")
		if !lacks(ready, "prompt_tokens", "completion_tokens") || !is(ready, "estimated_tokens", false) {
			t.Fatalf("ready: %+v", ready)
		}
	}},
	eventCase{event: "report.failed", cause: func(t *testing.T, got *capturedEvents) {
		s := testSettings(t, nil)
		prompts(t, s, map[string]string{"1a-work.md": "Work"})
		e := engineFor(t, s)
		t.Cleanup(e.close)
		e.mu.Lock()
		e.model = func(s *settings) *reportModel {
			return modelServer(s, func(string) (int, any) { return 500, map[string]string{"message": "KV cache full"} })
		}
		e.mu.Unlock()
		startTest(t, e)
		for deadline := time.Now().Add(10 * time.Second); len(got.named("report.failed")) < 3; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("not three failures")
			}
		}
		e.close()
		failed := got.named("report.failed")
		if !is(failed[0], "status", 500) || !strings.Contains(fieldText(failed[0].Data["err"]), "KV cache full") || failed[0].Data["retry_at"] == nil || failed[0].Step != "1a-work.md" {
			t.Fatalf("failed: %+v", failed[0])
		}
		wantFolds(t, failed)
	}},
	eventCase{event: "report.incomplete", variant: "answer", cause: incomplete("answer", func(t *testing.T, s *settings, id string, p *step) {
		must(t, os.Remove(filepath.Join(s.folder("results"), id, "1a-work.md")))
	})},
	eventCase{event: "report.incomplete", variant: "session", cause: incomplete("session", func(t *testing.T, s *settings, id string, p *step) {
		log := stateFile(s, id, "1a-work.md.log")
		must(t, os.Remove(log))
		must(t, os.MkdirAll(log, 0750))
		write(t, filepath.Join(log, "keep"), "a folder in place of the step log")
	})},
	eventCase{event: "report.incomplete", variant: "session_cut", cause: incomplete("session_cut", func(t *testing.T, s *settings, id string, p *step) {
		p.Output = &outputState{State: "cut", At: time.Now(), LimitMB: 200}
	})},
	eventCase{event: "report.incomplete", variant: "session_removed", cause: incomplete("session_removed", func(t *testing.T, s *settings, id string, p *step) {
		must(t, os.Remove(stateFile(s, id, "1a-work.md.log")))
		must(t, os.Remove(stateFile(s, id, "1a-work.md.times")))
		p.Output = &outputState{State: "removed", At: time.Now(), KeepDays: 7}
	})},
	eventCase{event: "report.incomplete", variant: "summary", cause: incomplete("summary", func(t *testing.T, s *settings, id string, p *step) {})},
	eventCase{event: "report.requeued", cause: func(t *testing.T, got *capturedEvents) {
		e, _, id := reportedNight(t, nil)
		reportAgain(t, got, e, id, func(p *step) {})
		oneAbout(t, got, "report.requeued", "1a-work.md")
	}},
	eventCase{event: "model.called", variant: "report", cause: func(t *testing.T, got *capturedEvents) {
		reportedNight(t, nil)
		called := map[string]bool{}
		for _, r := range got.named("model.called") {
			called[fmt.Sprint(r.Data["purpose"], " ", r.Data["endpoint"], " ", r.Data["status"])] = r.Step == "1a-work.md"
		}
		if !called["report /v1/chat/completions 200"] || !called["report /tokenize 200"] {
			t.Fatalf("called: %v", called)
		}
	}},
	eventCase{event: "model.called", variant: "test", cause: func(t *testing.T, got *capturedEvents) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			respond(w, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "NIGHTAGENT_OK"}}}, "usage": map[string]int{"prompt_tokens": 9, "completion_tokens": 3}})
		}))
		defer server.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = server.URL })
		_, err := testModel(context.Background(), s)
		must(t, err)
		called := got.named("model.called")
		if len(called) != 1 || !is(called[0], "purpose", "test") || !is(called[0], "status", 200) || !is(called[0], "prompt_tokens", 9) || !is(called[0], "completion_tokens", 3) {
			t.Fatalf("called: %+v", called)
		}
	}},
	eventCase{event: "model.called", variant: "refused", cause: func(t *testing.T, got *capturedEvents) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		must(t, err)
		address := listener.Addr().String()
		listener.Close()
		s := testSettings(t, func(c config) { c["report"]["url"] = "http://" + address })
		if _, err := testModel(context.Background(), s); err == nil {
			t.Fatal("a closed port answered")
		}
		called := got.named("model.called")
		if len(called) != 1 || !is(called[0], "purpose", "test") || !lacks(called[0], "status", "prompt_tokens") {
			t.Fatalf("called: %+v", called)
		}
	}},
)

// 5. Prompts and 7. the nightly start

// nightlySettings start the inbox at 17:00 on Fridays.
func nightlySettings(t *testing.T) *settings {
	t.Helper()
	return quietSettings(t, func(c config) {
		c["schedule"]["days"] = []string{"Friday"}
		c["schedule"]["start"] = "17:00"
	})
}

// friday is 2026-12-18, a Friday, at that time in the timezone of the settings.
func friday(s *settings, clock string) time.Time {
	t, _ := time.ParseInLocation("2006-01-02 15:04:05", "2026-12-18 "+clock, s.zone)
	return t
}

// keep clears the inbox of these prompts, as a run that took them does.
func keep(t *testing.T, s *settings, items ...prompt) {
	t.Helper()
	e := idleEngine(t, s)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearInbox("2026-12-18_1700", items)
}

// recordsAfter is true when the first record of later comes after the first of earlier.
func recordsAfter(got *capturedEvents, earlier, later string) bool {
	first := map[string]int{}
	for i, r := range got.all() {
		if _, ok := first[r.Event]; !ok {
			first[r.Event] = i
		}
	}
	a, okA := first[earlier]
	b, okB := first[later]
	return okA && okB && a < b
}

var _ = addEventCases(
	eventCase{event: "prompt.kept", variant: "changed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-changed.md": "Edited after the start"})
		keep(t, s, prompt{Name: "1a-changed.md", Raw: []byte("As it started")})
		kept := got.named("prompt.kept")
		if len(kept) != 1 || !is(kept[0], "why", "changed") || !is(kept[0], "file", "1a-changed.md") || kept[0].Run != "2026-12-18_1700" {
			t.Fatalf("kept: %+v", kept)
		}
		if _, err := os.Stat(filepath.Join(s.folder("inbox"), "1a-changed.md")); err != nil {
			t.Fatal("the changed prompt was removed")
		}
	}},
	eventCase{event: "prompt.kept", variant: "unreadable", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		must(t, os.MkdirAll(filepath.Join(s.folder("inbox"), "1a-folder.md"), 0750))
		keep(t, s, prompt{Name: "1a-folder.md", Raw: []byte("A prompt")})
		if kept := got.named("prompt.kept"); len(kept) != 1 || !is(kept[0], "why", "unreadable") {
			t.Fatalf("kept: %+v", kept)
		}
	}},
	eventCase{event: "prompt.kept", variant: "not_removed", cause: func(t *testing.T, got *capturedEvents) {
		if os.Geteuid() == 0 {
			t.Skip("root removes a file from a locked folder")
		}
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-locked.md": "A prompt", "1b-gone.md": "Removed meanwhile"})
		must(t, os.Remove(filepath.Join(s.folder("inbox"), "1b-gone.md")))
		must(t, os.Chmod(s.folder("inbox"), 0500))
		t.Cleanup(func() { os.Chmod(s.folder("inbox"), 0750) })
		keep(t, s, prompt{Name: "1a-locked.md", Raw: []byte("A prompt")}, prompt{Name: "1b-gone.md", Raw: []byte("Removed meanwhile")})
		if kept := got.named("prompt.kept"); len(kept) != 1 || !is(kept[0], "why", "not_removed") {
			t.Fatalf("kept: %+v", kept)
		}
	}},
	eventCase{event: "schedule.triggered", variant: "nightly", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		prompts(t, s, map[string]string{"1a-night.md": "Night work"})
		e := idleEngine(t, s)
		e.mu.Lock()
		e.dispatchInbox(friday(s, "17:00:03"))
		e.mu.Unlock()
		triggered := got.named("schedule.triggered")
		if len(triggered) != 1 || !is(triggered[0], "kind", "nightly") || !is(triggered[0], "late_s", 3) || !isTime(triggered[0], "due_at", friday(s, "17:00:00")) || !lacks(triggered[0], "revision") || triggered[0].Run != "" {
			t.Fatalf("triggered: %+v", triggered)
		}
		if !recordsAfter(got, "schedule.triggered", "run.started") {
			t.Fatal("run.started did not follow")
		}
	}},
	eventCase{event: "schedule.state_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		prompts(t, s, map[string]string{"1a-night.md": "Night work"})
		marker := filepath.Join(s.folder("results"), ".last-schedule")
		must(t, os.MkdirAll(marker, 0750))
		write(t, filepath.Join(marker, "keep"), "a folder in place of the marker")
		e := idleEngine(t, s)
		for i := 0; i < 20; i++ {
			e.mu.Lock()
			e.dispatchInbox(friday(s, "17:00:00").Add(time.Duration(i) * 2 * time.Second))
			e.mu.Unlock()
		}
		if started := got.named("run.started"); len(started) != 1 {
			t.Fatalf("the night started %d times", len(started))
		}
		failed := got.named("schedule.state_failed")
		var reads []record
		for _, r := range failed {
			if !is(r, "file", marker) {
				t.Fatalf("failed: %+v", r)
			}
			if fieldText(r.Data["err"]) == fieldText(failed[0].Data["err"]) {
				reads = append(reads, r)
			}
		}
		if len(reads) < 19 {
			t.Fatalf("%d records of the marker that cannot be read: %+v", len(reads), failed)
		}
		wantFolds(t, reads)
	}},
	eventCase{event: "schedule.missed", cause: func(t *testing.T, got *capturedEvents) {
		s := nightlySettings(t)
		e := idleEngine(t, s)
		missed := func(last, now time.Time) []record {
			before := len(got.named("schedule.missed"))
			e.noteMissedNight(last, now)
			return got.named("schedule.missed")[before:]
		}
		found := missed(friday(s, "16:00:00"), friday(s, "18:00:00"))
		if len(found) != 1 || !isTime(found[0], "due_at", friday(s, "17:00:00")) || !isTime(found[0], "last_record_at", friday(s, "16:00:00")) || !strings.Contains(fieldText(found[0].Data["err"]), "17:00") {
			t.Fatalf("missed: %+v", found)
		}
		if found = missed(friday(s, "16:00:00").AddDate(0, 0, -21), friday(s, "18:00:00")); len(found) != 1 || !isTime(found[0], "due_at", friday(s, "17:00:00")) {
			t.Fatalf("several missed nights: %+v", found)
		}
		for name, times := range map[string][2]time.Time{
			"the first start ever":       {{}, friday(s, "18:00:00")},
			"a day without a run":        {friday(s, "18:00:00"), friday(s, "18:00:00").AddDate(0, 0, 1)},
			"at 17:00:30, it still runs": {friday(s, "16:00:00"), friday(s, "17:00:30")},
			"a later last record":        {friday(s, "17:30:00"), friday(s, "18:00:00")},
		} {
			if found = missed(times[0], times[1]); len(found) > 0 {
				t.Errorf("%s: %+v", name, found)
			}
		}
	}},
)
