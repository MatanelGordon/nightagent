package main

import "time"

// A lane is one of the chains.max_parallel_chains prompts that may be at work
// at once. Lanes count steps, not letters: of several steps behind the same one
// as many start as there are free lanes, and the others start in the order of
// the run, which is that of the chain. Only one run works at a time, so the
// lanes of that run are those of the machine.

// holdsLane says whether a step with that status is at work, also while it
// waits for a usage limit or for its next attempt. A step whose worker still
// runs holds its lane too, whatever its status (lanesHeld).
func holdsLane(status string) bool {
	return status == "running" || status == "waiting_for_budget" || status == "retrying"
}

// lanesHeld counts the lanes that are not free for r: its steps at work, and
// each step whose worker has not ended yet, such as one that was canceled, also
// in a run that finished meanwhile. The caller holds e.mu.
func (e *engine) lanesHeld(r *run) int {
	held := len(e.workers)
	for _, p := range r.Steps {
		if holdsLane(p.Status) && e.workers[job{r.ID, p.Name}] == nil {
			held++
		}
	}
	return held
}

// laneWaits are the steps of r, by name, that would start now but for a free
// lane. A step that the next tick starts is not one of them, and neither is one
// that waits for another step, for a time or for a person, or that a step of
// an earlier run does not let start. The caller holds e.mu.
func (e *engine) laneWaits(r *run) map[string]bool {
	now := time.Now()
	if !r.Finished.IsZero() || r.Paused || e.fault != nil || !r.Stop.IsZero() && !now.Before(r.Stop) || e.slotOwner() != r {
		return nil
	}
	var waits map[string]bool
	free := e.s.integer("chains", "max_parallel_chains") - e.lanesHeld(r)
	verdicts, _ := e.verdictsOf(r)
	for i, verdict := range verdicts {
		p := r.Steps[i]
		if p.Status != "queued" || verdict != verdictRun || p.Next.After(now) || e.workers[job{r.ID, p.Name}] != nil {
			continue
		}
		if free > 0 {
			free--
			continue
		}
		if waits == nil {
			waits = map[string]bool{}
		}
		waits[p.Name] = true
	}
	return waits
}
