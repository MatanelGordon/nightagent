package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var _ = registerEventLines(
	"step.folder_waiting warn dir limit_s source?",
	"step.folder_answered info waited_s source?",
)

// waitingStep is the step of a silentNight that hits a usage limit first.
const waitingStep = "1a-work.md"

// silentNight is a run whose step 1a-work.md goes on with its session after a
// usage limit, while its output folder does not answer.
type silentNight struct {
	s       *settings
	e       *engine
	id      string
	got     *capturedEvents
	session string
	answers func() // the folder answers from now on
}

// shortFolderWait sets how often and how long a step waits for its folder. It
// comes before the engine, so that no worker reads the values when they go back.
func shortFolderWait(t *testing.T, every, limit time.Duration) {
	t.Helper()
	wasEvery, wasLimit := folderWaitEvery, folderWaitLimit
	folderWaitEvery, folderWaitLimit = every, limit
	t.Cleanup(func() { folderWaitEvery, folderWaitLimit = wasEvery, wasLimit })
}

// startSilentNight has one lane, and gives the folder that much time to answer.
// more are further prompts.
func startSilentNight(t *testing.T, limit time.Duration, more map[string]string) *silentNight {
	t.Helper()
	return startSilentNightOf(t, limit, "[BUDGET:1] Work", more, "")
}

// startSilentNightOf is startSilentNight with the text of the first prompt, and
// the folder that stops answering: harness.output_dir when it is "".
func startSilentNightOf(t *testing.T, limit time.Duration, first string, more map[string]string, silent string) *silentNight {
	t.Helper()
	return startSilentNightWith(t, limit, first, more, silent, false)
}

// startSilentNightWith is startSilentNightOf, where own gives each step a folder
// of its own. The shared folder stops answering then, and that one with it.
func startSilentNightWith(t *testing.T, limit time.Duration, first string, more map[string]string, silent string, own bool) *silentNight {
	t.Helper()
	shortFolderWait(t, 20*time.Millisecond, limit)
	got := captureEvents(t)
	s := quietSettings(t, func(c config) {
		c["harness"]["output_dir"] = "out"
		c["harness"]["output_per_step"] = own
		c["budget"]["retry_minutes"] = 60.0
		c["chains"]["max_parallel_chains"] = 1
	})
	files := map[string]string{waitingStep: first}
	for name, body := range more {
		files[name] = body
	}
	e, id := startNight(t, s, files)
	limited := finish(t, e, id, stepIn(waitingStep, "waiting_for_budget"))
	n := &silentNight{s: s, e: e, id: id, got: got, session: limited.getStep(waitingStep).Session}
	if n.session == "" {
		t.Fatal("the step has no session to go on with")
	}
	if silent == "" {
		silent = outputDir(s)
	}
	n.answers = blockedFolderCheck(t, s, silent, 50*time.Millisecond)
	locked(e, id, func(r *run) { r.getStep(waitingStep).Next = time.Now() }) // the limit is over
	e.notify()
	return n
}

// waits is the night once its step waits for the folder.
func (n *silentNight) waits(t *testing.T) *silentNight {
	t.Helper()
	eventually(t, "the step waits for its folder", func() bool {
		return waitsOf(t, n.look(t, "/api/runs/"+n.id))[waitingStep] == "folder/running"
	})
	return n
}

func (n *silentNight) look(t *testing.T, path string) map[string]any {
	t.Helper()
	return queueWant(t, queueCall(t, n.e, http.MethodGet, path, ""), http.StatusOK, "")
}

// waitsOf are the steps of a run or of the queue that say what they wait for,
// each as "waits_for/status". night_look calls the status "state".
func waitsOf(t *testing.T, view any) map[string]string {
	t.Helper()
	waits := map[string]string{}
	for _, item := range view.(map[string]any)["steps"].([]any) {
		step := item.(map[string]any)
		name, _ := step["name"].(string)
		if name == "" {
			name = step["step"].(string)
		}
		if word, given := step["waits_for"]; given {
			status, api := step["status"]
			if !api {
				status = step["state"]
			}
			waits[name] = fieldText(word) + "/" + fieldText(status)
		}
	}
	return waits
}

// looked is an answer of night_look as the API would give it.
func looked(t *testing.T, view any, err error) map[string]any {
	t.Helper()
	must(t, err)
	b, err := json.Marshal(view)
	must(t, err)
	var value map[string]any
	must(t, json.Unmarshal(b, &value))
	return value
}

// records are the step records since the usage limit.
func (n *silentNight) records(t *testing.T, want string) {
	t.Helper()
	if names := strings.Join(stepRecords(n.got, waitingStep), " "); names != "step.started step.waiting "+want {
		t.Errorf("records\n got: %s\nwant: step.started step.waiting %s", names, want)
	}
}

// free fails the test while the step has a worker or still says that it waits.
func (n *silentNight) free(t *testing.T, r *run) {
	t.Helper()
	freeWorkers(t, n.e)
	n.e.mu.Lock()
	left := len(n.e.folderWaits)
	n.e.mu.Unlock()
	if waits := waitsOf(t, n.look(t, "/api/runs/"+r.ID)); left != 0 || len(waits) != 0 {
		t.Errorf("%d waits are left, and the run says %v", left, waits)
	}
}

// keeps fails the test unless the step has the session and the folder it had.
func (n *silentNight) keeps(t *testing.T, r *run) {
	t.Helper()
	if p := r.getStep(waitingStep); p.Session != n.session || p.OutputDir != outputDir(n.s) {
		t.Errorf("session %q and folder %q, want %q and %q", p.Session, p.OutputDir, n.session, outputDir(n.s))
	}
}

// A step whose session goes on waits for its folder in its lane, says so
// wherever the run is shown, and goes on with the same session.
func TestFolderWaitGoesOn(t *testing.T) {
	n := startSilentNight(t, time.Minute, map[string]string{"1b-other.md": "Other"}).waits(t)
	lookRun, err := n.e.lookRun(n.id)
	views := map[string]any{
		"GET /api/runs/{id}":  n.look(t, "/api/runs/"+n.id),
		"GET /api/status":     n.look(t, "/api/status")["runs"].([]any)[0],
		"GET /api/queue":      n.look(t, "/api/queue"),
		"night_look what=run": looked(t, lookRun, err),
	}
	for name, view := range views {
		if waits := waitsOf(t, view); len(waits) != 2 || waits[waitingStep] != "folder/running" || waits["1b-other.md"] != "lane/queued" {
			t.Errorf("%s: %v", name, waits)
		}
	}
	lookStep, err := n.e.lookStep(n.id, waitingStep)
	if view := looked(t, lookStep, err); view["waits_for"] != "folder" || view["state"] != "running" {
		t.Errorf("night_look what=step: %v", view)
	}
	saved, err := os.ReadFile(n.e.statePath(n.id))
	must(t, err)
	if strings.Contains(string(saved), "waits_for") || strings.Contains(string(saved), "folder_wait") {
		t.Errorf("run.json: %s", saved)
	}
	locked(n.e, n.id, func(r *run) {
		if p := r.getStep(waitingStep); p.Attempts != 2 || p.Events[len(p.Events)-1].Note != "Waiting for the output folder: it does not answer" {
			t.Errorf("%d attempts, and the notes %+v", p.Attempts, p.Events)
		}
	})
	n.answers()
	r := finish(t, n.e, n.id, ended)
	if p := r.getStep(waitingStep); p.Status != "done" || p.Attempts != 2 || r.getStep("1b-other.md").Status != "done" {
		t.Errorf("the step is %s after %d attempts, the other one %s", p.Status, p.Attempts, r.getStep("1b-other.md").Status)
	}
	n.keeps(t, &r)
	n.records(t, "step.started step.folder_waiting step.folder_answered step.done")
	n.free(t, &r)
	waiting, answered := oneAbout(t, n.got, "step.folder_waiting", waitingStep), oneAbout(t, n.got, "step.folder_answered", waitingStep)
	dir := outputDir(n.s)
	if want := "1a-work is waiting for the folder " + dir + ", which does not answer. It looks again every 20ms, for at most 1 minute"; waiting.Message != want {
		t.Errorf("message %q, want %q", waiting.Message, want)
	}
	if want := "1a-work goes on with its session, because the folder " + dir + " answers again"; answered.Message != want {
		t.Errorf("message %q, want %q", answered.Message, want)
	}
}

// The limit ends the wait: the step fails for good and keeps what a person
// needs. The other step gets the lane then, and as a new session it does not
// wait for the same silent folder.
func TestFolderWaitLimit(t *testing.T) {
	n := startSilentNight(t, 300*time.Millisecond, map[string]string{"1b-other.md": "Other"})
	r := finish(t, n.e, n.id, ended)
	p := r.getStep(waitingStep)
	if p.Status != "failed" || p.Attempts != 2 {
		t.Errorf("the step is %s after %d attempts", p.Status, p.Attempts)
	}
	other := r.getStep("1b-other.md")
	if note := other.Events[len(other.Events)-1].Note; other.Status != "failed" || other.Attempts != 1 || !strings.HasPrefix(note, "the prompt was not started, because its output folder (harness.output_dir) did not answer within ") {
		t.Errorf("the other step is %s after %d attempts: %s", other.Status, other.Attempts, note)
	}
	if other.Started.Before(p.Finished) {
		t.Errorf("the other step started at %s, before the wait ended at %s", other.Started, p.Finished)
	}
	n.keeps(t, &r)
	n.free(t, &r)
	n.records(t, "step.started step.folder_waiting step.failed")
	failed := oneAbout(t, n.got, "step.failed", waitingStep)
	want := "the session was not continued, because its output folder (harness.output_dir) did not answer for 300ms: check that the disk or the network share is there"
	if !is(failed, "cause", "attempt") || !is(failed, "phase", "prepare") || fieldText(failed.Data["err"]) != want || p.Events[len(p.Events)-1].Note != want {
		t.Errorf("failed: %+v, note %q", failed, p.Events[len(p.Events)-1].Note)
	}
}

// A look that begins during the wait and hangs is given up too, so the limit
// still comes. The look that hangs here is not known to be overdue, as when
// the folder answered in between: folderChecks refuses nobody at once then, and
// only the time limit of the look itself ends it.
func TestFolderWaitLookHangs(t *testing.T) {
	n := startSilentNight(t, time.Second, nil).waits(t)
	key := outputCheckKey(n.s, outputDir(n.s))
	folderChecks.mu.Lock()
	op := folderChecks.ops[key]
	if !op.late {
		t.Error("the look before the wait is not overdue")
	}
	op.late, op.stuck = false, make(chan struct{})
	folderChecks.mu.Unlock()
	r := finish(t, n.e, n.id, ended)
	if p := r.getStep(waitingStep); p.Status != "failed" || p.Attempts != 2 {
		t.Errorf("the step is %s after %d attempts", p.Status, p.Attempts)
	}
	if !waitForLook(n.s, overdue) {
		t.Error("no look of the wait gave up on the one that hangs")
	}
	n.free(t, &r)
	n.records(t, "step.started step.folder_waiting step.failed")
}

// A refusal is an answer, also when it comes during the wait.
func TestFolderWaitRefused(t *testing.T) {
	n := startSilentNight(t, time.Minute, nil).waits(t)
	linkOrSkip(t, folderPath(n.s, "inbox"), outputDir(n.s))
	n.answers()
	r := finish(t, n.e, n.id, ended)
	if p := r.getStep(waitingStep); p.Status != "failed" || p.Attempts != 2 || !strings.Contains(p.Events[len(p.Events)-1].Note, "the session was not continued, because its output folder is no longer allowed: ") {
		t.Errorf("the step is %s after %d attempts: %+v", p.Status, p.Attempts, p.Events)
	}
	n.keeps(t, &r)
	n.free(t, &r)
	n.records(t, "step.started step.folder_waiting step.failed")
}

func TestFolderWaitCanceled(t *testing.T) {
	n := startSilentNight(t, time.Minute, nil).waits(t)
	cancelStep(t, n.e, n.id, waitingStep)
	r := finish(t, n.e, n.id, ended)
	n.free(t, &r)
	n.answers()
	locked(n.e, n.id, func(r *run) {
		if p := r.getStep(waitingStep); p.Status != "canceled" {
			t.Errorf("the canceled step is %s", p.Status)
		}
	})
	n.records(t, "step.started step.folder_waiting step.canceled")
}

// The stop time ends the wait as it ends a wait for the next attempt, also in a
// paused run.
func TestFolderWaitStopTime(t *testing.T) {
	for name, paused := range map[string]bool{"at work": false, "paused": true} {
		t.Run(name, func(t *testing.T) {
			n := startSilentNight(t, time.Minute, nil).waits(t)
			locked(n.e, n.id, func(r *run) { r.Paused, r.Stop = paused, time.Now().Add(-time.Second) })
			r := finish(t, n.e, n.id, ended)
			p := r.getStep(waitingStep)
			if p.Status != "failed" || p.Events[len(p.Events)-1].Note != "Execution window closed before the next attempt" {
				t.Errorf("the step is %s: %+v", p.Status, p.Events)
			}
			failed := oneAbout(t, n.got, "step.failed", waitingStep)
			if !is(failed, "cause", "stop_time") || !lacks(failed, "phase") || !is(failed, "attempts", 2) || !is(failed, "answer_saved", false) {
				t.Errorf("failed: %+v", failed)
			}
			n.keeps(t, &r)
			n.free(t, &r)
		})
	}
}

// A paused run says what its step waits for, and the step does not go on
// before Resume, whatever the folder does.
func TestFolderWaitPaused(t *testing.T) {
	n := startSilentNight(t, 400*time.Millisecond, nil).waits(t)
	locked(n.e, n.id, func(r *run) { must(t, n.e.control(r, nil, "pause")) })
	time.Sleep(100 * time.Millisecond) // a look that had begun is over
	n.answers()
	time.Sleep(600 * time.Millisecond) // longer than the limit
	if waits := waitsOf(t, n.look(t, "/api/runs/"+n.id)); waits[waitingStep] != "folder/running" {
		t.Errorf("the paused run says %v", waits)
	}
	n.records(t, "step.started step.folder_waiting")
	locked(n.e, n.id, func(r *run) { must(t, n.e.control(r, nil, "resume")) })
	r := finish(t, n.e, n.id, ended)
	if p := r.getStep(waitingStep); p.Status != "done" {
		t.Errorf("the step is %s: %+v", p.Status, p.Events)
	}
	n.keeps(t, &r)
}

// A step that waited when NightAgent ended waits again after the start, with
// the session it had: after a stop, and after a process that was killed.
func TestFolderWaitRestart(t *testing.T) {
	for name, killed := range map[string]bool{"stopped": false, "killed": true} {
		t.Run(name, func(t *testing.T) {
			n := startSilentNight(t, time.Minute, nil).waits(t)
			state := n.e.statePath(n.id)
			running, err := os.ReadFile(state)
			must(t, err)
			n.e.close()
			if killed {
				must(t, os.WriteFile(state, running, 0o600)) // as it was on disk while the step waited
			} else {
				n.records(t, "step.started step.folder_waiting step.interrupted")
			}
			e, err := newEngine(n.s)
			must(t, err)
			t.Cleanup(e.close)
			locked(e, n.id, func(r *run) {
				if p := r.getStep(waitingStep); p.Status != "queued" {
					t.Errorf("after the start the step is %s", p.Status)
				}
				n.keeps(t, r)
			})
			n.e = e
			e.startLoop()
			n.waits(t)
			n.answers()
			r := finish(t, e, n.id, ended)
			if p := r.getStep(waitingStep); p.Status != "done" || p.Attempts != 3 {
				t.Errorf("the step is %s after %d attempts", p.Status, p.Attempts)
			}
			n.keeps(t, &r)
			n.records(t, "step.started step.folder_waiting step.interrupted step.started step.folder_waiting step.folder_answered step.done")
		})
	}
}

// blockRunState puts a folder in place of run.json, so that no save goes through.
func blockRunState(t *testing.T, e *engine, id string) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	state := e.statePath(id)
	must(t, os.Remove(state))
	must(t, os.MkdirAll(state, 0o750))
	write(t, filepath.Join(state, "keep"), "a folder in place of run.json")
}

// A run that cannot be saved starts nothing: neither the wait nor the harness
// after it.
func TestFolderWaitNotSaved(t *testing.T) {
	t.Run("when the wait begins", func(t *testing.T) {
		shortFolderWait(t, 20*time.Millisecond, time.Minute)
		got := captureEvents(t)
		r := resumableOutput(t, "Work", overrides{})
		blockedOutputCheck(t, r.s, 50*time.Millisecond)
		locked(r.e, r.j.run, func(run *run) { run.getStep(r.j.step).Status = "running" }) // as launch leaves it
		blockRunState(t, r.e, r.j.run)
		var cause error
		r.in.cancel = func(err error) { cause = err }
		o := inTime(t, func() outcome { return r.attempt(r.s) })
		if !errors.Is(o.err, errStateNotSaved) || !errors.Is(cause, errStateNotSaved) || o.started {
			t.Errorf("the attempt ended with %v, its cause is %v, started %t", o.err, cause, o.started)
		}
		if found := about(got, "step.folder_waiting", r.j.step); len(found) != 0 {
			t.Errorf("a record of what is not saved: %+v", found)
		}
	})
	t.Run("when the folder answers", func(t *testing.T) {
		n := startSilentNight(t, time.Minute, nil).waits(t)
		blockRunState(t, n.e, n.id)
		n.answers()
		if _, ok := n.got.waitFor("run.state_failed", 10*time.Second); !ok {
			t.Fatal("no run.state_failed")
		}
		freeWorkers(t, n.e)
		n.records(t, "step.started step.folder_waiting")
		locked(n.e, n.id, func(r *run) {
			if p := r.getStep(waitingStep); p.Status != "running" || p.Session != n.session {
				t.Errorf("the step is %s with session %q", p.Status, p.Session)
			}
		})
	})
}

// A step with a folder of its own waits for the folder that it lies in.
func TestFolderWaitOwn(t *testing.T) {
	n := startSilentNightWith(t, time.Minute, "[BUDGET:1] Work", nil, "", true).waits(t)
	own := ""
	locked(n.e, n.id, func(r *run) { own = r.getStep(waitingStep).OutputDir })
	n.answers()
	r := finish(t, n.e, n.id, ended)
	p := r.getStep(waitingStep)
	if p.Status != "done" || p.Attempts != 2 || p.Session != n.session || p.OutputDir != own || own != filepath.Join(outputDir(n.s), p.OutputID) || p.OutputID == "" {
		t.Errorf("the step is %s after %d attempts, session %q, folder %q, ID %q", p.Status, p.Attempts, p.Session, p.OutputDir, p.OutputID)
	}
	n.records(t, "step.started step.folder_waiting step.folder_answered step.done")
	if waiting := oneAbout(t, n.got, "step.folder_waiting", waitingStep); !is(waiting, "dir", own) {
		t.Errorf("the record %+v, want the folder %s", waiting, own)
	}
}
