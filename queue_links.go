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
	// counts is what the step counts as instead, when it is done or failed but
	// the steps before it do not let it run now (stepCounts); else nil.
	counts *stepLink
}

// as is the link for a prompt that requires success or not. As inside a run,
// what holds the step holds the prompt where its end would let it run.
func (l stepLink) as(requires bool) stepLink {
	if l.counts != nil && letsRun(requires, l.status) {
		return *l.counts
	}
	return l
}

// stepCounts is what step p of r, which ended by itself, counts as for a prompt
// of the chain, or nil for its own end. The run decides it (verdictNow): while
// a step before it runs again it has not ended, and after that one was canceled
// it counts as skipped. A run from before requires_success skipped after every
// failure, so a failed step before p that ran all the same says nothing there.
func stepCounts(r *run, p *step) *stepLink {
	verdict, root, end := verdictNow(r, slices.Index(r.Steps, p))
	switch {
	case verdict == verdictWait:
		return &stepLink{}
	case verdict == verdictSkip && (p.RequiresSuccess != nil || end != "failed"):
		return &stepLink{issue: fmt.Sprintf("%s should not have run, because %s %s", stepTitle(p), stepTitle(root), skipVerb(end)), status: "skipped"}
	}
	return nil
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
		return stepLink{met: true, status: p.Status, counts: stepCounts(r, p)}
	case "failed":
		return stepLink{issue: stepTitle(p) + " failed", status: p.Status, counts: stepCounts(r, p)}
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

// stepsBefore are the steps that step ref waited for in its run, directly or
// through others. The caller holds e.mu.
func (e *engine) stepsBefore(ref stepRef) []stepRef {
	r := e.getRun(ref.Run)
	if r == nil {
		return nil
	}
	at := slices.IndexFunc(r.Steps, func(p *step) bool { return p.Name == ref.Step })
	if at < 0 {
		return nil
	}
	var steps []stepRef
	for _, i := range runAncestors(r, at) {
		steps = append(steps, stepRef{r.ID, r.Steps[i].Name})
	}
	return steps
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
			link := e.stepLink(ref).as(entry.RequiresSuccess)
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
					if entry.Line = lines[entry.ID]; entry.Line == nil {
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

// followersOf names the steps of r and the prompts of q that wait for step i.
// parents are the runParents of r.
func followersOf(q *queueState, r *run, parents [][]int, i int) []string {
	var names []string
	for at, p := range r.Steps {
		if slices.Contains(parents[at], i) {
			names = append(names, p.Name)
		}
	}
	ref := stepRef{r.ID, r.Steps[i].Name}
	for _, entry := range q.Entries {
		if slices.Contains(entry.AfterSteps, ref) {
			names = append(names, entry.Name)
		}
	}
	return names
}

// queueStepView is a step of a run that a new prompt can wait for.
type queueStepView struct {
	stepRef
	Chain   string    `json:"chain"`
	Number  int       `json:"number"`
	Status  string    `json:"status"`
	Started time.Time `json:"started"`
	Next    time.Time `json:"next"`
	// FollowedBy are the files of the steps of its run and of the prompts of the
	// chain that wait for it already.
	FollowedBy []string `json:"followed_by,omitempty"`
	WaitsFor   string   `json:"waits_for,omitempty"` // as in stepView
	// After are the files of the steps of its own run that it waits for.
	After           []string `json:"after,omitempty"`
	RequiresSuccess bool     `json:"requires_success"`
	// LineGoesOn says that something carries on its line already, so a further
	// prompt behind it gets a chain of its own.
	LineGoesOn bool `json:"line_goes_on,omitempty"`
}

// pickableSteps are the steps of every unfinished run that have not ended, the
// oldest run first. Several prompts can wait for the same one. It takes e.mu.
func (e *engine) pickableSteps(q *queueState) []queueStepView {
	e.mu.Lock()
	defer e.mu.Unlock()
	steps := []queueStepView{}
	for at := len(e.runs) - 1; at >= 0; at-- {
		r := e.runs[at]
		if !r.Finished.IsZero() {
			continue
		}
		parents, waits := runParents(r), e.laneWaits(r)
		for i, p := range r.Steps {
			if terminal(p.Status) {
				continue
			}
			ref := stepRef{r.ID, p.Name}
			view := queueStepView{stepRef: ref, Chain: p.Chain, Number: stepNumber(r, i), Status: p.Status, Started: p.Started, Next: p.Next, FollowedBy: followersOf(q, r, parents, i), WaitsFor: waitWord(waits, p), RequiresSuccess: p.requiresSuccess(), LineGoesOn: e.lineGoesOn(q, ref)}
			for _, parent := range parents[i] {
				view.After = append(view.After, r.Steps[parent].Name)
			}
			steps = append(steps, view)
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
// not exist, and one that will not be done by itself. A step that is done is
// simply met. keep are the links the prompt has already. The caller holds e.mu.
func (e *engine) checkStepLinks(refs, keep []stepRef, requires bool) error {
	for i, ref := range refs {
		if !safeName(ref.Run) || !safeName(ref.Step) || slices.Index(refs, ref) != i {
			return invalidRequest("after_steps must name each step of a run once.")
		}
		if slices.Contains(keep, ref) {
			continue
		}
		if r := e.getRun(ref.Run); r == nil || r.getStep(ref.Step) == nil {
			return linkError(http.StatusConflict, "unknown_step", i, fmt.Sprintf("after_steps[%d] names no step of a run", i))
		}
		if link := e.stepLink(ref).as(requires); link.refuses(requires) {
			return linkError(http.StatusConflict, "step_failed", i, link.issue+", so nothing can wait for it.")
		}
	}
	return nil
}

// carryOn puts a prompt that waits only for steps of runs on the line of the
// first of them whose line nothing carries on yet, with its letter when that is
// free in the chain. With or without the letter it carries on that line of the
// run, which names its {branch} (lines.go). When each of the lines goes on
// already, the prompt starts a line of its own. Its number comes next in every
// case, and a new letter is not one of that run, where it would look like the
// line of another step. The caller holds e.mu.
func (e *engine) carryOn(q *queueState, entry *queueEntry) {
	if len(entry.After) > 0 || len(entry.AfterSteps) == 0 {
		return
	}
	ref, free := e.freeLine(q, entry.AfterSteps)
	r := e.getRun(ref.Run)
	at := slices.IndexFunc(r.Steps, func(p *step) bool { return p.Name == ref.Step })
	entry.Number = stepNumber(r, at) + 1
	if free {
		entry.Line = e.stepLine(ref)
		if letter := r.Steps[at].Chain; !slices.Contains(q.Chains, letter) {
			entry.Chain = letter
			return
		}
	}
	letters := slices.Clone(q.Chains)
	for _, p := range r.Steps {
		letters = append(letters, p.Chain)
	}
	entry.Chain = queueNewChain(&queueState{Chains: letters})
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
	err := e.checkStepLinks(refs, entry.AfterSteps, entry.RequiresSuccess)
	if err == nil {
		was := len(entry.AfterSteps)
		entry.AfterSteps, next.Revision = slices.Clone(refs), newQueueRevision()
		if len(refs) == 0 {
			entry.AfterSteps = nil
		}
		// A prompt stays on the line it carries on, also when Run anyway takes
		// its wait away. One without a line takes one as a new prompt does (carryOn).
		if entry.Line == nil && len(entry.After) == 0 && len(refs) > 0 {
			if ref, free := e.freeLine(e.queue, refs); free {
				entry.Line = e.stepLine(ref)
			}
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
