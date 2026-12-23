package main

// selectedParents names the selected steps that step i of r waits for. Through
// a step that is not selected it waits for what that step waited for, as the
// queue splices the successor of an entry that is removed, so the steps keep
// the order they ran in.
func selectedParents(r *run, parents [][]int, i int, selected map[string]bool) []string {
	var names []string
	seen := map[int]bool{}
	var walk func(int)
	walk = func(step int) {
		for _, parent := range parents[step] {
			if seen[parent] {
				continue
			}
			seen[parent] = true
			if selected[r.Steps[parent].Name] {
				names = append(names, r.Steps[parent].Name)
			} else {
				walk(parent)
			}
		}
	}
	walk(i)
	return names
}

// queueHistoryChain is the queue chain of a step scheduled again with the
// parents after: a new chain when it waits for none, else lane, the chain that
// the earlier steps of its own chain took, when a parent is on it, else the
// chain of its first parent in queue order.
func queueHistoryChain(q *queueState, after []string, lane string) string {
	if len(after) == 0 {
		return queueNewChain(q)
	}
	parents, first := map[string]bool{}, ""
	for _, id := range after {
		parents[id] = true
	}
	for _, entry := range q.Entries {
		if !parents[entry.ID] {
			continue
		}
		if entry.Chain == lane {
			return lane
		}
		if first == "" {
			first = entry.Chain
		}
	}
	return first
}
