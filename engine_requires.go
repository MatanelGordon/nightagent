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
