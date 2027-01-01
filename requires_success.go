package main

// One rule says what a step does once the steps it waits for have ended. The
// run (advance), the chain (heldByLinks, checkStepLinks) and Retry (requeues)
// all ask it, so that they cannot disagree.

// parentsVerdict is what a step does about the steps it waits for.
type parentsVerdict int

const (
	verdictWait parentsVerdict = iota // a step it waits for has not ended
	verdictRun                        // it runs
	verdictSkip                       // it does not run
)

// afterParents decides what a step does. ends are the statuses of the steps it
// waits for; "" and every status that is not an end count as not ended. at is
// the index of the step that decided a skip, else -1.
//
// By default a step runs once the steps it waits for have finished, done or
// failed. With requiresSuccess each of them must be done. A step that was
// canceled or skipped never lets the next one run, and the first of those in
// order decides, also while others still run.
func afterParents(requiresSuccess bool, ends []string) (verdict parentsVerdict, at int) {
	verdict = verdictRun
	for i, end := range ends {
		switch end {
		case "done":
		case "failed":
			if requiresSuccess {
				return verdictSkip, i
			}
		case "canceled", "skipped":
			return verdictSkip, i
		default:
			verdict = verdictWait
		}
	}
	return verdict, -1
}

// letsRun says whether a step that ended as end lets the one behind it run, as
// far as that step goes.
func letsRun(requiresSuccess bool, end string) bool {
	verdict, _ := afterParents(requiresSuccess, []string{end})
	return verdict == verdictRun
}

// skipReason names why a step is skipped after a step that ended as end: the
// code for the API and the events, and the note a person reads.
func skipReason(end string) (code, note string) {
	switch end {
	case "canceled":
		return "parent_canceled", "Skipped: the previous step was canceled"
	case "skipped":
		return "parent_skipped", "Skipped: the previous step was skipped"
	}
	return "parent_failed", "Skipped: the previous step failed"
}

// skipVerb ends the message "<step> was skipped, because <step> ...".
func skipVerb(end string) string {
	switch end {
	case "canceled":
		return "was canceled"
	case "skipped":
		return "was skipped"
	}
	return "failed"
}

// requiresSuccess says whether the step runs only if every step it waits for
// succeeded. A step of a run from before the key has none and keeps the rule
// of then: a failure skips what waits for it.
func (p *step) requiresSuccess() bool { return p.RequiresSuccess == nil || *p.RequiresSuccess }

func boolRef(value bool) *bool { return &value }

// stuckReason names why a step that has not ended will not end by itself, or
// "" while it may: it did not start, it went on in the chain, or its run is
// no longer in the history ("gone").
func stuckReason(status string) string {
	switch status {
	case "not_started":
		return "parent_not_started"
	case "moved":
		return "parent_moved"
	case "gone":
		return "parent_gone"
	}
	return ""
}
