package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSourcesByName(t *testing.T) {
	s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = true })
	scheduleFile(t, s, "1a-default.md", "Default")
	team := newMemorySource(sourceConfig{
		ID: "team", Kind: "memory", Enabled: true, Priority: 1,
		ScheduleByName: true, Snapshot: "move", Timeout: time.Second,
	})
	lab := newMemorySource(sourceConfig{
		ID: "lab", Kind: "memory", Enabled: true, Priority: 100,
		ScheduleByName: true, Snapshot: "move", Timeout: time.Second,
	})
	off := newMemorySource(sourceConfig{
		ID: "off", Kind: "memory", Enabled: true,
		ScheduleByName: false, Snapshot: "move", Timeout: time.Second,
	})
	team.prompts["1b-team.md"] = []byte("Team")
	team.prompts["2b-held.md"] = []byte("Held")
	for n := 1; n <= 105; n++ {
		team.prompts[fmt.Sprintf("%03dc-bulk.md", n)] = []byte(fmt.Sprintf("Bulk %d", n))
	}
	lab.prompts["1a-team.md"] = []byte("Same file name, another source")
	off.prompts["1a-off.md"] = []byte("Not collected")
	e := withSources(t, s, team, lab, off)
	queued := queuedPrompt(1, "team.1b-team.md", "a", "upload", "", "Queued")
	held := queuedPrompt(2, "held-copy.md", "b", "source", "2b-held.md", "Held")
	held.entry.Source = "team"
	withQueue(t, e, queued, held)

	e.mu.Lock()
	r, err := e.trigger("manual", time.Now())
	e.mu.Unlock()
	must(t, err)
	if len(r.Steps) != 110 {
		t.Fatalf("run has %d steps, want 110", len(r.Steps))
	}
	wantPrefix := []string{"team.1b-team.md", "held-copy.md", "1a-default.md", "team.1b-team-2.md", "team.001c-bulk.md"}
	for i, want := range wantPrefix {
		if r.Steps[i].Name != want {
			t.Fatalf("step %d = %q, want %q", i, r.Steps[i].Name, want)
		}
	}
	last := r.Steps[len(r.Steps)-1]
	if last.Name != "lab.1a-team.md" || last.Source != "lab" || last.File != "1a-team.md" {
		t.Fatalf("last step = %+v", last)
	}
	teamStep := r.getStep("team.1b-team-2.md")
	if teamStep == nil || teamStep.Source != "team" || teamStep.File != "1b-team.md" {
		t.Fatalf("team step = %+v", teamStep)
	}
	if r.getStep("team.2b-held.md") != nil || r.getStep("off.1a-off.md") != nil {
		t.Fatalf("held or disabled prompt ran: %+v", r.Steps)
	}
	team.mu.Lock()
	teamLeft := len(team.prompts)
	team.mu.Unlock()
	off.mu.Lock()
	offLeft := len(off.prompts)
	off.mu.Unlock()
	if teamLeft != 0 || offLeft != 1 {
		t.Fatalf("prompts left: team %d, off %d", teamLeft, offLeft)
	}

	long := newMemorySource(sourceConfig{
		ID: "long", Kind: "memory", Enabled: true,
		ScheduleByName: true, Snapshot: "move", Timeout: time.Second,
	})
	longName := "1a-" + strings.Repeat("x", 194) + ".md"
	long.prompts[longName] = []byte("Too long after prefixing")
	longEngine := withSources(t, quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false }), long)
	longEngine.mu.Lock()
	_, err = longEngine.trigger("manual", time.Now())
	longEngine.mu.Unlock()
	var start *startError
	if !errors.As(err, &start) || start.Reason != "invalid_prompt" || start.File != longName {
		t.Fatalf("long prefixed name = %#v", err)
	}

	t.Run("held step keeps its whole chain waiting", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := namedMemorySource("held", time.Second)
		src.prompts["1a-first.md"] = []byte("First")
		src.prompts["2a-held.md"] = []byte("Held")
		src.prompts["1b-other.md"] = []byte("Other")
		src.held["2a-held.md"] = true
		e := withSources(t, s, src)

		e.mu.Lock()
		r, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		must(t, err)
		if len(r.Steps) != 1 || r.Steps[0].Name != "held.1b-other.md" {
			t.Fatalf("held chain split across starts: %+v", r.Steps)
		}
	})
}
