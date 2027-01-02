package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// 2. Runs

// idleEngine is an engine whose loop does not run, so nothing is launched. It
// ends with the test.
func idleEngine(t *testing.T, s *settings) *engine {
	t.Helper()
	e, err := newEngine(s)
	must(t, err)
	t.Cleanup(e.close)
	return e
}

// runRecord returns the only record of the event about the run, or fails the test.
func runRecord(t *testing.T, got *capturedEvents, event, id string) record {
	t.Helper()
	var found []record
	for _, r := range got.named(event) {
		if r.Run == id {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d records of %s about %s: %+v", len(found), event, id, found)
	}
	return found[0]
}

// triggered starts the inbox of an engine by hand or by the schedule.
func triggered(e *engine, by string) (*run, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.trigger(by, time.Now())
}

var _ = addEventCases(
	eventCase{event: "run.started", variant: "manual", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One", "2a-two.md": "Two", "1b-other.md": "Other"})
		r, err := triggered(idleEngine(t, s), "manual")
		must(t, err)
		started := runRecord(t, got, "run.started", r.ID)
		if !is(started, "trigger", "manual") || !is(started, "steps", 3) || !is(started, "chains", 2) || !lacks(started, "stop_at", "cutoff_at") {
			t.Fatalf("started: %+v", started)
		}
	}},
	eventCase{event: "run.started", variant: "schedule", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) {
			c["schedule"]["stop_after"] = "07:30"
			c["budget"]["cutoff"] = "08:00"
		})
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		r, err := triggered(idleEngine(t, s), "schedule")
		must(t, err)
		started := runRecord(t, got, "run.started", r.ID)
		if !is(started, "trigger", "schedule") || !isTime(started, "stop_at", r.Stop) || !isTime(started, "cutoff_at", r.Cutoff) {
			t.Fatalf("started: %+v", started)
		}
	}},
	eventCase{event: "run.started", variant: "recurring", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		e.mu.Lock()
		r, err := e.createRun(time.Now(), []prompt{{Name: "prompt.md", Chain: "a", Order: 1, Raw: []byte("Report")}}, &origin{ScheduleID: "daily"}, nil, "recurring")
		e.mu.Unlock()
		must(t, err)
		started := runRecord(t, got, "run.started", r.ID)
		if !is(started, "trigger", "recurring") || started.Schedule != "daily" || !is(started, "steps", 1) {
			t.Fatalf("started: %+v", started)
		}
	}},
	eventCase{event: "run.nothing_to_start", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		_, empty := triggered(e, "manual")
		prompts(t, s, map[string]string{"notes.md": "Not a prompt"})
		_, ignored := triggered(e, "schedule")
		found := got.named("run.nothing_to_start")
		if empty == nil || ignored == nil || len(found) != 2 || !is(found[0], "trigger", "manual") || !is(found[1], "trigger", "schedule") || len(got.named("run.not_started")) > 0 {
			t.Fatalf("nothing to start: %+v", got.all())
		}
	}},
	eventCase{event: "run.not_started", variant: "run_active", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		_, err := triggered(e, "manual")
		must(t, err)
		prompts(t, s, map[string]string{"1a-one.md": "Again"})
		if _, err = triggered(e, "manual"); err == nil {
			t.Fatal("a second run started")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "run_active") || !is(refused[0], "trigger", "manual") || !lacks(refused[0], "file", "leftover") {
			t.Fatalf("not started: %+v", refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "invalid_prompt", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-open.md": "---\nmodel: x\nThe front matter never closes", "2a-fine.md": "Fine"})
		if _, err := triggered(idleEngine(t, s), "schedule"); err == nil {
			t.Fatal("a broken prompt started")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "invalid_prompt") || !is(refused[0], "file", "1a-open.md") || !is(refused[0], "trigger", "schedule") {
			t.Fatalf("not started: %+v", refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "error", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		must(t, os.RemoveAll(s.folder("archive")))
		write(t, s.folder("archive"), "a file in place of the archive")
		if _, err := triggered(e, "manual"); err == nil {
			t.Fatal("a run started without its archive")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "error") || !lacks(refused[0], "file") {
			t.Fatalf("not started: %+v", refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "leftover", cause: func(t *testing.T, got *capturedEvents) {
		if os.Geteuid() == 0 {
			t.Skip("root removes a locked folder")
		}
		s := quietSettings(t, nil)
		e := idleEngine(t, s)
		// A start that fails in a locked folder leaves nothing, so the leftover
		// comes from discardRun on a folder locked afterwards.
		kept := filepath.Join(s.folder("archive"), "2026-12-18_1700")
		must(t, os.MkdirAll(kept, 0750))
		write(t, filepath.Join(kept, "1a-one.md"), "One")
		must(t, os.Chmod(s.folder("archive"), 0500))
		t.Cleanup(func() { os.Chmod(s.folder("archive"), 0750) })
		e.mu.Lock()
		leftover := e.discardRun("2026-12-18_1700")
		e.noteStartError("manual", &startError{Reason: "error", Leftover: leftover, Err: errors.New("the share failed")})
		e.mu.Unlock()
		refused := got.named("run.not_started")
		if len(leftover) != 1 || leftover[0] != kept || len(refused) != 1 || !is(refused[0], "leftover", []string{kept}) {
			t.Fatalf("not started: %v, %+v", leftover, refused)
		}
	}},
	eventCase{event: "run.not_started", variant: "leftover of a start", cause: func(t *testing.T, got *capturedEvents) {
		if os.Geteuid() == 0 {
			t.Skip("root writes into a locked folder")
		}
		// The start fails at responses/<run>, before run.json, and its archived
		// prompts cannot be removed.
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		archive := s.folder("archive")
		real := removeFolder
		removeFolder = func(path string) error {
			if filepath.Dir(path) == archive {
				return errors.New("the archive is locked")
			}
			return real(path)
		}
		t.Cleanup(func() { removeFolder = real })
		must(t, os.Chmod(s.folder("responses"), 0500))
		t.Cleanup(func() { os.Chmod(s.folder("responses"), 0750) })
		if _, err := triggered(e, "manual"); err == nil {
			t.Fatal("a run started without its folder in responses")
		}
		refused := got.named("run.not_started")
		if len(refused) != 1 || !is(refused[0], "reason", "error") {
			t.Fatalf("not started: %+v", refused)
		}
		leftover := textList(refused[0].Data["leftover"])
		if len(leftover) != 1 || filepath.Dir(leftover[0]) != archive {
			t.Fatalf("leftover: %+v", refused[0].Data)
		}
		if _, err := os.Stat(filepath.Join(s.folder("results"), filepath.Base(leftover[0]))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the results folder of the failed start stayed: %v", err)
		}
	}},
	eventCase{event: "run.finished", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, func(c config) { c["chains"]["max_parallel_chains"] = 1 })
		e, id := startNight(t, s, map[string]string{
			"1a-done.md": "Done", "1b-fail.md": "---\nmax_retries: 0\n---\n[FAIL] Fail", "2b-skipped.md": "---\nrequires_success: true\n---\nSkipped",
			"1c-cancel.md": "[SLEEP:5s] Canceled", "1d-late.md": "Went on in the chain",
		})
		finish(t, e, id, stepIn("1c-cancel.md", "running"))
		locked(e, id, func(r *run) {
			must(t, e.control(r, r.getStep("1c-cancel.md"), "cancel"))
			r.Stop = time.Now().Add(-time.Second)
		})
		finish(t, e, id, ended)
		finished, started := runRecord(t, got, "run.finished", id), runRecord(t, got, "run.started", id)
		// The step that made no attempt goes on in the chain: only a recurring run ends it as not started.
		total := 0
		for _, key := range []string{"done", "failed", "skipped", "canceled", "moved"} {
			if !is(finished, key, 1) {
				t.Errorf("%s: %+v", key, finished)
			}
			total++
		}
		if !is(started, "steps", total) || !is(finished, "not_started", 0) || finished.Data["duration_s"] == nil {
			t.Fatalf("finished: %+v, started: %+v", finished, started)
		}
	}},
	eventCase{event: "run.paused", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		r, err := triggered(e, "manual")
		must(t, err)
		locked(e, r.ID, func(r *run) {
			must(t, e.control(r, nil, "pause"))
			must(t, e.control(r, nil, "pause"))
		})
		runRecord(t, got, "run.paused", r.ID)
	}},
	eventCase{event: "run.resumed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-one.md": "One"})
		e := idleEngine(t, s)
		r, err := triggered(e, "manual")
		must(t, err)
		locked(e, r.ID, func(r *run) {
			must(t, e.control(r, nil, "resume"))
			must(t, e.control(r, nil, "pause"))
			must(t, e.control(r, nil, "resume"))
		})
		runRecord(t, got, "run.resumed", r.ID)
	}},
	eventCase{event: "run.recovered", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-busy.md": "Busy", "1b-report.md": "Report"})
		first, err := newEngine(s)
		must(t, err)
		first.mu.Lock()
		busy, err := first.trigger("manual", time.Now())
		if err == nil {
			busy.getStep("1a-busy.md").Status = "running"
			p := busy.getStep("1b-report.md")
			p.Status, p.Report = "done", "generating"
			err = first.persist(busy)
		}
		first.mu.Unlock()
		must(t, err)
		prompts(t, s, map[string]string{"1a-old.md": "Old"})
		first.mu.Lock()
		old, err := first.createRun(time.Now().Add(-time.Hour), []prompt{{Name: "1a-old.md", Chain: "a", Order: 1, Raw: []byte("Old")}}, nil, nil, "manual")
		if err == nil {
			old.Steps[0].Status, old.Finished = "done", time.Now()
			err = first.persist(old)
		}
		first.mu.Unlock()
		must(t, err)
		first.close()
		idleEngine(t, s)
		recovered := runRecord(t, got, "run.recovered", busy.ID)
		if !is(recovered, "steps", []string{"1a-busy.md"}) || !is(recovered, "reports", []string{"1b-report.md"}) || len(got.named("run.recovered")) != 1 {
			t.Fatalf("recovered: %+v", got.named("run.recovered"))
		}
		for _, r := range got.all() {
			if strings.HasPrefix(r.Event, "step.") {
				t.Fatalf("a step record: %+v", r)
			}
		}
	}},
	eventCase{event: "run.state_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "[SLEEP:400ms] Work"})
		finish(t, e, id, stepIn("1a-work.md", "running"))
		state := e.statePath(id)
		must(t, os.Remove(state))
		must(t, os.MkdirAll(state, 0750))
		write(t, filepath.Join(state, "keep"), "a folder in place of run.json")
		if _, ok := got.waitFor("run.state_failed", 5*time.Second); !ok {
			t.Fatal("no record")
		}
		locked(e, id, func(r *run) {
			e.persist(r)
			e.persist(r)
		})
		failed := got.named("run.state_failed")
		if !is(failed[0], "file", state) || failed[0].Run != id {
			t.Fatalf("state failed: %+v", failed)
		}
		wantFolds(t, failed)
	}},
	eventCase{event: "run.overview_failed", cause: func(t *testing.T, got *capturedEvents) {
		s := quietSettings(t, nil)
		e, id := startNight(t, s, map[string]string{"1a-work.md": "[SLEEP:300ms] Work"})
		index := filepath.Join(s.folder("responses"), id, "index.html")
		must(t, os.Remove(index))
		must(t, os.MkdirAll(index, 0750))
		write(t, filepath.Join(index, "keep"), "a folder in place of the overview")
		if r := finish(t, e, id, ended); r.Steps[0].Status != "done" {
			t.Fatalf("the run did not go on: %+v", r.Steps[0])
		}
		failed := got.named("run.overview_failed")
		if len(failed) == 0 || !is(failed[0], "file", index) || failed[0].Run != id {
			t.Fatalf("overview failed: %+v", failed)
		}
		wantFolds(t, failed)
	}},
)
