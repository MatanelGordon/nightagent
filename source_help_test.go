package main

import "testing"

func withSources(t *testing.T, s *settings, items ...source) *engine {
	t.Helper()
	e := idleEngine(t, s)
	current := e.currentSources()
	next := &sourceSet{list: append([]source(nil), current.list...), byID: map[string]source{}}
	for id, item := range current.byID {
		next.byID[id] = item
	}
	for _, item := range items {
		id := item.Config().ID
		if earlier := next.byID[id]; earlier != nil {
			for i := range next.list {
				if next.list[i].Config().ID == id {
					next.list[i] = item
				}
			}
		} else {
			next.list = append(next.list, item)
		}
		next.byID[id] = item
	}
	e.sources.Store(next)
	return e
}
