package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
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
