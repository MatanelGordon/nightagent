package main

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestSourcesCollect(t *testing.T) {
	t.Run("one source does not stop another", func(t *testing.T) {
		got := captureEvents(t)
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		good := namedMemorySource("good", time.Second)
		good.prompts["1a-good.md"] = []byte("Good")
		down := namedMemorySource("down", time.Second)
		down.down = true
		slow := namedMemorySource("slow", 25*time.Millisecond)
		slow.slow = make(chan struct{})
		invalid := namedMemorySource("invalid", time.Second)
		invalid.prompts["1a-bad.md"] = []byte("---\nunknown: true\n---\nBad")
		e := withSources(t, s, good, down, slow, invalid)

		e.mu.Lock()
		r, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		must(t, err)
		if len(r.Steps) != 1 || r.Steps[0].Name != "good.1a-good.md" {
			t.Fatalf("run steps = %+v", r.Steps)
		}
		collected := got.named("source.collected")
		if len(collected) != 1 || !is(collected[0], "source", "good") || !is(collected[0], "taken", 1) {
			t.Fatalf("collected = %+v", collected)
		}
		skipped := map[string]string{}
		for _, record := range got.named("source.skipped") {
			skipped[fieldText(record.Data["source"])] = fieldText(record.Data["reason"])
		}
		want := map[string]string{"down": "unavailable", "slow": "timeout", "invalid": "invalid_prompt"}
		if fmt.Sprint(skipped) != fmt.Sprint(want) {
			t.Fatalf("skipped = %v, want %v", skipped, want)
		}
		for source, reason := range want {
			state := e.sourceStates[source].LastStart
			if state == nil || state.Skipped != reason {
				t.Fatalf("%s state = %+v", source, state)
			}
		}
	})

	t.Run("all invalid", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		invalid := namedMemorySource("invalid", time.Second)
		invalid.prompts["1a-bad.md"] = []byte("---\nunknown: true\n---\nBad")
		e := withSources(t, s, invalid)
		e.mu.Lock()
		_, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		var start *startError
		if !errors.As(err, &start) || start.Reason != "invalid_prompt" || start.File != "1a-bad.md" {
			t.Fatalf("invalid start = %#v", err)
		}
	})

	t.Run("too many", func(t *testing.T) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		many := namedMemorySource("many", time.Second)
		for n := 0; n <= maxSourcePrompts; n++ {
			many.prompts[fmt.Sprintf("%05da-many.md", n)] = []byte("Many")
		}
		e := withSources(t, s, many)
		e.mu.Lock()
		_, err := e.trigger("manual", time.Now())
		e.mu.Unlock()
		var start *startError
		if !errors.As(err, &start) || start.Reason != "error" || e.sourceStates["many"].LastStart.Skipped != "too_many" {
			t.Fatalf("large source start = %#v, state %+v", err, e.sourceStates["many"])
		}
	})
}

func namedMemorySource(id string, timeout time.Duration) *memorySource {
	return newMemorySource(sourceConfig{
		ID: id, Kind: "memory", Enabled: true,
		ScheduleByName: true, Snapshot: "move", Timeout: timeout,
	})
}
