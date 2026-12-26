package main

import "time"

// queueWhen says when a prompt of the chain starts, or what it waits for:
//
//	next     at the next tick, or right after the unfinished run Behind
//	after    after the prompts of the chain in After; At is set while their
//	         start waits for the working hours
//	hours    when the working hours open, At
//	retry    its start failed and is tried again at At
//	blocked  it cannot run, because of Issue
//	none     nothing starts it: no weekday is chosen, or NightAgent has a fault
type queueWhen struct {
	Code   string     `json:"code"`
	At     *time.Time `json:"at,omitempty"`
	Behind string     `json:"behind,omitempty"`
	After  []string   `json:"after,omitempty"`
	Issue  string     `json:"issue,omitempty"`
}

// chainFacts is what decides when the prompts of the chain start, as the
// engine knows it at one moment.
type chainFacts struct {
	open   bool              // the working hours are open
	opens  time.Time         // when they open next, or zero without a weekday
	fault  bool              // nothing starts until a restart
	behind string            // the unfinished run that the chain waits behind
	retry  time.Time         // when a start that failed is tried again, or zero
	stays  map[string]string // the entries that a start left in the chain (chainState)
}

// chainFacts are the facts for the chain as q has it. A chain that differs
// from the engine's own, as in a dry run, has no failed start and no entry that
// a start left behind. It takes e.mu.
func (e *engine) chainFacts(q *queueState, now time.Time) chainFacts {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, open := e.s.hoursAt(now)
	facts := chainFacts{open: open, opens: e.s.next(now), fault: e.fault != nil}
	if owner := e.slotOwner(); owner != nil {
		facts.behind = owner.ID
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
	switch {
	case f.stays[entry.ID] != "":
		return queueWhen{Code: "blocked", Issue: f.stays[entry.ID]}
	case f.fault, !f.open && opens == nil:
		return queueWhen{Code: "none"}
	case len(entry.After) > 0:
		after := make([]string, 0, len(entry.After))
		for _, parent := range entry.After {
			after = append(after, names[parent])
		}
		return queueWhen{Code: "after", At: opens, After: after}
	case !f.open:
		return queueWhen{Code: "hours", At: opens}
	case !f.retry.IsZero():
		return queueWhen{Code: "retry", At: optionalTime(f.retry)}
	}
	return queueWhen{Code: "next", Behind: f.behind}
}
