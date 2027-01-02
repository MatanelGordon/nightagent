package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// attemptEnd is what an attempt leaves besides the outcome of the harness.
type attemptEnd struct {
	cut     bool // the step log reached its limit
	limitMB int
	unsaved bool // the attempt was stopped because its session could not be saved
	// defaults are those of the project that the attempt worked in.
	defaults projectDefaults
	// files are those in the folder of the step alone, or nil when not counted.
	files *outputFiles
}

// complete ends an attempt. A step that ends saves its answer before its state
// changes, so it is never logged as done and then as failed.
func (e *engine) complete(j job, s *settings, o outcome, end attemptEnd) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.workers, j)
	delete(e.folderWaits, j)
	r := e.getRun(j.run)
	p := r.getStep(j.step)
	now := time.Now()
	p.OutputFiles = end.files
	if end.cut {
		p.Output = &outputState{State: "cut", At: now.UTC(), LimitMB: end.limitMB}
	}
	// A transition saves the run before its record; then it need not be saved again.
	saved := false
	save := func() error {
		saved = true
		return e.persist(r)
	}
	switch {
	case p.Status == "canceled":
		e.queueReport(p)
		if err := e.saveAnswer(s, r, p, o.answer); err != nil {
			// Cancel means stop: a failed step would let a default step behind it run.
			transition(r, p, change{event: stepAnswerNotSaved, state: "canceled", note: "Canceled by operator; its answer could not be saved: " + err.Error(), message: fmt.Sprintf("%s was canceled, and its answer could not be saved: %v", stepTitle(p), err), fields: fields{"file": outputName(p.Name, ".md"), "err": err}, save: save}, now)
		}
	case end.unsaved:
		// NightAgent runs on, so this is no step.interrupted. persist wrote
		// run.state_failed, and the step stays running until a restart queues it.
	case errors.Is(o.err, errFolderWaitStopped):
		e.endAtStopTime(r, p, save, now)
	case errors.Is(o.err, context.Canceled):
		transition(r, p, change{event: stepInterrupted, state: "queued", note: "Interrupted by service shutdown", message: stepTitle(p) + " was interrupted by the stop of NightAgent and runs again after the start", fields: fields{"attempt": p.Attempts, "err": "NightAgent stopped during the attempt"}, save: save}, now)
	case isBudget(s, o):
		p.Waits++
		p.Next = now.Add(time.Duration(s.decimal("budget", "retry_minutes") * float64(time.Minute)))
		transition(r, p, change{event: stepWaiting, state: "waiting_for_budget", note: "Provider limit reached", message: fmt.Sprintf("%s hit a usage limit and tries again at %s", stepTitle(p), clock(s, p.Next)), fields: waitingFields(p, o), save: save}, now)
	case o.err != nil && e.retries(s, p, o, end.defaults):
		p.Next = now.Add(retryDelay(s.duration("budget", "backoff"), p.Failures))
		transition(r, p, change{event: stepRetrying, state: "retrying", note: o.err.Error(), message: fmt.Sprintf("%s failed in attempt %d and is tried again at %s: %s", stepTitle(p), p.Attempts, clock(s, p.Next), attemptError(o)), fields: retryingFields(s, p, o, end.defaults), save: save}, now)
	default:
		e.end(r, p, s, o, end, now, save)
	}
	if !saved {
		e.persist(r)
	}
	e.updateIndex(r)
	e.notify()
}

// retries counts a failed attempt and says whether another one follows.
func (e *engine) retries(s *settings, p *step, o outcome, defaults projectDefaults) bool {
	p.Failures++
	return p.Failures <= maxRetries(s, p.Options.withDefaults(defaults)) && !o.final
}

// maxRetries is the number of retries that a step with these options may have.
func maxRetries(s *settings, o overrides) int {
	if o.MaxRetries != nil {
		return *o.MaxRetries
	}
	return s.integer("budget", "max_retries")
}

// end finishes a step for good: it saves the answer first, then the state
// says done or failed, with the report queued.
func (e *engine) end(r *run, p *step, s *settings, o outcome, end attemptEnd, now time.Time, save func() error) {
	err := e.saveAnswer(s, r, p, o.answer)
	e.queueReport(p)
	switch {
	case err != nil:
		transition(r, p, change{event: stepFailed, state: "failed", note: "Write raw result: " + err.Error(), message: notSavedMessage(p, err), fields: notSavedFields(p, err, now), save: save}, now)
	case o.err != nil:
		failed := with(attemptFields(o), fields{"cause": "attempt", "attempts": p.Attempts, "waits": p.Waits, "duration_s": secondsSince(p.Started, now), "answer_saved": o.answer != ""})
		transition(r, p, change{event: stepFailed, state: "failed", note: o.err.Error(), message: fmt.Sprintf("%s failed after %d attempts: %s", stepTitle(p), p.Attempts, attemptError(o)), fields: failed, save: save}, now)
	default:
		done := fields{"duration_s": secondsSince(p.Started, now), "attempts": p.Attempts, "waits": p.Waits, "answer_bytes": len(o.answer)}
		transition(r, p, change{event: stepDone, state: "done", message: fmt.Sprintf("%s is done after %d attempts", stepTitle(p), p.Attempts), fields: done, save: save}, now)
	}
}

// saveAnswer writes the answer of a step that ended, if it has one.
func (e *engine) saveAnswer(s *settings, r *run, p *step, answer string) error {
	if answer == "" {
		return nil
	}
	if err := atomic(filepath.Join(s.folder("results"), r.ID, outputName(p.Name, ".md")), []byte(answer), 0640); err != nil {
		return err
	}
	p.Page = htmlPage(answer) != ""
	return nil
}

func notSavedMessage(p *step, err error) string {
	return fmt.Sprintf("%s failed, because its answer could not be saved: %v", stepTitle(p), err)
}

func notSavedFields(p *step, err error, now time.Time) fields {
	return fields{"cause": "result_not_saved", "phase": "save", "err": err, "attempts": p.Attempts, "waits": p.Waits, "duration_s": secondsSince(p.Started, now), "answer_saved": false}
}

// attemptError is the harness's own reason for a failure when it gave one,
// otherwise the error. Never its answer.
func attemptError(o outcome) string {
	if o.reason != "" {
		return o.reason
	}
	if o.err == nil {
		return ""
	}
	return o.err.Error()
}

// attemptFields say where an attempt failed: before the harness ran or in it,
// the exit code and the last lines with secrets hidden.
func attemptFields(o outcome) fields {
	f := fields{"phase": "prepare", "err": attemptError(o)}
	if o.started {
		f["phase"] = "run"
	}
	if o.started && o.code >= 0 {
		f["exit_code"] = o.code
	}
	if lines := lastLines(o.hidden, events.scrubber()); o.started && len(lines) > 0 {
		f["last_lines"] = lines
	}
	return f
}

func retryingFields(s *settings, p *step, o outcome, defaults projectDefaults) fields {
	return with(attemptFields(o), fields{"failures": p.Failures, "max_retries": maxRetries(s, p.Options.withDefaults(defaults)), "retry_at": p.Next.UTC()})
}

// with returns new fields with those of more added.
func with(f, more fields) fields {
	joined := fields{}
	for _, part := range []fields{f, more} {
		for key, value := range part {
			joined[key] = value
		}
	}
	return joined
}

func waitingFields(p *step, o outcome) fields {
	f := fields{"waits": p.Waits, "retry_at": p.Next.UTC(), "err": attemptError(o)}
	if o.started && o.code >= 0 {
		f["exit_code"] = o.code
	}
	return f
}

func startedMessage(p *step, harness, session, note string) string {
	text := fmt.Sprintf("%s attempt %d began with %s", stepTitle(p), p.Attempts, harness)
	switch {
	case session != "":
		text += ", continuing its session"
	case note != "":
		text += ": " + note
	}
	return text
}

// startedFields has the model that runs. model is that of the prompt or of its
// project, or "" for the one of the settings. outputDir is "" when it is not known.
func startedFields(s *settings, p *step, model, harness, session, note, outputDir string) fields {
	f := fields{"chain": p.Chain, "attempt": p.Attempts, "harness": harness, "resuming": session != ""}
	if model == "" {
		model = s.str("harness", "model")
	}
	if model != "" {
		f["model"] = model
	}
	if note != "" {
		f["note"] = note
	}
	if outputDir != "" {
		f["output_dir"] = outputDir
	}
	if p.Project != nil {
		f["project"] = p.Project.ID
	}
	return f
}

// clock is a time of the day in the timezone of the settings, for a message.
func clock(s *settings, at time.Time) string { return at.In(s.zone).Format("15:04:05") }
