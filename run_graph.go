package main

import (
	"errors"
	"fmt"
	"slices"
)

var errQueueGraph = errors.New("invalid queue graph")

// runParents gives, for each step, the indexes of the steps it waits for.
// A run with no explicit links is from an earlier release (or recurring), so
// its steps wait for the previous step of the same chain.
func runParents(r *run) [][]int {
	parents := make([][]int, len(r.Steps))
	explicit := false
	byName := map[string]int{}
	for i, step := range r.Steps {
		explicit = explicit || len(step.After) > 0
		byName[step.Name] = i
	}
	if explicit {
		for i, step := range r.Steps {
			for _, name := range step.After {
				if parent, ok := byName[name]; ok {
					parents[i] = append(parents[i], parent)
				}
			}
		}
		return parents
	}
	previous := map[string]int{}
	seen := map[string]bool{}
	for i, step := range r.Steps {
		if seen[step.Chain] {
			parents[i] = []int{previous[step.Chain]}
		}
		seen[step.Chain], previous[step.Chain] = true, i
	}
	return parents
}

func runAncestors(r *run, at int) []int {
	parents := runParents(r)
	want := map[int]bool{}
	var add func(int)
	add = func(i int) {
		for _, parent := range parents[i] {
			if !want[parent] {
				want[parent] = true
				add(parent)
			}
		}
	}
	add(at)
	var result []int
	for i := range r.Steps {
		if want[i] {
			result = append(result, i)
		}
	}
	return result
}

func runDescendants(r *run, at int) []int {
	parents := runParents(r)
	want := map[int]bool{at: true}
	for i := range r.Steps {
		if i == at {
			continue
		}
		for _, parent := range parents[i] {
			if want[parent] {
				want[i] = true
				break
			}
		}
	}
	var result []int
	for i := range r.Steps {
		if i != at && want[i] {
			result = append(result, i)
		}
	}
	return result
}

// orderPrompts returns a stable topological order. Roots and newly ready
// prompts retain their first appearance, which also retains chain order.
func orderPrompts(items []prompt) ([]prompt, error) {
	byName := map[string]int{}
	for i, item := range items {
		if _, exists := byName[item.Name]; exists {
			return nil, fmt.Errorf("%w: duplicate prompt %s", errQueueGraph, item.Name)
		}
		byName[item.Name] = i
	}
	indegree := make([]int, len(items))
	children := make([][]int, len(items))
	for i, item := range items {
		seen := map[string]bool{}
		for _, name := range item.After {
			parent, ok := byName[name]
			if !ok {
				return nil, fmt.Errorf("%w: %s waits for unknown prompt %s", errQueueGraph, item.Name, name)
			}
			if parent == i || seen[name] {
				return nil, fmt.Errorf("%w: invalid parent %s of %s", errQueueGraph, name, item.Name)
			}
			seen[name] = true
			indegree[i]++
			children[parent] = append(children[parent], i)
		}
	}
	ready := make([]int, 0, len(items))
	for i, n := range indegree {
		if n == 0 {
			ready = append(ready, i)
		}
	}
	var result []prompt
	for len(ready) > 0 {
		i := ready[0]
		ready = ready[1:]
		result = append(result, items[i])
		for _, child := range children[i] {
			indegree[child]--
			if indegree[child] == 0 {
				at, _ := slices.BinarySearch(ready, child)
				ready = slices.Insert(ready, at, child)
			}
		}
	}
	if len(result) != len(items) {
		return nil, fmt.Errorf("%w: cycle", errQueueGraph)
	}
	return result, nil
}
