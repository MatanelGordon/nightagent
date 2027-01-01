package main

import "time"

// queueWhen says when a prompt of the chain starts, or what it waits for:
//
//	next     at the next tick, or right after the unfinished run Behind
//	after    after the prompts of the chain in After; At is set while their
//	         start waits for the working hours
//	hours    when the working hours open, At
//	retry    its start failed and is tried again at At
//	blocked  it cannot run, because of Issue. When Issue is about a step of a
//	         run it waits for, Step names it, and Retry says whether a retry
//	         of that step would be accepted now
//	none     nothing starts it: no weekday is chosen, or NightAgent has a fault
type queueWhen struct {
	Code   string     `json:"code"`
	At     *time.Time `json:"at,omitempty"`
	Behind string     `json:"behind,omitempty"`
	After  []string   `json:"after,omitempty"`
	Issue  string     `json:"issue,omitempty"`
	Step   *stepRef   `json:"step,omitempty"`
	Retry  bool       `json:"retry,omitempty"`
	// Reason says in a word why a step of a run blocks it: parent_failed,
	// parent_canceled, parent_skipped, parent_not_started, parent_moved or
	// parent_gone.
	Reason string `json:"reason,omitempty"`
}

// chainFacts is what decides when the prompts of the chain start, as the
// engine knows it at one moment.
type chainFacts struct {
	open   bool                 // the working hours are open
	opens  time.Time            // when they open next, or zero without a weekday
	fault  bool                 // nothing starts until a restart
	behind string               // the unfinished run that the chain waits behind
	taken  map[string]bool      // the entries that this run took itself
	retry  time.Time            // when a start that failed is tried again, or zero
	stays  map[string]string    // the entries that a start left in the chain (chainState)
	steps  map[stepRef]stepLink // how the steps of runs stand that prompts wait for
}

// chainFacts are the facts for the chain as q has it. A chain that differs
// from the engine's own, as in a dry run, has no failed start and no entry that
// a start left behind. It takes e.mu.
func (e *engine) chainFacts(q *queueState, now time.Time) chainFacts {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, open := e.s.hoursAt(now)
	facts := chainFacts{open: open, opens: e.s.next(now), fault: e.fault != nil, steps: e.stepLinks(q)}
	for ref, link := range facts.steps {
		if link.issue != "" {
			link.retry = e.canRetry(ref)
			facts.steps[ref] = link
		}
	}
	if owner := e.slotOwner(); owner != nil {
		facts.behind, facts.taken = owner.ID, map[string]bool{}
		for _, p := range owner.Steps {
			facts.taken[p.Entry] = true
		}
	}
	if q.Revision == e.queue.Revision {
		facts.retry, facts.stays = e.retryAt(now), e.chainStays()
	}
	return facts
}

// when is the one place that decides what the API says about an entry. names
// has the label and name of every entry by its ID.
func (f chainFacts) when(entry queueEntry, names map[string]string) queueWhen {
	var opens *time.Time
	if !f.open {
		opens = optionalTime(f.opens)
	}
	after := make([]string, 0, len(entry.After)+len(entry.AfterSteps))
	for _, parent := range entry.After {
		after = append(after, names[parent])
	}
	if hold := linkHoldOf(entry, f.steps); hold.issue != "" {
		ref := entry.AfterSteps[hold.at]
		return queueWhen{Code: "blocked", Issue: hold.issue, Step: &ref, Retry: f.steps[ref].retry, Reason: hold.reason}
	}
	for _, ref := range entry.AfterSteps {
		if link := f.steps[ref].as(entry.RequiresSuccess); !link.met && link.status != "failed" {
			after = append(after, ref.Step)
		}
	}
	switch {
	case f.stays[entry.ID] != "":
		return queueWhen{Code: "blocked", Issue: f.stays[entry.ID]}
	case f.fault, !f.open && opens == nil:
		return queueWhen{Code: "none"}
	case len(after) > 0:
		return queueWhen{Code: "after", At: opens, After: after}
	case !f.open:
		return queueWhen{Code: "hours", At: opens}
	case !f.retry.IsZero():
		return queueWhen{Code: "retry", At: optionalTime(f.retry)}
	}
	if f.taken[entry.ID] { // q is older than the run: it does not wait behind itself
		return queueWhen{Code: "next"}
	}
	return queueWhen{Code: "next", Behind: f.behind}
}
