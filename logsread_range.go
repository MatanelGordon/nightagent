package main

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// A range: the state of the runs it overlaps, then the rows of all its sources
// mixed in time order, then the end. The rows stop exactly at the limits, and
// last names the last row of each source, so that a range goes on behind them
// without a row twice or one missing.

// logReadSource gives the rows of one source in time order.
type logReadSource interface {
	peek() (*logRow, error) // the next row, or nil at the end
	pop()                   // the row of peek was sent
	key() logReadKey
	last() string // the ref of the last row sent, or of the after
	close()
}

// logReadKey orders the rows of sources that have the same time:
// NightAgent's own records first, then by step name.
type logReadKey struct {
	session   bool
	step, run string
}

func (k logReadKey) before(other logReadKey) bool {
	if k.session != other.session {
		return !k.session
	}
	if k.step != other.step {
		return k.step < other.step
	}
	return k.run < other.run
}

// logReadWork is what a range takes from the engine, under its lock.
type logReadWork struct {
	logs, results string
	state         logRangeState
	sessions      []where               // the step logs to read
	steps         map[where]logReadStep // of each, as run.json says
}

// logReadStep is what run.json says of a step whose log is read.
type logReadStep struct {
	attempts int    // its attempts
	session  string // the harness session it saved last
	running  bool   // an attempt of it is on, so its step log grows; looked at again once the log is open
}

// logRange gives the state line, then every row of the range in time order, and
// returns the end line. It stops when each returns an error or ctx ends.
func (e *engine) logRange(ctx context.Context, q logQuery, each func(logRow) error) (logEnd, error) {
	plan := e.logReadPlan(q)
	if err := each(logRow{State: &plan.state}); err != nil {
		return logEnd{}, err
	}
	stats := &logReadStats{}
	sources, err := plan.open(q, stats)
	defer func() {
		for _, source := range sources {
			source.close()
		}
	}()
	if err != nil {
		return logEnd{}, err
	}
	e.logReadRunning(sources)
	return logReadMerge(ctx, q, sources, stats, each)
}

// logReadRunning looks again which steps run, now that their step logs are
// open. A step that began an attempt after logReadPlan may have written the
// first lines of it already, and their rows wait for its session as well. A
// step that does not run now wrote every line that its log had when it was
// opened, as an attempt writes to it only while its step runs.
func (e *engine) logReadRunning(sources []logReadSource) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, source := range sources {
		s, ok := source.(*logReadSession)
		if !ok {
			continue
		}
		var p *step
		if r := e.getRun(s.at.Run); r != nil {
			p = r.getStep(s.at.Step)
		}
		s.step.running = p != nil && p.Status == "running"
	}
}

// logReadMerge always sends the earliest next row of all sources, up to the limits.
func logReadMerge(ctx context.Context, q logQuery, sources []logReadSource, stats *logReadStats, each func(logRow) error) (logEnd, error) {
	end := logEnd{End: true, Last: []string{}}
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return logEnd{}, err
		}
		source, row, err := logReadEarliest(sources)
		if err != nil {
			return logEnd{}, err
		}
		if row == nil {
			break
		}
		if q.MaxRows > 0 && end.Rows >= q.MaxRows || q.MaxBytes > 0 && size+row.Bytes > q.MaxBytes {
			end.MoreFrom = logsStamp(time.UnixMilli(row.TS))
			break
		}
		if err := each(*row); err != nil {
			return logEnd{}, err
		}
		source.pop()
		end.Rows++
		size += row.Bytes
	}
	for _, source := range sources {
		if ref := source.last(); ref != "" {
			end.Last = append(end.Last, ref)
		}
	}
	end.Damaged, end.Note = stats.damaged, stats.text()
	return end, nil
}

// logReadEarliest is the source whose next row comes first, and that row.
func logReadEarliest(sources []logReadSource) (logReadSource, *logRow, error) {
	var best logReadSource
	var first *logRow
	for _, source := range sources {
		row, err := source.peek()
		if err != nil {
			return nil, nil, err
		}
		if row != nil && (first == nil || row.TS < first.TS || row.TS == first.TS && source.key().before(best.key())) {
			best, first = source, row
		}
	}
	return best, first, nil
}

// open opens a source for NightAgent's records and one for each step log.
func (p logReadWork) open(q logQuery, stats *logReadStats) ([]logReadSource, error) {
	afters := map[string]*logRef{}
	for i := range q.After {
		ref := q.After[i]
		afters[ref.Run+"/"+ref.Step] = &ref
	}
	var sources []logReadSource
	if q.App || q.UI {
		app, err := logReadAppOpen(p.logs, q, afters["/"], stats)
		if err != nil {
			return sources, err
		}
		sources = append(sources, app)
	}
	for _, at := range p.sessions {
		session, err := logReadSessionOpen(logReadStepLog(p.results, at), at, p.steps[at], q, afters[at.Run+"/"+at.Step], stats)
		if err != nil {
			return sources, err
		}
		sources = append(sources, session)
	}
	return sources, nil
}

// logReadPlan takes the folders, the runs that overlap the range as they are
// now, and the sessions to read. The files are looked at after the lock.
func (e *engine) logReadPlan(q logQuery) logReadWork {
	e.mu.Lock()
	plan := logReadWork{logs: e.s.folder("logs"), results: e.s.folder("results"), state: logRangeState{Runs: []logRunState{}, Steps: []logStepState{}}, steps: map[where]logReadStep{}}
	wanted := map[where]bool{}
	for _, at := range q.Steps {
		wanted[at] = true
	}
	for _, ref := range q.After {
		if !ref.App() {
			wanted[where{Run: ref.Run, Step: ref.Step}] = true
		}
	}
	for _, r := range e.runs {
		overlaps := (q.To.IsZero() || r.Started.Before(q.To)) && (r.Finished.IsZero() || !r.Finished.Before(q.From))
		if overlaps {
			plan.state.Runs = append(plan.state.Runs, logReadRunState(r))
		}
		for _, p := range r.Steps {
			at := where{Run: r.ID, Step: p.Name}
			if overlaps {
				plan.state.Steps = append(plan.state.Steps, logReadStepState(r, p))
			}
			if (overlaps && q.AllSteps || wanted[at]) && safeName(at.Step) {
				plan.sessions = append(plan.sessions, at)
				plan.steps[at] = logReadStep{attempts: p.Attempts, session: p.Session, running: p.Status == "running"}
			}
		}
	}
	e.mu.Unlock()
	for i, step := range plan.state.Steps {
		plan.state.Steps[i].Session = logReadSessionState(plan.results, step)
	}
	plan.state = logReadHideState(plan.state, events.scrubber(), logReadNames())
	return plan
}

// logReadHideState is the state with the secrets of its texts hidden: the
// note of a step is the error of its last state, with what a harness or Git
// said. The other texts are names that NightAgent made or checked, hidden as
// the log hides names; runs and steps are safe names already.
func logReadHideState(state logRangeState, texts, names *scrubber) logRangeState {
	name := func(text string) string { return names.fresh().text(text) }
	hidden := logRangeState{Runs: make([]logRunState, len(state.Runs)), Steps: make([]logStepState, len(state.Steps))}
	for i, r := range state.Runs {
		r.Schedule = name(r.Schedule)
		hidden.Runs[i] = r
	}
	for i, p := range state.Steps {
		p.Chain, p.Harness, p.Branch, p.Report = name(p.Chain), name(p.Harness), name(p.Branch), name(p.Report)
		p.Note = texts.fresh().text(p.Note)
		hidden.Steps[i] = p
	}
	return hidden
}

func logReadRunState(r *run) logRunState {
	state := logRunState{Run: r.ID, Started: logReadMillis(r.Started), Finished: logReadMillis(r.Finished), Steps: len(r.Steps)}
	if r.Origin != nil {
		state.Schedule = r.Origin.ScheduleID
	}
	if r.Paused {
		state.Paused = 1
	}
	for _, p := range r.Steps {
		switch p.Status {
		case "done":
			state.Done++
		case "failed":
			state.Failed++
		default:
			state.Other++
		}
	}
	return state
}

func logReadStepState(r *run, p *step) logStepState {
	state := logStepState{Run: r.ID, Step: p.Name, Chain: p.Chain, Status: p.Status, Attempts: p.Attempts, Waits: p.Waits,
		Started: logReadMillis(p.Started), Finished: logReadMillis(p.Finished), Harness: p.Harness, Branch: p.Branch, Report: p.Report}
	if len(p.Events) > 0 {
		state.Note = p.Events[len(p.Events)-1].Note
	}
	if p.Output != nil {
		state.Session = p.Output.State
	}
	return state
}

// logReadStepLog is the step log of a step of a known run.
func logReadStepLog(results string, at where) string {
	return filepath.Join(results, at.Run, ".state", at.Step+".log")
}

// logReadSessionState is kept, cut, removed or none: whether the step log is there,
// and what run.json says about it.
func logReadSessionState(results string, step logStepState) string {
	if step.Session == "removed" {
		return "removed"
	}
	if !safeName(step.Run) || !safeName(step.Step) {
		return "none" // a name from run.json that becomes no path
	}
	info, err := os.Lstat(logReadStepLog(results, where{Run: step.Run, Step: step.Step}))
	if err != nil || !info.Mode().IsRegular() {
		return "none"
	}
	if step.Session == "cut" {
		return "cut"
	}
	return "kept"
}

// logReadMillis is a time in Unix milliseconds, or 0 for none.
func logReadMillis(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}
