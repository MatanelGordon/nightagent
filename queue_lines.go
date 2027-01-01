package main

import (
	"fmt"
	"maps"
	"slices"
)

// The lines of the chain. A letter is one path: each of its prompts but the
// first waits for the one before it there. Several prompts can wait for the
// same one. The first of them carries its letter on, and every other one
// starts a letter of its own, so two of them never share a letter and the
// {branch} that comes with it.

// queueOrder gives the places of the prompts of q, each behind those it waits
// for and else as they stand. It leaves out those in or behind a circle, which
// queueCheck refuses.
func queueOrder(q *queueState) []int {
	places := make(map[string]int, len(q.Entries))
	for i, entry := range q.Entries {
		places[entry.ID] = i
	}
	waits, followers := make([]int, len(q.Entries)), make([][]int, len(q.Entries))
	for i, entry := range q.Entries {
		for _, parent := range entry.After {
			if at, known := places[parent]; known {
				waits[i]++
				followers[at] = append(followers[at], i)
			}
		}
	}
	var ready []int
	for i, n := range waits {
		if n == 0 {
			ready = append(ready, i)
		}
	}
	order := make([]int, 0, len(q.Entries))
	for len(ready) > 0 {
		i := ready[0]
		ready, order = ready[1:], append(order, i)
		for _, follower := range followers[i] {
			if waits[follower]--; waits[follower] == 0 {
				at, _ := slices.BinarySearch(ready, follower)
				ready = slices.Insert(ready, at, follower)
			}
		}
	}
	return order
}

// queueCheckLinks refuses a prompt that waits for an unknown one, for itself or
// twice for the same one, a circle, and a letter that is not one path.
func queueCheckLinks(q *queueState) error {
	known := make(map[string]bool, len(q.Entries))
	for _, entry := range q.Entries {
		known[entry.ID] = true
	}
	for _, entry := range q.Entries {
		for at, parent := range entry.After {
			if !known[parent] || parent == entry.ID || slices.Index(entry.After, parent) != at {
				return fmt.Errorf("entry %s has an invalid parent %q", entry.ID, parent)
			}
		}
	}
	order := queueOrder(q)
	if len(order) != len(q.Entries) {
		for i, entry := range q.Entries {
			if !slices.Contains(order, i) {
				return fmt.Errorf("queue graph has a cycle at %s", entry.ID)
			}
		}
	}
	before := map[string]string{}
	for _, i := range order {
		entry := q.Entries[i]
		if other := before[entry.Chain]; other != "" && !slices.Contains(entry.After, other) {
			return fmt.Errorf("entries %s and %s are on chain %q, but neither waits for the other", other, entry.ID, entry.Chain)
		}
		before[entry.Chain] = entry.ID
	}
	return nil
}

// queueNumbers counts the prompts of each line. The first one of a line starts
// at its Number when it carries on a line of a run, and else behind the highest
// number of those it waits for.
func queueNumbers(q *queueState) map[string]int {
	numbers, last := map[string]int{}, map[string]int{}
	for _, i := range queueOrder(q) {
		entry := q.Entries[i]
		number := last[entry.Chain] + 1
		switch {
		case number > 1:
		case entry.Number > 0:
			number = entry.Number
		default:
			for _, parent := range entry.After {
				number = max(number, numbers[parent]+1)
			}
		}
		numbers[entry.ID], last[entry.Chain] = number, number
	}
	return numbers
}

// queueLineFor is the letter of a new prompt behind after: prefer, when one of
// them ends that line, else that of the first in the order of the queue that
// ends its line, else a new one.
func queueLineFor(q *queueState, after []string, prefer string) string {
	chains, goesOn := map[string]string{}, map[string]bool{}
	for _, entry := range q.Entries {
		chains[entry.ID] = entry.Chain
	}
	for _, entry := range q.Entries {
		for _, parent := range entry.After {
			goesOn[parent] = goesOn[parent] || chains[parent] == entry.Chain
		}
	}
	first := ""
	for _, entry := range q.Entries {
		if !slices.Contains(after, entry.ID) || goesOn[entry.ID] {
			continue
		}
		if entry.Chain == prefer {
			return prefer
		}
		if first == "" {
			first = entry.Chain
		}
	}
	if first == "" {
		return queueNewChain(q)
	}
	return first
}

// queueBehind gives every prompt of q that the prompts ids wait for, directly
// or through others, with ids themselves, and the steps of runs they wait for.
func queueBehind(q *queueState, ids []string) (prompts map[string]bool, steps map[stepRef]bool) {
	byID := make(map[string]queueEntry, len(q.Entries))
	for _, entry := range q.Entries {
		byID[entry.ID] = entry
	}
	prompts, steps = map[string]bool{}, map[stepRef]bool{}
	for next := slices.Clone(ids); len(next) > 0; {
		id := next[0]
		next = next[1:]
		if prompts[id] {
			continue
		}
		prompts[id] = true
		for _, ref := range byID[id].AfterSteps {
			steps[ref] = true
		}
		next = append(next, byID[id].After...)
	}
	return prompts, steps
}

// queueWithout is q without the prompts ids. What waited for one of them waits
// for what it waited for, in the chain and in runs, and the one behind it on
// its line takes its place there.
func queueWithout(q *queueState, ids ...string) *queueState {
	return queueWithoutSteps(q, func(stepRef) []stepRef { return nil }, ids...)
}

// queueWithoutSteps is queueWithout for a caller that knows the runs: before
// gives the steps that a step of a run waited for in its run.
func queueWithoutSteps(q *queueState, before func(stepRef) []stepRef, ids ...string) *queueState {
	next := cloneQueue(q)
	removed := false
	for _, id := range ids {
		removed = queueSplice(next, before, id) || removed
	}
	if removed {
		queueSettleLines(next)
		next.Revision = newQueueRevision()
	}
	return next
}

// queueSplice takes the prompt id out of next, which queueSettleLines must
// follow. It leaves out a link that another step of the same prompt implies, one
// it has or one it gets, so that a join gets none that nobody picked. A link it
// has stays.
func queueSplice(next *queueState, stepsBefore func(stepRef) []stepRef, id string) bool {
	at := slices.IndexFunc(next.Entries, func(entry queueEntry) bool { return entry.ID == id })
	if at < 0 {
		return false
	}
	// A new After replaces the old one, so this copy keeps the links as they were.
	before, gone := &queueState{Entries: slices.Clone(next.Entries)}, next.Entries[at]
	next.Entries = slices.Delete(next.Entries, at, at+1)
	chains := map[string]string{}
	for _, entry := range next.Entries {
		chains[entry.ID] = entry.Chain
	}
	for i := range next.Entries {
		entry := &next.Entries[i]
		at := slices.Index(entry.After, id)
		if at < 0 {
			continue
		}
		kept := slices.Delete(slices.Clone(entry.After), at, at+1)
		added := slices.DeleteFunc(slices.Clone(gone.After), func(parent string) bool {
			others := slices.DeleteFunc(slices.Clone(gone.After), func(other string) bool { return other == parent })
			prompts, _ := queueBehind(before, slices.Concat(kept, others))
			return prompts[parent]
		})
		_, steps := queueBehind(before, slices.Concat(kept, gone.After))
		implied := maps.Clone(steps)
		for _, ref := range slices.Concat(slices.Collect(maps.Keys(steps)), entry.AfterSteps, gone.AfterSteps) {
			for _, earlier := range stepsBefore(ref) {
				implied[earlier] = true
			}
		}
		entry.After = slices.Insert(kept, at, added...)
		for _, ref := range gone.AfterSteps {
			if !implied[ref] && !slices.Contains(entry.AfterSteps, ref) {
				entry.AfterSteps = append(entry.AfterSteps, ref)
			}
		}
		switch {
		case entry.Chain == gone.Chain && !slices.ContainsFunc(kept, func(parent string) bool { return chains[parent] == gone.Chain }):
			entry.Number = gone.Number
			if entry.Line == nil {
				entry.Line = gone.Line
			}
		case len(entry.After) == 0 && entry.Number == 0:
			entry.Number = gone.Number
		}
	}
	return true
}

// queueSettleLines makes every letter of next one path again and keeps only the
// letters in use. Each prompt goes on behind one it waits for: on its own
// letter if it can, else on the first line that nothing carries on. So a chain
// in which every prompt has one successor at most has no letter that starts
// behind another, and the release before several successors can read it. Of two
// prompts that start the same letter, the one that carries on a line of a run
// keeps it. The {branch} goes with the letter: a prompt that moves to the letter
// of the one before it takes its line of a run too, and no line of a run is on
// two letters. So two prompts that can run side by side never carry on the same.
func queueSettleLines(next *queueState) {
	order := queueOrder(next)
	chains, goesOn, behind := map[string]string{}, map[string]bool{}, map[string]string{}
	for _, entry := range next.Entries {
		chains[entry.ID] = entry.Chain
	}
	was := maps.Clone(chains)
	for _, ownLetter := range []bool{true, false} {
		for _, i := range order {
			entry := next.Entries[i]
			for _, parent := range entry.After {
				if behind[entry.ID] == "" && !goesOn[parent] && (!ownLetter || chains[parent] == entry.Chain) {
					behind[entry.ID], goesOn[parent] = parent, true
				}
			}
		}
	}
	used, again := map[string]bool{}, []int{}
	for _, ofRun := range []bool{true, false} {
		for _, i := range order {
			entry := next.Entries[i]
			switch {
			case behind[entry.ID] != "" || (entry.Line != nil) != ofRun:
			case used[entry.Chain]:
				again = append(again, i)
			default:
				used[entry.Chain] = true
			}
		}
	}
	for _, i := range again {
		chain := queueNewChain(next)
		next.Chains = append(next.Chains, chain)
		chains[next.Entries[i].ID], used[chain] = chain, true
	}
	letters := map[runLine]string{}
	for _, i := range order {
		entry := &next.Entries[i]
		if parent := behind[entry.ID]; parent != "" {
			if chains[entry.ID] = chains[parent]; was[parent] != entry.Chain {
				entry.Line = nil
			}
		}
		entry.Chain = chains[entry.ID]
		if entry.Line != nil {
			if letter := letters[*entry.Line]; letter != "" && letter != entry.Chain {
				entry.Line = nil
				continue
			}
			letters[*entry.Line] = entry.Chain
		}
	}
	next.Chains = slices.DeleteFunc(next.Chains, func(chain string) bool { return !used[chain] })
}
