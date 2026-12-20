package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Records of runs whose state or files cannot be read or saved (review round 1).

// lateSession is a harness that names its session after 0.8 s and answers a second later.
const lateSession = "#!/bin/sh\nsleep 0.8\necho '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"late-session\"}'\nsleep 1\necho '{\"type\":\"result\",\"subtype\":\"success\",\"session_id\":\"late-session\",\"result\":\"Done\"}'\n"

// folderInPlace puts a folder where run.json of the run is.
func folderInPlace(t *testing.T, e *engine, id string) {
	t.Helper()
	state := e.statePath(id)
	must(t, os.Remove(state))
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "keep"), "a folder in place of run.json")
}

// workersGone waits until the engine runs no attempt.
func workersGone(t *testing.T, e *engine) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		count := len(e.workers)
		e.mu.Unlock()
		if count == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("an attempt is still running")
}

// savedRun writes the run.json of a finished run, as an earlier process left it.
func savedRun(t *testing.T, s *settings, night run) {
	t.Helper()
	b, err := json.Marshal(night)
	must(t, err)
	state := filepath.Join(s.folder("results"), night.ID, ".state")
	must(t, os.MkdirAll(state, 0750))
	write(t, filepath.Join(state, "run.json"), string(b))
}

var _ = addEventCases(
	eventCase{event: "run.overview_failed", variant: "answer unreadable at start", cause: func(t *testing.T, got *capturedEvents) {
		if os.Geteuid() == 0 {
			t.Skip("root reads every file")
		}
		// Without its answer the start cannot know whether the step wrote a page,
		// so the overview lacks that link. An answer that does not exist is normal.
		s := quietSettings(t, nil)
		night := run{ID: "2026-12-18_1700", Steps: []*step{{Name: "1a-page.md", Status: "done", Attempts: 1}, {Name: "1b-none.md", Status: "failed", Attempts: 1}}}
		savedRun(t, s, night)
		answer := filepath.Join(s.folder("results"), night.ID, "1a-page.md")
		write(t, answer, "<!doctype html><html><body>A page</body></html>")
		must(t, os.Chmod(answer, 0))
		idleEngine(t, s)
		failed := got.named("run.overview_failed") // its file is the answer that cannot be read (events.md, section 10)
		if len(failed) != 1 || failed[0].Run != night.ID || failed[0].Step != "1a-page.md" || !is(failed[0], "file", answer) || !strings.Contains(fieldText(failed[0].Data["err"]), "permission denied") {
			t.Fatalf("overview failed: %+v", failed)
		}
	}},
	eventCase{event: "service.failed", variant: "unsafe step name", cause: func(t *testing.T, got *capturedEvents) {
		// A step name in run.json becomes a path, so it must be a safe name, as the API demands.
		s := quietSettings(t, nil)
		night := run{ID: "2026-12-18_1700", Steps: []*step{{Name: "../../outside.md", Status: "done", Attempts: 1}}}
		savedRun(t, s, night)
		if e, err := newEngine(s); err == nil {
			e.close()
			t.Fatal("a run with an unsafe step name was taken")
		} else if !strings.Contains(err.Error(), "../../outside.md") || !strings.Contains(err.Error(), night.ID) {
			t.Fatalf("the error does not name the step and the run: %v", err)
		}
		wantFailed(t, got, "start")
	}},
	eventCase{event: "run.state_failed", variant: "session not saved", cause: func(t *testing.T, got *capturedEvents) {
		// NightAgent does not stop when the session of a step cannot be saved, so
		// step.interrupted would be false. The step keeps its state until a restart.
		script := filepath.Join(t.TempDir(), "late-session")
		must(t, os.WriteFile(script, []byte(lateSession), 0700))
		s := quietSettings(t, func(c config) { c["harness"]["command"] = []string{script, "{prompt}"} })
		e, id := startNight(t, s, map[string]string{"1a-work.md": "Work"})
		finish(t, e, id, stepIn("1a-work.md", "running"))
		folderInPlace(t, e, id)
		if _, ok := got.waitFor("run.state_failed", 5*time.Second); !ok {
			t.Fatal("no run.state_failed")
		}
		workersGone(t, e)
		if names := strings.Join(stepRecords(got, "1a-work.md"), " "); names != "step.started" {
			t.Fatalf("step records: %s", names)
		}
		locked(e, id, func(r *run) {
			if p := r.getStep("1a-work.md"); p.Status != "running" || p.Attempts != 1 {
				t.Errorf("step: %s after %d attempts", p.Status, p.Attempts)
			}
		})
		if failed := got.named("run.state_failed"); !is(failed[0], "file", e.statePath(id)) || failed[0].Run != id {
			t.Fatalf("state failed: %+v", failed)
		}
	}},
	eventCase{event: "run.state_failed", variant: "before an attempt", cause: func(t *testing.T, got *capturedEvents) {
		// step.started says that an attempt began, so it follows only a saved state.
		s := quietSettings(t, nil)
		prompts(t, s, map[string]string{"1a-work.md": "Work"})
		e := idleEngine(t, s)
		r, err := triggered(e, "manual")
		must(t, err)
		folderInPlace(t, e, r.ID)
		e.mu.Lock()
		e.dispatch(time.Now())
		workers := len(e.workers)
		e.mu.Unlock()
		if len(got.named("run.state_failed")) == 0 {
			t.Fatal("no run.state_failed")
		}
		if names := stepRecords(got, "1a-work.md"); len(names) > 0 || workers > 0 {
			t.Fatalf("step records %v and %d attempts for a state that was not saved", names, workers)
		}
		locked(e, r.ID, func(r *run) {
			if p := r.getStep("1a-work.md"); p.Status != "queued" || p.Attempts != 0 || len(p.Events) != 1 || !p.Started.IsZero() || p.Harness != "" {
				t.Errorf("the step is not as it was: %+v", p)
			}
		})
	}},
)
