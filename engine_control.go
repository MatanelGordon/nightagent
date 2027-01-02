package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (e *engine) getRun(id string) *run {
	for _, r := range e.runs {
		if r.ID == id {
			return r
		}
	}
	return nil
}
func (r *run) getStep(name string) *step {
	for _, p := range r.Steps {
		if p.Name == name {
			return p
		}
	}
	return nil
}
func (e *engine) queueReport(p *step) {
	if !p.Options.SkipReport {
		p.Report = "queued"
		p.ReportNext = time.Time{}
	}
	e.queuePublish(p)
}

func (e *engine) copyNow(runID, stepName string, now time.Time) (*publishState, error) {
	r := e.getRun(runID)
	if r == nil {
		return nil, newScheduleError(404, "not_found", "This run does not exist.")
	}
	p := r.getStep(stepName)
	if p == nil {
		return nil, newScheduleError(404, "not_found", "This step does not exist.")
	}
	src, exists := e.currentSources().byID[p.Source]
	if !exists {
		return nil, newScheduleError(409, "source_gone", "This source is no longer configured.")
	}
	if !src.Config().Enabled {
		return nil, newScheduleError(409, "source_off", "Switch this source on before copying its outputs.")
	}
	if p.Publish != nil && p.Publish.State == "publishing" {
		return nil, newScheduleError(409, "copy_running", "This copy is already running.")
	}
	if p.Publish == nil || (p.Publish.State != "queued" && p.Publish.State != "failed") {
		return nil, newScheduleError(409, "copy_not_pending", "This step has no copy waiting to run.")
	}
	previous := *p.Publish
	p.Publish.skipOverdue(now) // before Next is replaced: the overdue time is not time of trying
	p.Publish.Next = now
	if previous.State == "failed" {
		// NightAgent gave up: the person asks for a new row of tries. The last error stays until the next end.
		p.Publish.State, p.Publish.Tries, p.Publish.First = "queued", 0, time.Time{}
	}
	if err := e.persist(r); err != nil {
		*p.Publish = previous
		return nil, err
	}
	e.notify()
	copy := *p.Publish
	return &copy, nil
}

// resetStep makes a step ready to run again. Its folder of its own stays pinned,
// by OutputID and Told, so that a Retry finds the files of before.
func resetStep(p *step, now time.Time) {
	p.Session = ""
	p.Harness = ""
	p.OutputDir = ""
	p.OutputFiles = nil
	p.Attempts = 0
	p.Waits = 0
	p.Failures = 0
	p.Next = time.Time{}
	p.Started = time.Time{}
	p.Branch = ""
	p.Commits = ""
	p.StartCommit = ""
	p.Diff = ""
	p.Report = ""
	p.ReportNext = time.Time{}
	p.Page = false
	p.Publish = nil // its answer is gone, so there is nothing to copy until the next one
}

// control does what the operator asked for a run or a step. A change is saved
// before its record is written; a save that failed is the answer's error.
func (e *engine) control(r *run, p *step, action string) error {
	now := time.Now()
	var saveErr error
	saved := false
	save := func() error {
		saved, saveErr = true, e.persist(r)
		return saveErr
	}
	var after func() // the record of a change without a transition, once it is saved
	switch action {
	case "pause", "resume":
		if !r.Finished.IsZero() {
			return errors.New("run has finished")
		}
		if paused := action == "pause"; paused != r.Paused {
			r.Paused = paused
			after = func() { noteSwitch(r, paused) }
		}
	case "cancel":
		if p == nil || terminal(p.Status) {
			return errors.New("step is already finished")
		}
		if cancel := e.workers[job{r.ID, p.Name}]; cancel != nil {
			cancel()
		}
		if !transition(r, p, change{event: stepCanceled, state: "canceled", note: "Canceled by operator", message: stepTitle(p) + " was canceled by the operator", fields: fields{"was": p.Status}, save: save}, now) {
			return saveErr
		}
	case "retry", "rerun":
		affected, err := e.requeues(r, p, action)
		if err != nil {
			return err
		}
		r.Finished = time.Time{}
		r.Stop = time.Time{}
		r.Cutoff = time.Time{}
		r.Paused = false
		for _, q := range affected {
			requeued := fields{"action": action}
			if leftover := e.removeResults(r.ID, q.Name); len(leftover) > 0 {
				requeued["leftover"] = leftover
			}
			resetStep(q, now)
			if !transition(r, q, change{event: stepRequeued, state: "queued", note: "Requeued by operator", message: fmt.Sprintf("%s is queued again for a %s", stepTitle(q), action), fields: requeued, save: save}, now) {
				return saveErr
			}
		}
	case "report":
		if p == nil || !terminal(p.Status) || p.Attempts == 0 || e.reports[job{r.ID, p.Name}] {
			return errors.New("report is unavailable or already generating")
		}
		p.Report = "queued"
		p.ReportNext = time.Time{}
		after = func() {
			events.emit(reportRequeued, where{Run: r.ID, Step: p.Name}, "The operator asked for a new report of "+stepTitle(p), nil)
		}
	default:
		return errors.New("unknown action")
	}
	if !saved {
		if err := e.persist(r); err != nil {
			return err
		}
	}
	if after != nil {
		after()
	}
	e.updateIndex(r)
	e.notify()
	return nil
}

// requeues are the steps that a retry or a rerun of p queues again, or why it
// is refused now. It changes nothing, so it also says whether Retry can be
// offered (canRetry).
func (e *engine) requeues(r *run, p *step, action string) ([]*step, error) {
	if p == nil || !terminal(p.Status) {
		return nil, errors.New("select a finished step")
	}
	if p.Status == "moved" {
		return nil, errors.New("this step went on in the chain, where it runs by itself")
	}
	if r.Archive != nil {
		return nil, fmt.Errorf("the prompts of run %s were removed %d days after it ended (history.keep_days), so it cannot run again", r.ID, r.Archive.KeepDays)
	}
	for _, other := range e.runs {
		if other != r && other.Finished.IsZero() {
			return nil, errors.New("another run is active")
		}
	}
	at := 0
	for i, q := range r.Steps {
		if q == p {
			at = i
			break
		}
	}
	verdicts, earlier := e.verdictsOf(r)
	if held := earlier[at]; held != nil {
		return nil, errors.New(held.holds(", so this step does not start"))
	}
	if verdicts[at] != verdictRun {
		return nil, errors.New("requeue the first unfinished step before it")
	}
	descendants := runDescendants(r, at)
	for _, i := range descendants {
		if !terminal(r.Steps[i].Status) {
			return nil, errors.New("wait for the steps after it to finish")
		}
	}
	// A done or failed step that cannot run again after this Rerun (heldSteps)
	// stays as it is, with its answer, its error and its report: finished work
	// is not thrown away for a step that cannot run.
	held := make([]bool, len(r.Steps))
	if action == "rerun" {
		held = e.heldSteps(r, at)
	}
	affected := []*step{p}
	for _, i := range descendants {
		q := r.Steps[i]
		keeps := action == "rerun" && (q.Status == "done" || q.Status == "failed") && held[i]
		if q.Status != "moved" && !keeps && (action == "rerun" || q.Status == "skipped" || q.Status == "not_started") {
			affected = append(affected, q)
		}
	}
	for _, q := range affected {
		j := job{r.ID, q.Name}
		if e.workers[j] != nil || e.reports[j] {
			return nil, errors.New("wait for the step worker or report to finish")
		}
		if err := e.archivedCopy(r, q); err != nil {
			return nil, err
		}
	}
	return affected, nil
}

// archivedCopy refuses a step whose prompt copy is not a file in the archive
// that opens, because every attempt reads it, before anything of the step is
// removed.
func (e *engine) archivedCopy(r *run, p *step) error {
	path, err := regularFile(e.s.folder("archive"), r.ID, p.Name)
	if err == nil {
		var f *os.File
		if f, err = os.Open(path); err == nil {
			f.Close()
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the copy of %s is missing from the archive, so it cannot run again", p.Name)
	}
	if errors.Is(err, errRefused) {
		return fmt.Errorf("the copy of %s in the archive is not a file, so it cannot run again", p.Name)
	}
	if err != nil {
		return fmt.Errorf("the copy of %s cannot be read, so it cannot run again: %w", p.Name, err)
	}
	return nil
}

// removeResults removes the answer, the patch and the report of a step that
// runs again, and returns the files that stayed. One that was never there is normal.
func (e *engine) removeResults(id, name string) []string {
	var leftover []string
	for _, path := range []string{
		filepath.Join(e.s.folder("results"), id, outputName(name, ".md")),
		filepath.Join(e.s.folder("results"), id, outputName(name, ".diff")),
		filepath.Join(e.s.folder("responses"), id, outputName(name, ".html")),
	} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			leftover = append(leftover, path)
		}
	}
	return leftover
}

// noteSwitch writes that the operator paused or resumed a run.
func noteSwitch(r *run, paused bool) {
	if paused {
		events.emit(runPaused, where{Run: r.ID}, "The operator paused run "+r.ID, nil)
		return
	}
	events.emit(runResumed, where{Run: r.ID}, "The operator resumed run "+r.ID, nil)
}

func outputName(name, extension string) string {
	return strings.TrimSuffix(name, filepath.Ext(name)) + extension
}
