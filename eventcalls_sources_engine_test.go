package main

import (
	"testing"
	"time"
)

var _ = registerEventLines(
	"source.collected info source taken held duration_ms",
	"source.skipped warn source reason file? duration_ms",
)

func init() {
	newerThanNight["source.collected"] = true
	newerThanNight["source.skipped"] = true
}

var _ = addEventCases(
	eventCase{event: "source.collected", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := namedMemorySource("collected", time.Second)
		src.prompts["1a-run.md"] = []byte("Run")
		e := withSources(t, s, src)
		_, err := triggered(e, "manual")
		must(t, err)
	}},
	eventCase{event: "source.skipped", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["folders"]["schedule_by_name"] = false })
		src := namedMemorySource("skipped", time.Second)
		src.down = true
		e := withSources(t, s, src)
		if _, err := triggered(e, "manual"); err == nil {
			t.Fatal("down source started a run")
		}
	}},
)
