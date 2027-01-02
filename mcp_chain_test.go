package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// An added prompt starts by itself, so the plan that a person confirms says so.
func TestPlanSaysWhenAnAddedPromptStarts(t *testing.T) {
	everyDay := []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	soon := time.Now().UTC().Add(2 * time.Hour).Format("15:04")
	later := time.Now().UTC().Add(3 * time.Hour).Format("15:04")
	for name, test := range map[string]struct {
		start, stop string
		days        []string
		key, want   string
	}{
		"open":       {"00:00", "", everyDay, "would", "starts by itself right away"},
		"closed":     {soon, later, everyDay, "would", "starts by itself when the working hours open"},
		"no weekday": {"00:00", "", []string{}, "warnings", "no weekday is chosen"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, write := mcpTestEngine(t, func(c config) {
				c["schedule"]["days"], c["schedule"]["start"], c["schedule"]["stop_after"], c["schedule"]["timezone"] = test.days, test.start, test.stop, "UTC"
			})
			plan := planned(t, e, write, map[string]any{"action": "add", "name": "a.md", "content": "text"})
			if !strings.Contains(fmt.Sprint(plan[test.key]), test.want) {
				t.Errorf("plan: %v", plan)
			}
		})
	}
}

// A start leaves a prompt in the chain that waits for a step that will not be
// done. The plan names it, and what can start must be the same at the confirm.
func TestPlanStartNamesWhatStays(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	for _, name := range []string{"a.md", "b.md"} {
		confirmed(t, e, write, planned(t, e, write, map[string]any{"action": "add", "name": name, "content": "text " + name}))
	}
	link := func(refs ...stepRef) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.queue.Entries[0].AfterSteps = refs
	}
	both := planned(t, e, write, map[string]any{"action": "start"})
	link(stepRef{Run: "gone", Step: "x.md"})
	notConfirmed(t, e, write, both, "plan_changed")
	one := planned(t, e, write, map[string]any{"action": "start"})
	if would := fmt.Sprint(one["would"]); !strings.Contains(would, "with 1 prompt.") || strings.Contains(would, "a.md") || !strings.Contains(fmt.Sprint(one["warnings"]), "a.md") {
		t.Errorf("plan: %v", one)
	}
	if done := confirmed(t, e, write, one); len(done["steps"].([]any)) != 1 || queueNames(e) != "a.md" {
		t.Errorf("done: %v, chain %q", done, queueNames(e))
	}
}
