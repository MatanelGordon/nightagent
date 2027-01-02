package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"time"
)

// A lane is one of the chains.max_parallel_chains prompts that may be at work
// at once. Lanes count steps, not letters: of several steps behind the same one
// as many start as there are free lanes, and the others start in the order of
// the run, which is that of the chain. Only one run works at a time, so the
// lanes of that run are those of the machine.
//
// A project with one_at_a_time has one more limit: a step does not start while
// another one has its folder (projectHolder). A step that waits has no lane, and
// no folder unless a restart interrupted it. An interrupted one waits only for
// a lane or for a step at work, and a step at work never waits for a folder, so
// this can never lock a run up.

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

// stepHolder is a step that has the folder of a project, in its run. Without a
// step nobody has it.
type stepHolder struct {
	run  *run
	step *step
}

// projectHolder is the step that p of r must not start beside: one that has a
// folder which is that of the project of p, or lies inside or around it, when
// either project has one_at_a_time on. starting are the steps that the next
// tick starts before p, for startWaits. Of several holders it is the first in
// the order of the run, then the first of other runs. advance asks at every
// tick, so nothing here looks at the disk. The caller holds e.mu.
func (e *engine) projectHolder(r *run, p *step, starting []*step) stepHolder {
	mine := e.startProject(p)
	if mine == nil {
		return stepHolder{}
	}
	for _, q := range r.Steps {
		if q != p && (e.hasFolder(r, q, p) || slices.Contains(starting, q)) && e.sharesFolder(mine, q) {
			return stepHolder{r, q}
		}
	}
	return e.workerHolder(r, mine)
}

// startProject is the project whose folder p would start in now, or nil. One
// that cannot be used keeps no step waiting: it starts and fails with its reason.
func (e *engine) startProject(p *step) *project {
	if p.Project == nil || e.projectsFault != nil {
		return nil
	}
	now := e.listedEntry(p.Project.ID)
	if now == nil || now.State != projectActive || now.Machine != "" {
		return nil
	}
	return now
}

// hasFolder says that p finds q of r in the folder of its project: q is at work,
// its worker has not ended, or a restart interrupted it. Such a step is queued
// with its attempts, and its work in the folder is half done, so no other one
// may slip in before it goes on. Two interrupted steps do not wait for each
// other, because then neither would ever start.
func (e *engine) hasFolder(r *run, q, p *step) bool {
	return holdsLane(q.Status) || interrupted(q) && !interrupted(p) || e.workers[job{r.ID, q.Name}] != nil
}

// interrupted says that p was at work when NightAgent stopped. Retry and Rerun
// take the attempts away (resetStep).
func interrupted(p *step) bool { return p.Status == "queued" && p.Attempts > 0 }

// workerHolder is the holder among the workers of other runs, such as that of a
// step that was canceled in a run that finished. A step at work without a
// worker in another unfinished run is no holder: it goes on only after r ends,
// so r would wait for ever.
func (e *engine) workerHolder(r *run, mine *project) stepHolder {
	var first job
	var holder stepHolder
	for j := range e.workers {
		if j.run == r.ID || holder.step != nil && cmp.Or(cmp.Compare(j.run, first.run), cmp.Compare(j.step, first.step)) > 0 {
			continue
		}
		other := e.getRun(j.run)
		if other == nil {
			continue
		}
		if q := other.getStep(j.step); q != nil && e.sharesFolder(mine, q) {
			first, holder = j, stepHolder{other, q}
		}
	}
	return holder
}

// sharesFolder says that q may have the folder of mine, and that one of both
// projects wants one prompt at a time. q works where its pin says, and its next
// attempt goes to the folder that its project has now, so both count. Its switch
// counts in every state of its project: a project that was removed keeps it.
func (e *engine) sharesFolder(mine *project, q *step) bool {
	if q.Project == nil {
		return false
	}
	now := e.listedEntry(q.Project.ID)
	if !mine.OneAtATime && (now == nil || !now.OneAtATime) {
		return false
	}
	if q.Project.Machine == "" && foldersTouch(mine.Path, q.Project.Path) {
		return true
	}
	return now != nil && now.State == projectActive && now.Machine == "" && foldersTouch(mine.Path, now.Path)
}

// foldersTouch says that two folders are the same or that one lies in the
// other. A path that is not absolute is no folder that a step can work in.
func foldersTouch(a, b string) bool {
	return filepath.IsAbs(a) && filepath.IsAbs(b) && (contains(a, b) || contains(b, a))
}

// startWaits are the steps of r, by name, that would start now but for a free
// lane or for the folder of their project, each with what it waits for. It goes
// through the next tick as advance does: a step that it starts takes a lane and
// its folder from those behind it, and one that waits takes neither. A step
// that waits for another step, for a time or for a person says nothing, and
// neither does one that a step of an earlier run does not let start. The caller
// holds e.mu.
func (e *engine) startWaits(r *run) map[string]stepWait {
	now, waits := time.Now(), map[string]stepWait{}
	if !r.Finished.IsZero() || r.Paused || e.fault != nil || !r.Stop.IsZero() && !now.Before(r.Stop) || e.slotOwner() != r {
		return waits
	}
	var starting []*step
	free := e.s.integer("chains", "max_parallel_chains") - e.lanesHeld(r)
	verdicts, _ := e.verdictsOf(r)
	for i, verdict := range verdicts {
		p := r.Steps[i]
		if p.Status != "queued" || verdict != verdictRun || p.Next.After(now) || e.workers[job{r.ID, p.Name}] != nil {
			continue
		}
		if holder := e.projectHolder(r, p, starting); holder.step != nil {
			waits[p.Name] = stepWait{waitsForProject, e.behind(holder)}
		} else if free > len(starting) {
			starting = append(starting, p)
		} else {
			waits[p.Name] = stepWait{WaitsFor: waitsForLane}
		}
	}
	return waits
}

// behind names the step that has the folder. The caller holds e.mu.
func (e *engine) behind(holder stepHolder) *folderStep {
	r, p := holder.run, holder.step
	name := cmp.Or(p.Project.Name, p.Project.ID)
	if now := e.listedEntry(p.Project.ID); now != nil {
		name = cmp.Or(now.Name, name)
	}
	label := stepTitle(p)
	if p.Number > 0 {
		label = fmt.Sprintf("%d%s", p.Number, p.Chain)
	}
	return &folderStep{Run: r.ID, Step: p.Name, Label: label, Project: name}
}

// listedEntry is the project in the list of now, in any state, or nil.
// The caller holds e.mu.
func (e *engine) listedEntry(id string) *project {
	i := slices.IndexFunc(e.projects.Projects, func(q project) bool { return q.ID == id })
	if i < 0 {
		return nil
	}
	return &e.projects.Projects[i]
}
