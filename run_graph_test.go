package main

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func graphSteps() []*step {
	return []*step{
		{Name: "1a-left.md", Chain: "a", Status: "done", Events: []event{}},
		{Name: "1b-right.md", Chain: "b", Status: "done", Events: []event{}},
		{Name: "join.md", Chain: "a", After: []string{"1a-left.md", "1b-right.md"}, Status: "queued", Events: []event{}},
		{Name: "after.md", Chain: "a", After: []string{"join.md"}, Status: "queued", Events: []event{}},
	}
}

func TestRunGraphParents(t *testing.T) {
	old := &run{Steps: []*step{
		{Name: "1a.md", Chain: "a"}, {Name: "1b.md", Chain: "b"},
		{Name: "2a.md", Chain: "a"}, {Name: "2b.md", Chain: "b"},
	}}
	if got := runParents(old); !slices.Equal(got[0], nil) || !slices.Equal(got[1], nil) || !slices.Equal(got[2], []int{0}) || !slices.Equal(got[3], []int{1}) {
		t.Fatalf("old parents: %v", got)
	}
	graph := &run{Steps: graphSteps()}
	parents := runParents(graph)
	if !slices.Equal(parents[2], []int{0, 1}) || !slices.Equal(parents[3], []int{2}) {
		t.Fatalf("graph parents: %v", parents)
	}
	if got := runAncestors(graph, 3); !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("ancestors: %v", got)
	}
	if got := runDescendants(graph, 0); !slices.Equal(got, []int{2, 3}) {
		t.Fatalf("descendants: %v", got)
	}
}

func TestRunGraphOrder(t *testing.T) {
	items := []prompt{
		{Name: "after.md", Chain: "a", After: []string{"join.md"}},
		{Name: "right.md", Chain: "b"},
		{Name: "join.md", Chain: "a", After: []string{"left.md", "right.md"}},
		{Name: "left.md", Chain: "a"},
	}
	got, err := orderPrompts(items)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range got {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"right.md", "left.md", "join.md", "after.md"}) {
		t.Fatalf("order: %v", names)
	}
	if _, err = orderPrompts([]prompt{{Name: "a.md", After: []string{"missing.md"}}}); err == nil {
		t.Fatal("unknown parent was accepted")
	}
	if _, err = orderPrompts([]prompt{{Name: "a.md", After: []string{"b.md"}}, {Name: "b.md", After: []string{"a.md"}}}); err == nil {
		t.Fatal("cycle was accepted")
	}
}

func oldAdvanceStatuses(statuses []string, chains []string) ([]string, []string) {
	result, because := slices.Clone(statuses), make([]string, len(statuses))
	state := map[string]string{}
	blocker := map[string]string{}
	for i, status := range result {
		previous := state[chains[i]]
		if previous == "blocked" && (!terminal(status) || status == "not_started") {
			result[i], because[i] = "skipped", blocker[chains[i]]
		}
		switch result[i] {
		case "failed", "canceled", "skipped":
			state[chains[i]] = "blocked"
			if blocker[chains[i]] == "" {
				blocker[chains[i]] = fmt.Sprintf("%d.md", i)
			}
		case "not_started":
			if state[chains[i]] == "" {
				state[chains[i]] = "pending"
			}
		case "done":
		default:
			if state[chains[i]] == "" {
				state[chains[i]] = "pending"
			}
		}
	}
	return result, because
}

func TestRunGraphOldRuns(t *testing.T) {
	fixtures := []struct {
		name     string
		chains   []string
		statuses []string
	}{
		{"full night", []string{"a", "a", "b", "b", "c"}, []string{"done", "queued", "failed", "queued", "done"}},
		{"stop and retry", []string{"a", "a"}, []string{"done", "not_started"}},
		{"crash recovery", []string{"a", "a"}, []string{"queued", "queued"}},
	}
	random := rand.New(rand.NewSource(44017))
	states := []string{"queued", "done", "failed", "canceled", "skipped", "not_started"}
	for trial := 0; trial < 200; trial++ {
		var chains, statuses []string
		for lane := 0; lane < 1+random.Intn(4); lane++ {
			for step := 0; step < 1+random.Intn(5); step++ {
				chains = append(chains, string(rune('a'+lane)))
				statuses = append(statuses, states[random.Intn(len(states))])
			}
		}
		fixtures = append(fixtures, struct {
			name     string
			chains   []string
			statuses []string
		}{fmt.Sprintf("seeded %03d", trial), chains, statuses})
	}
	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			s := quietSettings(t, func(c config) { c["report"]["url"] = "" })
			e := idleEngine(t, s)
			r := &run{ID: "old", Started: time.Now()}
			must(t, os.MkdirAll(filepath.Dir(e.statePath(r.ID)), 0750))
			for i, status := range fixture.statuses {
				r.Steps = append(r.Steps, &step{Name: fmt.Sprintf("%d.md", i), Chain: fixture.chains[i], Status: status, Events: []event{}})
			}
			want, _ := oldAdvanceStatuses(fixture.statuses, fixture.chains)
			e.advance(r, false, time.Now())
			for i, p := range r.Steps {
				if p.Status != want[i] {
					t.Fatalf("step %d: got %s, want %s", i, p.Status, want[i])
				}
			}
		})
	}
}

func persistedGraphRun(t *testing.T, e *engine, s *settings) *run {
	t.Helper()
	items := []prompt{
		{Name: "1a-left.md", Chain: "a", Raw: []byte("Left")},
		{Name: "1b-right.md", Chain: "b", Raw: []byte("Right")},
		{Name: "join.md", Chain: "a", After: []string{"1a-left.md", "1b-right.md"}, Raw: []byte("Join"), RequiresSuccess: true},
		{Name: "after.md", Chain: "a", After: []string{"join.md"}, Raw: []byte("After")},
	}
	r, err := e.createRun(time.Now(), items, nil, nil, "manual")
	must(t, err)
	return r
}

func TestRunGraphJoinWaits(t *testing.T) {
	s := quietSettings(t, func(c config) { c["report"]["url"] = "" })
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	r.Steps[0].Status = "done"
	r.Steps[1].Status = "queued"
	e.advance(r, false, time.Now())
	if r.Steps[2].Status != "queued" || r.Steps[3].Status != "queued" {
		t.Fatalf("join moved before both parents: %+v", r.Steps)
	}
	r.Steps[1].Status = "done"
	e.advance(r, false, time.Now())
	if r.Steps[2].Status != "queued" {
		t.Fatalf("owner=false launched join: %s", r.Steps[2].Status)
	}
}

func TestRunGraphJoinSkips(t *testing.T) {
	s := quietSettings(t, func(c config) { c["report"]["url"] = "" })
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	r.Steps[0].Status = "failed"
	r.Steps[1].Status = "done"
	got := captureEvents(t)
	e.advance(r, false, time.Now())
	if r.Steps[2].Status != "skipped" || r.Steps[3].Status != "skipped" {
		t.Fatalf("descendants were not skipped: %s, %s", r.Steps[2].Status, r.Steps[3].Status)
	}
	for _, record := range got.named("step.skipped") {
		if record.Step == "join.md" && !is(record, "because", "1a-left.md") {
			t.Fatalf("join blocker: %+v", record)
		}
	}

	r = persistedGraphRun(t, e, s)
	r.Origin = &origin{ScheduleID: "weekly"} // a recurring run: its steps do not go on in the chain
	r.Stop = time.Now().Add(-time.Second)
	r.Steps[0].Status = "not_started"
	r.Steps[1].Status = "done"
	e.advance(r, false, time.Now())
	if r.Steps[2].Status != "not_started" {
		t.Fatalf("join after stopped parent: %s", r.Steps[2].Status)
	}
}

func TestRunGraphSlots(t *testing.T) {
	s := quietSettings(t, func(c config) {
		c["report"]["url"] = ""
		c["chains"]["max_parallel_chains"] = 1
	})
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	r.Steps[0].Status = "running"
	r.Steps[1].Status = "queued"
	e.workers[job{r.ID, r.Steps[0].Name}] = func() {}
	e.advance(r, true, time.Now())
	if r.Steps[1].Status != "queued" || r.Steps[2].Status != "queued" {
		t.Fatalf("one slot launched another lane or join: %s, %s", r.Steps[1].Status, r.Steps[2].Status)
	}
	delete(e.workers, job{r.ID, r.Steps[0].Name})
	r.Steps[0].Status = "done"
	e.advance(r, true, time.Now())
	if r.Steps[1].Status != "running" || r.Steps[2].Status != "queued" {
		t.Fatalf("second parent did not get the slot first: %s, %s", r.Steps[1].Status, r.Steps[2].Status)
	}
}

func TestRunGraphControl(t *testing.T) {
	s := quietSettings(t, func(c config) { c["report"]["url"] = "" })
	e := idleEngine(t, s)
	r := persistedGraphRun(t, e, s)
	r.Finished = time.Now()
	r.Steps[0].Status = "failed"
	r.Steps[1].Status = "done"
	r.Steps[2].Status = "skipped"
	r.Steps[3].Status = "skipped"
	if err := e.persist(r); err != nil {
		t.Fatal(err)
	}
	if err := e.control(r, r.Steps[0], "retry"); err != nil {
		t.Fatal(err)
	}
	if got := []string{r.Steps[0].Status, r.Steps[1].Status, r.Steps[2].Status, r.Steps[3].Status}; !slices.Equal(got, []string{"queued", "done", "queued", "queued"}) {
		t.Fatalf("retry states: %v", got)
	}

	r.Steps[0].Status = "failed"
	r.Steps[2].Status = "running"
	if err := e.control(r, r.Steps[0], "retry"); err == nil || !strings.Contains(err.Error(), "steps after") {
		t.Fatalf("running descendant gave %v", err)
	}
}
