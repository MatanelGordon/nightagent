package main

// What a step is told about the failed steps before it is saved with the step
// when its first session starts. So its report says the same however those
// steps end later (a Retry), and when the report is made again.

// failedParent is a step that a step waited for and that had failed when the
// step started.
type failedParent struct {
	// Run is set when the step is of another run.
	Run    string `json:"run,omitempty"`
	Step   string `json:"step"`
	Status string `json:"status"`
	Why    string `json:"why,omitempty"`
}

// savedParents are failed as a step of run keeps them.
func savedParents(run string, failed []parentEnd) []failedParent {
	var saved []failedParent
	for _, end := range failed {
		item := failedParent{Step: end.ref.Step, Status: end.status, Why: end.why}
		if end.ref.Run != run {
			item.Run = end.ref.Run
		}
		saved = append(saved, item)
	}
	return saved
}

// failedParentFacts tell every call for the report of p which steps before it
// had failed when it started. It is "" when none had.
func failedParentFacts(p step) string {
	var failed []parentEnd
	for _, item := range p.FailedParents {
		failed = append(failed, parentEnd{stepRef{item.Run, item.Step}, item.Status, item.Why})
	}
	if len(failed) == 0 {
		return ""
	}
	return parentReportLines(failed) + "\n"
}
