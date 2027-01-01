package main

import "slices"

// selectedParents names the selected steps that step i of r waits for. Through
// a step that is not selected it waits for what that step waited for, as the
// queue splices the successors of an entry that is removed, so the steps keep
// the order they ran in. Such a step is left out when another one implies it.
func selectedParents(r *run, parents [][]int, i int, selected map[string]bool) []string {
	var found []int
	seen := map[int]bool{}
	var walk func(int)
	walk = func(step int) {
		for _, parent := range parents[step] {
			if seen[parent] {
				continue
			}
			seen[parent] = true
			if selected[r.Steps[parent].Name] {
				found = append(found, parent)
			} else {
				walk(parent)
			}
		}
	}
	walk(i)
	var names []string
	for _, parent := range found {
		implied := !slices.Contains(parents[i], parent) && slices.ContainsFunc(found, func(other int) bool {
			return slices.Contains(runAncestors(r, other), parent)
		})
		if !implied {
			names = append(names, r.Steps[parent].Name)
		}
	}
	return names
}
