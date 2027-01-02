package main

import (
	"errors"
	"testing"
	"time"
)

var _ = registerEventLines(
	"source.collected info source taken held duration_ms",
	"source.skipped warn source reason file? duration_ms",
	"source.publish_failed warn folds source retry_at tries duration_ms",
	"source.publish_gave_up error folds source tries first_failed_at duration_ms",
	"source.published debug source files duration_ms",
)

func init() {
	newerThanNight["source.collected"] = true
	newerThanNight["source.skipped"] = true
	newerThanNight["source.publish_failed"] = true
	newerThanNight["source.publish_gave_up"] = true
	newerThanNight["source.published"] = true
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
	eventCase{event: "source.publish_failed", cause: func(t *testing.T, got *capturedEvents) {
		e, src, r, p := publishTestRun(t, "failed-publish")
		src.publishErr = errors.New("publish failed")
		dispatchPublishTest(e, time.Now())
		waitPublishState(t, e, r.ID, p.Name, "queued")
	}},
	eventCase{event: "source.publish_gave_up", cause: func(t *testing.T, got *capturedEvents) {
		e, src, r, p := publishTestRun(t, "gave-up-publish")
		src.publishErr = errors.New("publish failed")
		rowOfFailures(t, e, r, p, maxPublishTries-1, time.Now())
		failTry(e, p)
		waitPublishState(t, e, r.ID, p.Name, "failed")
	}},
	eventCase{event: "source.published", cause: func(t *testing.T, got *capturedEvents) {
		e, _, r, p := publishTestRun(t, "published")
		dispatchPublishTest(e, time.Now())
		waitPublishState(t, e, r.ID, p.Name, "done")
	}},
)
