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

// logSource gives the rows of one source in time order.
type logSource interface {
	peek() (*logRow, error) // the next row, or nil at the end
	pop()                   // the row of peek was sent
	key() logSourceKey
	last() string // the ref of the last row sent, or of the after
	close()
}

// logSourceKey orders the rows of sources that have the same time:
// NightAgent's own records first, then by step name.
type logSourceKey struct {
	session   bool
	step, run string
}

func (k logSourceKey) before(other logSourceKey) bool {
	if k.session != other.session {
		return !k.session
	}
	if k.step != other.step {
		return k.step < other.step
	}
	return k.run < other.run
}

// logPlan is what a range takes from the engine, under its lock.
type logPlan struct {
	logs, results string
	state         logRangeState
	sessions      []where // the step logs to read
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
	return logMerge(ctx, q, sources, stats, each)
}

// logMerge always sends the earliest next row of all sources, up to the limits.
func logMerge(ctx context.Context, q logQuery, sources []logSource, stats *logReadStats, each func(logRow) error) (logEnd, error) {
	end := logEnd{End: true, Last: []string{}}
	var size int64
	for {
		if err := ctx.Err(); err != nil {
			return logEnd{}, err
		}
		source, row, err := logEarliest(sources)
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
	end.Damaged, end.Note = stats.damaged, stats.note
	return end, nil
}

// logEarliest is the source whose next row comes first, and that row.
func logEarliest(sources []logSource) (logSource, *logRow, error) {
	var best logSource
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
func (p logPlan) open(q logQuery, stats *logReadStats) ([]logSource, error) {
	afters := map[string]*logRef{}
	for i := range q.After {
		ref := q.After[i]
		afters[ref.Run+"/"+ref.Step] = &ref
	}
	var sources []logSource
	if q.App {
		app, err := newLogAppSource(p.logs, q, afters["/"], stats)
		if err != nil {
			return sources, err
		}
		sources = append(sources, app)
	}
	for _, at := range p.sessions {
		path := filepath.Join(p.results, at.Run, ".state", at.Step+".log")
		session, err := newLogSessionSource(path, at, q, afters[at.Run+"/"+at.Step], stats)
		if err != nil {
			return sources, err
		}
		sources = append(sources, session)
	}
	return sources, nil
}

// logReadPlan takes the folders, the runs that overlap the range as they are
// now, and the sessions to read. The files are looked at after the lock.
func (e *engine) logReadPlan(q logQuery) logPlan {
	e.mu.Lock()
	plan := logPlan{logs: e.s.folder("logs"), results: e.s.folder("results"), state: logRangeState{Runs: []logRunState{}, Steps: []logStepState{}}}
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
			plan.state.Runs = append(plan.state.Runs, logRunStateOf(r))
		}
		for _, p := range r.Steps {
			at := where{Run: r.ID, Step: p.Name}
			if overlaps {
				plan.state.Steps = append(plan.state.Steps, logStepStateOf(r, p))
			}
			if overlaps && q.AllSteps || wanted[at] {
				plan.sessions = append(plan.sessions, at)
			}
		}
	}
	e.mu.Unlock()
	for i, step := range plan.state.Steps {
		plan.state.Steps[i].Session = logSessionState(plan.results, step)
	}
	return plan
}

func logRunStateOf(r *run) logRunState {
	state := logRunState{Run: r.ID, Started: logMillis(r.Started), Finished: logMillis(r.Finished), Steps: len(r.Steps)}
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

func logStepStateOf(r *run, p *step) logStepState {
	state := logStepState{Run: r.ID, Step: p.Name, Chain: p.Chain, Status: p.Status, Attempts: p.Attempts, Waits: p.Waits,
		Started: logMillis(p.Started), Finished: logMillis(p.Finished), Harness: p.Harness, Branch: p.Branch, Report: p.Report}
	if len(p.Events) > 0 {
		state.Note = p.Events[len(p.Events)-1].Note
	}
	if p.Output != nil {
		state.Session = p.Output.State
	}
	return state
}

// logSessionState is kept, cut, removed or none: whether the step log is there,
// and what run.json says about it.
func logSessionState(results string, step logStepState) string {
	if step.Session == "removed" {
		return "removed"
	}
	info, err := os.Lstat(filepath.Join(results, step.Run, ".state", step.Step+".log"))
	if err != nil || !info.Mode().IsRegular() {
		return "none"
	}
	if step.Session == "cut" {
		return "cut"
	}
	return "kept"
}

// logMillis is a time in Unix milliseconds, or 0 for none.
func logMillis(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}
