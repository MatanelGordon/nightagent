package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// The run.started of a run that History started: trigger rerun, and the steps
// it runs again in rerun_of, at most 20.
var _ = addEventCases(eventCase{event: "run.started", variant: "rerun", cause: func(t *testing.T, got *capturedEvents) {
	s := quietSettings(t, nil)
	e := idleEngine(t, s)
	var items []prompt
	var want []string
	for i := 1; i <= 25; i++ {
		name := fmt.Sprintf("%da-again.md", i)
		items = append(items, prompt{Name: name, Chain: "a", Order: i, Slug: "again", Raw: []byte("Again"), RerunOf: &rerunOf{Run: "2026-12-18_1700", Step: name, Edited: i == 1}})
		if i <= maxRerunNames {
			want = append(want, "2026-12-18_1700/"+name)
		}
	}
	e.mu.Lock()
	r, err := e.createRun(time.Now(), items, nil, nil, "rerun")
	e.mu.Unlock()
	must(t, err)
	started := runRecord(t, got, "run.started", r.ID)
	if !is(started, "trigger", "rerun") || !is(started, "steps", 25) || !is(started, "chains", 1) || strings.Join(textList(started.Data["rerun_of"]), " ") != strings.Join(want, " ") {
		t.Fatalf("started: %+v", started)
	}
	locked(e, r.ID, func(r *run) { r.Finished = time.Now() })
	prompts(t, s, map[string]string{"1a-new.md": "New"})
	plain, err := triggered(e, "manual")
	must(t, err)
	if again := runRecord(t, got, "run.started", plain.ID); !lacks(again, "rerun_of") {
		t.Errorf("a run of the inbox names prompts it runs again: %+v", again)
	}
}})
