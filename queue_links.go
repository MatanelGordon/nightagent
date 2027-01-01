package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// A prompt of the chain can wait for a step of a run, beside the prompts of
// the chain it waits for (After). So a chain grows step by step while its
// first steps already run: the link is met when the step is done.

// stepRef names a step of a run.
type stepRef struct {
	Run  string `json:"run"`
	Step string `json:"step"`
}

// stepLink says how a step that a prompt waits for stands.
type stepLink struct {
	met   bool   // the step is done
	issue string // why it will not be met by itself, or "" while it may be
	retry bool   // Retry of the step would be accepted now; only chainFacts asks (canRetry)
	// status is how the step stands, or "gone" without it (requires_success.go)
	status string
}

// stepLink looks at the step now. A run that is no longer in the history
// counts as not met. The caller holds e.mu.
func (e *engine) stepLink(ref stepRef) stepLink {
	r := e.getRun(ref.Run)
	if r == nil || r.getStep(ref.Step) == nil {
		return stepLink{issue: outputName(ref.Step, "") + " is no longer in the history", status: "gone"}
	}
	p := r.getStep(ref.Step)
	switch p.Status {
	case "done":
		return stepLink{met: true, status: p.Status}
	case "failed":
		return stepLink{issue: stepTitle(p) + " failed", status: p.Status}
	case "canceled":
		return stepLink{issue: stepTitle(p) + " was canceled", status: p.Status}
	case "skipped":
		return stepLink{issue: stepTitle(p) + " was skipped", status: p.Status}
	case "not_started":
		return stepLink{issue: stepTitle(p) + " did not start", status: p.Status}
	case "moved":
		return stepLink{issue: stepTitle(p) + " went on in the chain", status: p.Status}
	}
	return stepLink{status: p.Status}
}

// canRetry says whether Retry of the step would be accepted now. It opens the
// copies in the archive, so the chain rule does not ask at every tick. The
// caller holds e.mu.
func (e *engine) canRetry(ref stepRef) bool {
	r := e.getRun(ref.Run)
	if r == nil {
		return false
	}
	_, err := e.requeues(r, r.getStep(ref.Step), "retry")
	return err == nil
}

// stepLinks looks at every step that a prompt of q waits for. The caller holds e.mu.
func (e *engine) stepLinks(q *queueState) map[stepRef]stepLink {
	var links map[stepRef]stepLink
	for _, entry := range q.Entries {
		for _, ref := range entry.AfterSteps {
			if links == nil {
				links = map[stepRef]stepLink{}
			}
			links[ref] = e.stepLink(ref)
		}
	}
	return links
}

// heldByLinks are the prompts that a start leaves in the chain because of a
// step they wait for: with the reason when the step will not be done by
// itself, with "" while it may.
func heldByLinks(q *queueState, links map[stepRef]stepLink) map[string]string {
	var held map[string]string
	for _, entry := range q.Entries {
		if hold := linkHoldOf(entry, links); hold.held {
			if held == nil {
				held = map[string]string{}
			}
			held[entry.ID] = hold.issue
		}
	}
	return held
}

// linksKey changes whenever a step that a prompt waits for gets on, so that a
// start is tried again then. It is "" for a chain without such prompts.
func (e *engine) linksKey() string {
	var key strings.Builder
	for _, entry := range e.queue.Entries {
		for _, ref := range entry.AfterSteps {
			link := e.stepLink(ref)
			fmt.Fprintf(&key, "%s/%s=%t,%s;", ref.Run, ref.Step, link.met, link.issue)
		}
	}
	return key.String()
}

// queueLinked is q in which every prompt that waits for one of the prompts ids,
// which run takes, waits for that step of the run instead, and keeps its number.
// On the line of such a prompt it carries on that line of the run.
func queueLinked(q *queueState, ids []string, run string) *queueState {
	numbers, lines, taken := queueNumbers(q), queueLines(q), map[string]queueEntry{}
	for _, entry := range q.Entries {
		if slices.Contains(ids, entry.ID) {
			taken[entry.ID] = entry
		}
	}
	next := cloneQueue(q)
	for i := range next.Entries {
		entry := &next.Entries[i]
		if _, goes := taken[entry.ID]; goes {
			continue
		}
		var stays []string
		for _, parent := range entry.After {
			if before, goes := taken[parent]; goes {
				entry.AfterSteps, entry.Number = append(entry.AfterSteps, stepRef{run, before.Name}), numbers[entry.ID]
				if entry.Line == nil && before.Chain == entry.Chain {
					if entry.Line = lines[parent]; entry.Line == nil {
						entry.Line = &runLine{run, before.Chain}
					}
				}
			} else {
				stays = append(stays, parent)
			}
		}
		entry.After = stays
	}
	return next
}

// stepNumber is the number of step i on its line: the one it had in the
// chain, or its place among the steps of its line in the run.
func stepNumber(r *run, i int) int {
	if r.Steps[i].Number > 0 {
		return r.Steps[i].Number
	}
	number := 0
	for _, p := range r.Steps[:i+1] {
		if p.Chain == r.Steps[i].Chain {
			number++
		}
	}
	return number
}

// followed says whether a step of r or a prompt of q already waits for step i.
func followed(q *queueState, r *run, i int) bool {
	for _, parents := range runParents(r) {
		if slices.Contains(parents, i) {
			return true
		}
	}
	ref := stepRef{r.ID, r.Steps[i].Name}
	for _, entry := range q.Entries {
		if slices.Contains(entry.AfterSteps, ref) {
			return true
		}
	}
	return false
}

// queueStepView is a step of a run that a new prompt can wait for.
type queueStepView struct {
	stepRef
	Chain   string    `json:"chain"`
	Number  int       `json:"number"`
	Status  string    `json:"status"`
	Started time.Time `json:"started"`
	Next    time.Time `json:"next"`
}

// pickableSteps are the last steps of every unfinished run that have not
// ended and that nothing waits for yet, the oldest run first. It takes e.mu.
func (e *engine) pickableSteps(q *queueState) []queueStepView {
	e.mu.Lock()
	defer e.mu.Unlock()
	steps := []queueStepView{}
	for at := len(e.runs) - 1; at >= 0; at-- {
		r := e.runs[at]
		if !r.Finished.IsZero() {
			continue
		}
		for i, p := range r.Steps {
			if !terminal(p.Status) && !followed(q, r, i) {
				steps = append(steps, queueStepView{stepRef{r.ID, p.Name}, p.Chain, stepNumber(r, i), p.Status, p.Started, p.Next})
			}
		}
	}
	return steps
}

// linkError is a refused link, named by its place in after_steps.
func linkError(status int, code string, i int, message string) *scheduleError {
	issue := newScheduleError(status, code, message)
	issue.Fields = map[string]string{fmt.Sprintf("after_steps[%d]", i): issue.Message}
	return issue
}

// checkStepLinks refuses a step that a prompt cannot wait for: one that does
// not exist, one that will not be done by itself, and one that something
// waits for already. A step that is done is simply met. keep are the links the
// prompt has already. The caller holds e.mu.
func (e *engine) checkStepLinks(q *queueState, refs, keep []stepRef, requires bool) error {
	for i, ref := range refs {
		if !safeName(ref.Run) || !safeName(ref.Step) || slices.Index(refs, ref) != i {
			return invalidRequest("after_steps must name each step of a run once.")
		}
		if slices.Contains(keep, ref) {
			continue
		}
		r := e.getRun(ref.Run)
		at := -1
		if r != nil {
			at = slices.IndexFunc(r.Steps, func(p *step) bool { return p.Name == ref.Step })
		}
		if at < 0 {
			return linkError(http.StatusConflict, "unknown_step", i, fmt.Sprintf("after_steps[%d] names no step of a run", i))
		}
		if link := e.stepLink(ref); link.refuses(requires) {
			return linkError(http.StatusConflict, "step_failed", i, link.issue+", so nothing can wait for it.")
		}
		if followed(q, r, at) {
			return linkError(http.StatusConflict, "not_last_step", i, fmt.Sprintf("after_steps[%d] is not a last step", i))
		}
	}
	return nil
}

// carryOn puts a prompt that waits only for steps of runs on the line of the
// first of them, with the next number, when that letter is free in the chain.
// With or without the letter it carries on that line of the run, which names
// its {branch} (lines.go). The caller holds e.mu.
func (e *engine) carryOn(q *queueState, entry *queueEntry) {
	if len(entry.After) > 0 || len(entry.AfterSteps) == 0 {
		return
	}
	r := e.getRun(entry.AfterSteps[0].Run)
	at := slices.IndexFunc(r.Steps, func(p *step) bool { return p.Name == entry.AfterSteps[0].Step })
	if line := r.Steps[at].Chain; !slices.Contains(q.Chains, line) {
		entry.Chain, entry.Number = line, stepNumber(r, at)+1
	}
	entry.Line = e.stepLine(entry.AfterSteps[0])
}

// queueRelink changes the steps of runs that a prompt waits for. Run anyway
// sends the list without the step that will not be done.
func (e *engine) queueRelink(w http.ResponseWriter, id, tag string, refs []stepRef) (any, int, error) {
	e.mu.Lock()
	if e.queueFault != nil {
		fault := e.queueFault
		e.mu.Unlock()
		return nil, 0, queueUnavailableError(fault)
	}
	if err := queueCheckTag(e.queue, tag); err != nil {
		e.mu.Unlock()
		return nil, 0, err
	}
	next := cloneQueue(e.queue)
	at := slices.IndexFunc(next.Entries, func(entry queueEntry) bool { return entry.ID == id })
	if at < 0 {
		e.mu.Unlock()
		return nil, 0, newScheduleError(http.StatusNotFound, "not_found", "This prompt is not in the chain.")
	}
	entry := &next.Entries[at]
	err := e.checkStepLinks(e.queue, refs, entry.AfterSteps, entry.RequiresSuccess)
	if err == nil {
		was := len(entry.AfterSteps)
		entry.AfterSteps, next.Revision = slices.Clone(refs), newQueueRevision()
		if len(refs) == 0 {
			entry.AfterSteps = nil
		}
		// A prompt stays on the line it carries on, also when Run anyway takes
		// its wait away. One without a line carries on that of the first step.
		if entry.Line == nil && len(entry.After) == 0 && len(refs) > 0 {
			entry.Line = e.stepLine(refs[0])
		}
		if err = e.queueCommit(next, nil); err == nil {
			events.emit(queueChanged, where{}, fmt.Sprintf("%s now waits for %d steps of runs instead of %d", entry.Name, len(refs), was), fields{"entry": id, "file": entry.Name, "bytes": entry.Bytes, "after_steps": len(refs)})
		}
	}
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	if err != nil {
		return nil, 0, err
	}
	view, _ := e.queueEntryViewOf(s, q, id)
	queueSetTag(w, q)
	return view, 0, nil
}
