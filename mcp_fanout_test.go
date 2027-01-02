package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPlanAddsBeside: the plan names the prompts that the new one runs beside.
func TestPlanAddsBeside(t *testing.T) {
	e, _, write := mcpTestEngine(t, nil)
	add := func(name string, after ...string) string {
		args := map[string]any{"action": "add", "name": name, "content": "text " + name}
		if len(after) > 0 {
			args["after"] = after
		}
		plan := planned(t, e, write, args)
		confirmed(t, e, write, plan)
		return fmt.Sprint(plan["would"])
	}
	add("root.md")
	if would := add("tests.md", "1a"); strings.Contains(would, "beside") {
		t.Errorf("the first one behind it: %s", would)
	}
	if would := add("docs.md", "1a"); !strings.Contains(would, `after 1a. It runs beside "2a tests.md", when a lane is free.`) {
		t.Errorf("the second one: %s", would)
	}
	if would := add("more.md", "1a"); !strings.Contains(would, `It runs beside "2a tests.md" and "2b docs.md", when a lane is free.`) {
		t.Errorf("the third one: %s", would)
	}
	if would := add("join.md", "1a", "2a"); !strings.Contains(would, `beside "2b docs.md" and "2c more.md"`) || strings.Contains(would, `"2a tests.md"`) {
		t.Errorf("behind a step and its follower: %s", would)
	}
}

// TestLookWaitsForLane: night_look says that a step waits only for a lane.
func TestLookWaitsForLane(t *testing.T) {
	e, read, _ := mcpTestEngine(t, func(c config) { c["chains"]["max_parallel_chains"] = 1 })
	e.mu.Lock()
	r, err := e.createRun(time.Now(), []prompt{{Name: "a.md", Chain: "a", Raw: []byte("A")}, {Name: "b.md", Chain: "b", Raw: []byte("B")}}, nil, nil, "manual")
	must(t, err)
	r.Steps[0].Status = "running"
	e.workers[job{r.ID, "a.md"}] = func() {}
	e.mu.Unlock()
	for _, args := range []map[string]any{{"what": "run", "run": r.ID}, {"what": "step", "run": r.ID, "step": "b.md"}} {
		if text, failed := callTool(t, e, read, "night_look", args); failed || strings.Count(text, `"waits_for":"lane"`) != 1 {
			t.Errorf("night_look %v: %s", args, text)
		}
	}
}

// TestLookWaitsForProject: night_look says which step has the folder of the
// project that a step waits for.
func TestLookWaitsForProject(t *testing.T) {
	e, read, _ := mcpTestEngine(t, func(c config) { c["chains"]["max_parallel_chains"] = 3 })
	e.mu.Lock()
	e.projects.Projects = []project{newProject("shop", "Web shop", "/srv/shop", time.Now())}
	r := projectRun(t, e, "a@shop a", "b@shop b")
	r.Steps[0].Status = "running"
	e.workers[job{r.ID, "a.md"}] = func() {}
	e.mu.Unlock()
	want := `"behind":{"label":"1a","project":"Web shop","run":"` + r.ID + `","step":"a.md"}`
	for _, args := range []map[string]any{{"what": "run", "run": r.ID}, {"what": "step", "run": r.ID, "step": "b.md"}} {
		if text, failed := callTool(t, e, read, "night_look", args); failed || strings.Count(text, want) != 1 || strings.Count(text, `"waits_for":"project"`) != 1 {
			t.Errorf("night_look %v: %s", args, text)
		}
	}
}
