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
// or failed for a step that does not require success), and behind a done step
// that should not have run they are skipped. A step that has not ended, did
// not start or went on in the chain keeps its own status: those behind it
// wait. decider is the step that decided a skip and end what
// it counts as, else -1.
func stepVerdict(r *run, i int, parents []int, verdicts []parentsVerdict) (verdict parentsVerdict, decider int, end string) {
	ends := make([]string, len(parents))
	for at, parent := range parents {
		ends[at] = r.Steps[parent].Status
		switch {
		case verdicts[parent] == verdictSkip && ends[at] == "done":
			ends[at] = "skipped"
		case verdicts[parent] == verdictWait && (ends[at] == "done" || ends[at] == "failed" && !r.Steps[i].requiresSuccess()):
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

// skipCause names the first step that did not end well, for the step that
// decider lets skip: what decider was skipped for itself, else decider.
func skipCause(r *run, decider int, because []string) string {
	if decider < 0 {
		return ""
	}
	return cmp.Or(because[decider], r.Steps[decider].Name)
}

// skipRoot is the step a skip is told with, and how it ended: decider, or,
// when decider is done and only passes on what holds it, the step named cause
// that did not end well. So nobody reads "the previous step was skipped"
// about a step that is done.
func skipRoot(r *run, decider int, end, cause string) (*step, string) {
	p := r.Steps[decider]
	if root := r.getStep(cause); p.Status == "done" && root != nil && root != p {
		return root, root.Status
	}
	return p, end
}

// skipMessage says in a record that p is skipped, because the step decider
// before it counts as end.
func skipMessage(p, decider *step, end string) string {
	return fmt.Sprintf("%s was skipped, because %s %s", stepTitle(p), stepTitle(decider), skipVerb(end))
}
