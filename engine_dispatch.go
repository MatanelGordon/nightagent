package main

import (
	"fmt"
	"maps"
	"slices"
	"time"
)

func terminal(state string) bool {
	return slices.Contains([]string{"done", "failed", "skipped", "not_started", "moved", "canceled"}, state)
}

// change is what happens to a step: its new state, the note on the step page,
// and the record that says so. event is nil only in recover, which writes one
// run.recovered for the whole run. save, when set, saves the new state before
// the record is written.
type change struct {
	event                *eventDef
	state, note, message string
	fields               fields
	save                 func() error
}

// transition is the one way a step changes its state, so none changes without
// its record. It reports false, and writes no record, when save failed.
func transition(r *run, p *step, c change, at time.Time) bool {
	p.Status = c.state
	p.Events = append(p.Events, event{At: at, Status: c.state, Note: c.note})
	if terminal(c.state) {
		p.Finished = at
		p.Next = time.Time{}
	} else {
		p.Finished = time.Time{}
	}
	if c.save != nil && c.save() != nil {
		return false
	}
	if c.event != nil {
		events.emitFrom(1, c.event, where{Run: r.ID, Step: p.Name}, c.message, withSource(c.fields, p.Source))
	}
	return true
}

// withSource adds the ID of the source a step came from to the data of its
// record. A step of the default source has the data as it is.
func withSource(data fields, source string) fields {
	if source == "" || source == defaultSourceID {
		return data
	}
	with := maps.Clone(data)
	if with == nil {
		with = fields{}
	}
	with["source"] = source
	return with
}

func (e *engine) dispatch(now time.Time) {
	if e.fault != nil {
		return
	}
	owner := e.slotOwner()
	for _, r := range e.runs {
		changed := false
		if r.Finished.IsZero() {
			changed = e.advance(r, r == owner, now)
		}
		if changed {
			e.persist(r)
			e.updateIndex(r)
		}
		for _, p := range r.Steps {
			if _, reports := e.s.modelFor("report"); reports && p.Report == "queued" && !p.ReportNext.After(now) && len(e.reports) < e.s.integer("report", "parallel") {
				e.launchReport(r, p)
			}
		}
	}
	e.dispatchPublish(now)
	// One run works at a time. Of the chain and the recurring prompts, the one
	// that is due longer starts first.
	starts := []func(time.Time){e.dispatchChain}
	if e.recurring != nil {
		starts = append(starts, e.recurring.dispatch)
		chain, _ := e.chainDue(now)
		if oldest := e.recurring.oldestDue(now); oldest != nil && oldest.record.Next.Before(chain) {
			slices.Reverse(starts)
		}
	}
	for _, start := range starts {
		start(now)
	}
}

// advance moves the steps of an unfinished run on: it skips those behind a
// failed step, ends those that ran out of time, launches the next ones, and
// finishes the run when every step has ended. owner says whether the run may
// launch steps. Each change is saved before its record; after a save that
// failed (e.fault), nothing more moves.
func (e *engine) advance(r *run, owner bool, now time.Time) bool {
	changed := false
	save := func() error { return e.persist(r) }
	parents := runParents(r)
	state := make([]string, len(r.Steps))
	because := make([]string, len(r.Steps))
	active := map[string]bool{}
	for _, p := range r.Steps {
		if p.Status == "running" || p.Status == "waiting_for_budget" || p.Status == "retrying" {
			active[p.Chain] = true
		}
	}
	allDone := true
	var back []int // the steps that go on in the chain
	for i, p := range r.Steps {
		if e.fault != nil {
			return false
		}
		previous, blockedBy := "", ""
		for _, parent := range parents[i] {
			switch state[parent] {
			case "blocked":
				if previous != "blocked" {
					previous, blockedBy = "blocked", because[parent]
				}
			case "pending":
				if previous == "" {
					previous = "pending"
				}
			}
		}
		idle := !terminal(p.Status) && e.workers[job{r.ID, p.Name}] == nil
		stopped := !r.Stop.IsZero() && !now.Before(r.Stop)
		moved := true
		switch {
		case previous == "blocked" && (idle || p.Status == "not_started"):
			transition(r, p, change{event: stepSkipped, state: "skipped", note: "Earlier step in this chain failed or was canceled", message: fmt.Sprintf("%s was skipped, because %s did not finish", stepTitle(p), outputName(blockedBy, "")), fields: fields{"chain": p.Chain, "because": blockedBy}, save: save}, now)
		case !idle:
			moved = false
		case p.Attempts == 0 && stopped && goesOn(r) && r.Paused:
			// Who paused the run decides when its steps go on: until Resume the
			// closing time does nothing to them, and the chain stays behind the run.
			moved = false
		case p.Attempts == 0 && stopped && goesOn(r):
			back, moved = append(back, i), false
		case p.Attempts == 0 && stopped:
			endNotStarted(r, p, save, "stop time reached", now)
		case stopped:
			e.queueReport(p)
			transition(r, p, change{event: stepFailed, state: "failed", note: "Execution window closed before the next attempt", message: stepTitle(p) + " failed, because the stop time came before its next attempt", fields: endedByTime(p, "stop_time", "the stop time came before the next attempt", now), save: save}, now)
		case p.Status == "waiting_for_budget" && !r.Cutoff.IsZero() && !now.Before(r.Cutoff):
			e.queueReport(p)
			transition(r, p, change{event: stepFailed, state: "failed", note: "Budget retry cutoff reached", message: stepTitle(p) + " failed, because the usage limit did not end before the cutoff", fields: endedByTime(p, "cutoff", "the cutoff came while the step waited for a usage limit", now), save: save}, now)
		case previous == "" && owner && !r.Paused && !p.Next.After(now) && (active[p.Chain] || len(active) < e.s.integer("chains", "max_parallel_chains")):
			active[p.Chain] = true
			e.launch(r, p, now)
		default:
			moved = false
		}
		changed = changed || moved
		switch p.Status {
		case "failed", "canceled", "skipped":
			state[i] = "blocked"
			because[i] = blockedBy
			if because[i] == "" {
				because[i] = p.Name
			}
		case "not_started", "moved":
			state[i] = previous
			if state[i] == "" {
				state[i] = "pending"
			}
		case "done":
			state[i] = previous
			because[i] = blockedBy
		default:
			allDone = false
			state[i] = previous
			if state[i] == "" {
				state[i] = "pending"
			}
			because[i] = blockedBy
		}
	}
	if e.fault != nil {
		return false
	}
	if len(back) > 0 {
		e.backToChain(r, back, now)
		return e.fault == nil
	}
	if allDone {
		r.Finished = now
		if save() != nil {
			return false
		}
		changed = true
		noteFinished(r, now)
	}
	return changed
}

// noteFinished writes run.finished with how each step ended.
func noteFinished(r *run, now time.Time) {
	finished := fields{"done": 0, "failed": 0, "skipped": 0, "canceled": 0, "not_started": 0, "moved": 0, "duration_s": secondsSince(r.Started, now)}
	counts := map[string]int{}
	for _, p := range r.Steps {
		counts[p.Status]++
	}
	for state, count := range counts {
		finished[state] = count
	}
	events.emit(runFinished, where{Run: r.ID}, fmt.Sprintf("Run %s finished: %d done, %d failed", r.ID, counts["done"], counts["failed"]), finished)
}

// stepTitle names a step in a message: its file without .md.
func stepTitle(p *step) string { return outputName(p.Name, "") }

// endedByTime are the fields of a step that failed because its time ran out.
func endedByTime(p *step, cause, err string, now time.Time) fields {
	return fields{"cause": cause, "err": err, "attempts": p.Attempts, "waits": p.Waits, "duration_s": secondsSince(p.Started, now), "answer_saved": false}
}

// secondsSince is the whole seconds from start to now, or 0 without a start.
func secondsSince(start, now time.Time) int {
	if start.IsZero() {
		return 0
	}
	return int(now.Sub(start).Seconds())
}
