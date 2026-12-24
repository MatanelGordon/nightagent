package main

import (
	"net/http"
	"sort"
)

const allSourcesSelection = "*"

func (e *engine) reorderSources(w http.ResponseWriter, req *http.Request) {
	previous, err := requiredTag(req)
	if err != nil {
		respondError(w, req, err)
		return
	}
	var input struct {
		IDs []string `json:"ids"`
	}
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	e.changeSources(w, req, previous, nil, func(s *settings, items []map[string]any) ([]map[string]any, string, error) {
		ordered, err := orderStoredSources(s, items, input.IDs)
		if err != nil {
			return nil, "", err
		}
		return ordered, allSourcesSelection, nil
	}, http.StatusOK)
}

func orderedSourceIDs(s *settings) []string {
	items := s.sourceList()
	sort.Slice(items, func(i, j int) bool {
		if items[i].Priority != items[j].Priority {
			return items[i].Priority > items[j].Priority
		}
		return items[i].ID < items[j].ID
	})
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.ID != defaultSourceID {
			ids = append(ids, item.ID)
		}
	}
	return ids
}

// orderStoredSources gives the sources descending priorities in the order of
// ids. The list keeps its own order, because by-name runs follow it.
func orderStoredSources(s *settings, items []map[string]any, ids []string) ([]map[string]any, error) {
	known := map[string]bool{}
	for _, item := range items {
		if id, _ := item["id"].(string); id != defaultSourceID {
			known[id] = true
		}
	}
	if len(known) > 100 {
		return nil, newScheduleError(http.StatusBadRequest, "too_many_sources", "At most 100 sources can be ordered.")
	}
	priorities := map[string]int{}
	for i, id := range ids {
		if _, seen := priorities[id]; seen || !known[id] {
			return nil, invalidSourceOrder()
		}
		priorities[id] = 100 - i
	}
	if len(priorities) != len(known) {
		return nil, invalidSourceOrder()
	}
	result := cloneSourceMaps(items)
	for _, item := range result {
		id, _ := item["id"].(string)
		priority, ordered := priorities[id]
		if !ordered {
			continue
		}
		if s.sourceEnv[id+".priority"] == "" {
			item["priority"] = priority
		} else if config, _ := s.sourceNamed(id); config.Priority != priority {
			return nil, newScheduleError(http.StatusConflict, "order_locked", "An environment-locked priority prevents this order.")
		}
	}
	return result, nil
}

func invalidSourceOrder() *scheduleError {
	return newScheduleError(http.StatusBadRequest, "invalid_order", "List every non-default source exactly once.")
}
