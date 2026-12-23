package main

import (
	"path/filepath"
	"testing"
	"time"
)

var _ = registerEventLines(
	"history.removed info runs files bytes keep_days",
	"history.remove_failed warn runs paths",
)

var _ = addEventCases(
	eventCase{event: "history.removed", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		writeHistorySince(t, s, "2020-01-01T00:00:00Z")
		r := sweepSeedRun(t, e, "event-removed", now.AddDate(0, 0, -2))
		e.removeOldPrompts(now)
		removed := got.named("history.removed")
		if len(removed) != 1 || !is(removed[0], "runs", 1) || !is(removed[0], "files", 1) || !is(removed[0], "bytes", len("Prompt for "+r.ID)) || !is(removed[0], "keep_days", 1) {
			t.Fatalf("removed: %+v", removed)
		}
	}},
	eventCase{event: "history.remove_failed", cause: func(t *testing.T, got *capturedEvents) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		s := sweepSettings(t, 1, "UTC")
		e := idleEngine(t, s)
		sweepSeedRun(t, e, "event-failed", now.AddDate(0, 0, -2))
		writeHistorySince(t, s, "broken")
		e.removeOldPrompts(now)
		failed := got.named("history.remove_failed")
		marker := filepath.Join(s.folder("results"), historySinceFile)
		if len(failed) != 1 || !is(failed[0], "runs", 0) || !is(failed[0], "paths", []string{marker}) || failed[0].Data["err"] == nil {
			t.Fatalf("failed: %+v", failed)
		}
	}},
)
