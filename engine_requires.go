package main

import (
	"cmp"
	"fmt"
)

// How a run asks the one rule of requires_success.go about its steps.

// stepVerdict asks afterParents for step i of a run. parents are the steps it
// waits for, and verdicts what was decided for the steps before it. What holds
// a step holds those behind it: behind a step that waits, because a step
// before it runs again, they wait too where its end would let them run (done,
// or failed for a step that does not require success), and behind a step that
// ended so but should not have run, as after the canceled retry of a step
// before it, they are skipped. A step that has not ended, did not start or went
// on in the chain keeps its own status: those behind it wait. decider is the
// step that decided a skip and end what it counts as, else -1.
func stepVerdict(r *run, i int, parents []int, verdicts []parentsVerdict) (verdict parentsVerdict, decider int, end string) {
	ends := make([]string, len(parents))
	for at, parent := range parents {
		ends[at] = r.Steps[parent].Status
		if !letsRun(r.Steps[i].requiresSuccess(), ends[at]) {
			continue
		}
		switch verdicts[parent] {
		case verdictSkip:
			ends[at] = "skipped"
		case verdictWait:
			ends[at] = ""
		}
	}
	verdict, at := afterParents(r.Steps[i].requiresSuccess(), ends)
	if at < 0 {
		return verdict, -1, ""
	}
	return verdict, parents[at], ends[at]
}

// runVerdicts are the verdicts for every step of a run as it stands now.
func runVerdicts(r *run) []parentsVerdict {
	parents, verdicts := runParents(r), make([]parentsVerdict, len(r.Steps))
	for i := range r.Steps {
		verdicts[i], _, _ = stepVerdict(r, i, parents[i], verdicts)
	}
	return verdicts
}

// verdictNow is the verdict for step at of a run as it stands now, and for a
// skip the step that it is told with and how that one ended (skipRoot).
func verdictNow(r *run, at int) (verdict parentsVerdict, root *step, end string) {
	parents, verdicts, because := runParents(r), make([]parentsVerdict, at+1), make([]string, at+1)
	decider := -1
	for i := range verdicts {
		verdicts[i], decider, end = stepVerdict(r, i, parents[i], verdicts)
		because[i] = skipCause(r, decider, because)
	}
	if decider < 0 {
		return verdicts[at], nil, ""
	}
	root, end = skipRoot(r, decider, end, because[at])
	return verdicts[at], root, end
}

// skipCause names the first step that did not end well, for the step that
// decider lets skip: what decider was skipped for itself, else decider.
func skipCause(r *run, decider int, because []string) string {
	if decider < 0 {
		return ""
	}
	return cmp.Or(because[decider], r.Steps[decider].Name)
}

// skipRoot is the step a skip is told with, and how it ended: decider, or,
// when decider ran and only passes on what holds it, the step named cause
// that did not end well. So nobody reads "the previous step was skipped"
// about a step that is done or failed.
func skipRoot(r *run, decider int, end, cause string) (*step, string) {
	p := r.Steps[decider]
	if root := r.getStep(cause); p.Status != end && root != nil && root != p {
		return root, root.Status
	}
	return p, end
}

// skipMessage says in a record that p is skipped, because the step decider
// before it counts as end.
func skipMessage(p, decider *step, end string) string {
	return fmt.Sprintf("%s was skipped, because %s %s", stepTitle(p), stepTitle(decider), skipVerb(end))
}

// The same rule holds over runs. A step of a run that took a prompt of the
// chain behind a step of an earlier run (AfterSteps) waited for that step, and
// is asked about it again whenever it would start: at a Retry or a Rerun, and
// at every tick of a run that has it queued.

// earlierLink is a step of an earlier run that a step waited for, as it counts
// for that step.
type earlierLink struct {
	ref stepRef
	stepLink
}

// holds says that the link holds a step: what it counts as, then what follows
// for the held step, then the run that the link is a step of. The issue can
// name a step of a run before that one, since shouldNotHaveRun tells only the
// first step of a cause, so the run is told of the link and never of the issue.
// It gives no advice: the Retry of the link can be refused as well.
func (l *earlierLink) holds(then string) string {
	return fmt.Sprintf("%s%s (%s is a step of run %s)", l.issue, then, outputName(l.ref.Step, ""), l.ref.Run)
}

// earlierLinks are the steps of earlier runs that p waited for, as they count
// for it (stepLink.as). A step whose run is no longer in the history says
// nothing. Neither does a failed one to a step from before requires_success:
// such a run skipped after every failure, so that step ran behind a failure it
// was meant to go on from. It goes on from the failure only, so what holds the
// failed step holds it too: it is asked as a step that requires no success.
// The caller holds e.mu.
func (e *engine) earlierLinks(p *step, known map[stepRef]stepLink) []earlierLink {
	var links []earlierLink
	for _, ref := range p.AfterSteps {
		link := e.linkThrough(ref, known).as(p.RequiresSuccess != nil && *p.RequiresSuccess)
		if link.status == "gone" || link.status == "failed" && p.RequiresSuccess == nil {
			continue
		}
		links = append(links, earlierLink{ref, link})
	}
	return links
}

// earlierVerdict asks afterParents about the steps of earlier runs that p
// waited for. held is the one that decided a skip, else nil.
func (e *engine) earlierVerdict(p *step, known map[stepRef]stepLink) (verdict parentsVerdict, held *earlierLink) {
	links := e.earlierLinks(p, known)
	ends := make([]string, len(links))
	for i, link := range links {
		ends[i] = link.status
	}
	verdict, at := afterParents(p.requiresSuccess(), ends)
	if at < 0 {
		return verdict, nil
	}
	return verdict, &links[at]
}

// overRuns takes what the run says about its step p (stepVerdict) over runs. A
// step that its run lets run or wait also asks the steps of earlier runs: a
// skip there skips it, and a step that has not ended there lets it wait. held
// is the step of an earlier run that skips p, its own or that of the step
// before it in the run (decider) which ran and only passes it on; earlier has
// those of the steps before p.
func (e *engine) overRuns(r *run, p *step, verdict parentsVerdict, decider int, end string, earlier []*earlierLink, known map[stepRef]stepLink) (parentsVerdict, *earlierLink) {
	if verdict == verdictSkip {
		if r.Steps[decider].Status != end {
			return verdict, earlier[decider]
		}
		return verdict, nil
	}
	switch over, held := e.earlierVerdict(p, known); over {
	case verdictSkip:
		return verdictSkip, held
	case verdictWait:
		return verdictWait, nil
	}
	return verdict, nil
}

// skipWords are the words of a skip of step p of r: the code and the note
// (skipReason) of what the step that decided it counts as, the message of the
// record, and the step that is named as its cause. held is the step of an
// earlier run that skips p, or nil when a step of the run does (decider, end
// and cause as skipRoot takes them). The note of a step that an earlier run
// holds says so, as its message does, since no step of its run was skipped.
func skipWords(r *run, p *step, decider int, end, cause string, held *earlierLink) (code, note, message, because string) {
	if held != nil {
		code, _ = skipReason(held.status)
		return code, "Skipped: " + held.holds(""), stepTitle(p) + " was skipped, because " + held.holds(""), held.ref.Step
	}
	root, rootEnd := skipRoot(r, decider, end, cause)
	code, note = skipReason(rootEnd)
	return code, note, skipMessage(p, root, rootEnd), cause
}

// heldSteps says for each step of r whether it cannot run again after a Rerun
// of step at. That is so when a step of an earlier run skips it, when one of
// its parents in the run is held, or when a parent that the Rerun does not
// queue again (not at, not behind it) ended so that this step is skipped:
// canceled, skipped, or failed for a step that requires success. A parent that
// is queued again holds nothing, since nobody knows yet how it ends. verdictsOf
// cannot say this, since its earlier is nil for a step that the run skips
// itself. The caller holds e.mu.
func (e *engine) heldSteps(r *run, at int) []bool {
	parents, held, known := runParents(r), make([]bool, len(r.Steps)), map[stepRef]stepLink{}
	again := map[int]bool{at: true}
	for _, i := range runDescendants(r, at) {
		again[i] = true
	}
	for i, p := range r.Steps {
		verdict, _ := e.earlierVerdict(p, known)
		held[i] = verdict == verdictSkip
		for _, parent := range parents[i] {
			ends := []string{r.Steps[parent].Status}
			if verdict, _ := afterParents(p.requiresSuccess(), ends); held[parent] || !again[parent] && verdict == verdictSkip {
				held[i] = true
			}
		}
	}
	return held
}

// verdictsOf are the verdicts for every step of r as it stands now, over runs,
// and for each step that an earlier run skips the step of that run. What holds
// a step holds those behind it in the run, as in stepVerdict. runVerdicts stays
// the rule of one run, which stepCounts asks. The caller holds e.mu.
func (e *engine) verdictsOf(r *run) (verdicts []parentsVerdict, earlier []*earlierLink) {
	parents, known := runParents(r), map[stepRef]stepLink{}
	verdicts, earlier = make([]parentsVerdict, len(r.Steps)), make([]*earlierLink, len(r.Steps))
	for i, p := range r.Steps {
		verdict, decider, end := stepVerdict(r, i, parents[i], verdicts)
		verdicts[i], earlier[i] = e.overRuns(r, p, verdict, decider, end, earlier, known)
	}
	return verdicts, earlier
}
