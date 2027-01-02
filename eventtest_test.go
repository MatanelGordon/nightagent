package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Tools that the tests of every event share. The log is one value for the whole
// program, so no test that uses it may call t.Parallel.

// The journal stays quiet in tests. A test that reads it sets events.journal itself.
func init() { events.journal = io.Discard }

// capturedEvents are the records written while a test runs.
type capturedEvents struct {
	mu       sync.Mutex
	records  []record
	problems []string
}

// captureEvents gives back every record written until the end of the test, of
// every level and before folding. It fails the test if a record has a field that
// the registry does not know, lacks one that is not optional, or is a warn or an
// error without err.
func captureEvents(t testing.TB) *capturedEvents {
	t.Helper()
	c := &capturedEvents{}
	events.mu.Lock()
	previous := events.seen
	events.seen = func(r record) {
		c.add(r)
		if previous != nil {
			previous(r)
		}
	}
	events.mu.Unlock()
	t.Cleanup(func() {
		events.mu.Lock()
		events.seen = previous
		events.mu.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, problem := range c.problems {
			t.Errorf("%s", problem)
		}
	})
	return c
}

func (c *capturedEvents) add(r record) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, r)
	c.problems = append(c.problems, recordProblems(r)...)
}

// recordProblems are the ways in which a record differs from its entry in the registry.
func recordProblems(r record) []string {
	d := eventNamed(r.Event)
	if d == nil || d != r.def {
		return []string{fmt.Sprintf("%s is not in the registry", r.Event)}
	}
	var problems []string
	for name := range r.Data {
		if !d.has(name) {
			problems = append(problems, fmt.Sprintf("%s has the field %s, which the registry does not know", r.Event, name))
		}
	}
	for _, f := range d.Fields {
		if _, ok := r.Data[f.Name]; !ok && !f.Optional {
			problems = append(problems, fmt.Sprintf("%s lacks the field %s", r.Event, f.Name))
		}
	}
	if (r.Level == "warn" || r.Level == "error") && fieldText(r.Data["err"]) == "" {
		problems = append(problems, fmt.Sprintf("%s is a %s without err", r.Event, r.Level))
	}
	sort.Strings(problems)
	return problems
}

// all returns the records so far.
func (c *capturedEvents) all() []record {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]record(nil), c.records...)
}

// named returns the records of one event so far.
func (c *capturedEvents) named(event string) []record {
	var found []record
	for _, r := range c.all() {
		if r.Event == event {
			found = append(found, r)
		}
	}
	return found
}

// waitFor waits until a record of the event is written by another goroutine,
// and returns the first. ok is false if none came in time.
func (c *capturedEvents) waitFor(event string, timeout time.Duration) (first record, ok bool) {
	for deadline := time.Now().Add(timeout); ; time.Sleep(10 * time.Millisecond) {
		if found := c.named(event); len(found) > 0 {
			return found[0], true
		}
		if time.Now().After(deadline) {
			return record{}, false
		}
	}
}

// eventCase causes one variant of an event, as a row of section 3 of tests.md.
type eventCase struct {
	event, variant string
	cause          func(t *testing.T, got *capturedEvents)
}

var eventCases []eventCase

// addEventCases registers the cases of a test file, as
// var _ = addEventCases(eventCase{event: "step.failed", variant: "cutoff", cause: …}).
func addEventCases(cases ...eventCase) bool {
	eventCases = append(eventCases, cases...)
	return true
}

var eventTestAreas = map[string][]string{
	"system":    {"service", "server", "settings", "login", "request", "harness", "ui"},
	"runs":      {"run", "prompt", "history", "queue", "project"},
	"steps":     {"step"},
	"reports":   {"report", "model", "chat"},
	"schedules": {"schedule"},
	"sources":   {"source"},
	"logs":      {"log"},
	"mcp":       {"mcp", "hook"},
}

func eventTestArea(event string) string {
	prefix := event
	if dot := strings.IndexByte(prefix, '.'); dot >= 0 {
		prefix = prefix[:dot]
	}
	for area, prefixes := range eventTestAreas {
		if slices.Contains(prefixes, prefix) {
			return area
		}
	}
	return ""
}

// TestEveryEventCoverage keeps a registered case from falling outside the
// top-level groups below.
func TestEveryEventCoverage(t *testing.T) {
	for _, c := range eventCases {
		if eventTestArea(c.event) == "" {
			t.Errorf("the case %s/%s belongs to no TestEveryEvent group", c.event, c.variant)
		}
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "eventtest_test.go", nil, 0)
	must(t, err)
	top := map[string]bool{}
	for _, declaration := range file.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok && strings.HasPrefix(function.Name.Name, "TestEveryEvent") {
			top[function.Name.Name] = true
		}
	}
	for area := range eventTestAreas {
		name := "TestEveryEvent" + strings.ToUpper(area[:1]) + area[1:]
		if !top[name] {
			t.Errorf("the area %s has no top-level test %s", area, name)
		}
	}
}

// testEveryEvent runs one area of registered cases as the subtest
// event/variant, with a capture of its own, and fails it unless a record of its
// event was written.
func testEveryEvent(t *testing.T, area string) {
	var order []string
	byEvent := map[string][]eventCase{}
	for _, c := range eventCases {
		if eventTestArea(c.event) != area {
			continue
		}
		if byEvent[c.event] == nil {
			order = append(order, c.event)
		}
		byEvent[c.event] = append(byEvent[c.event], c)
	}
	for _, event := range order {
		t.Run(event, func(t *testing.T) {
			if eventNamed(event) == nil {
				t.Fatalf("%s is not in the registry", event)
			}
			for _, c := range byEvent[event] {
				variant := c.variant
				if variant == "" {
					variant = "default"
				}
				t.Run(variant, func(t *testing.T) {
					got := captureEvents(t)
					c.cause(t, got)
					if len(got.named(c.event)) == 0 {
						t.Errorf("the case wrote no %s", c.event)
					}
				})
			}
		})
	}
}

func TestEveryEventSystem(t *testing.T)    { testEveryEvent(t, "system") }
func TestEveryEventRuns(t *testing.T)      { testEveryEvent(t, "runs") }
func TestEveryEventSteps(t *testing.T)     { testEveryEvent(t, "steps") }
func TestEveryEventReports(t *testing.T)   { testEveryEvent(t, "reports") }
func TestEveryEventSchedules(t *testing.T) { testEveryEvent(t, "schedules") }
func TestEveryEventSources(t *testing.T)   { testEveryEvent(t, "sources") }
func TestEveryEventLogs(t *testing.T)      { testEveryEvent(t, "logs") }
func TestEveryEventMcp(t *testing.T)       { testEveryEvent(t, "mcp") }

// wantFolds fails the test unless the records belong to a folding event and
// have one foldKey, so that the log will write them as one record.
func wantFolds(t testing.TB, records []record) {
	t.Helper()
	if len(records) < 2 {
		t.Errorf("%d records, so nothing can fold", len(records))
		return
	}
	first := records[0]
	for _, r := range records {
		d := eventNamed(r.Event)
		if d == nil || !d.Folds {
			t.Errorf("%s does not fold", r.Event)
			return
		}
		if key, want := d.foldKey(where{r.Run, r.Step, r.Schedule}, r.Data), eventNamed(first.Event).foldKey(where{first.Run, first.Step, first.Schedule}, first.Data); key != want {
			t.Errorf("these records do not fold into one:\n%s\n%s", want, key)
		}
	}
}
