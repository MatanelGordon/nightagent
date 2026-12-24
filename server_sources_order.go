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

func orderStoredSources(s *settings, items []map[string]any, ids []string) ([]map[string]any, error) {
	byID := make(map[string]map[string]any, len(items))
	var defaults []map[string]any
	for _, item := range items {
		id, _ := item["id"].(string)
		if id == defaultSourceID {
			defaults = append(defaults, cloneSourceMap(item))
			continue
		}
		byID[id] = item
	}
	if len(byID) > 100 {
		return nil, newScheduleError(http.StatusBadRequest, "too_many_sources", "At most 100 sources can be ordered.")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == defaultSourceID || seen[id] || byID[id] == nil {
			return nil, invalidSourceOrder()
		}
		seen[id] = true
	}
	if len(seen) != len(byID) {
		return nil, invalidSourceOrder()
	}
	result := append([]map[string]any(nil), defaults...)
	for i, id := range ids {
		raw := cloneSourceMap(byID[id])
		priority := 100 - i
		if s.sourceEnv[id+".priority"] != "" {
			config, _ := s.sourceNamed(id)
			if config.Priority != priority {
				return nil, newScheduleError(http.StatusConflict, "order_locked", "An environment-locked priority prevents this order.")
			}
		} else {
			raw["priority"] = priority
		}
		result = append(result, raw)
	}
	return result, nil
}

func invalidSourceOrder() *scheduleError {
	return newScheduleError(http.StatusBadRequest, "invalid_order", "List every non-default source exactly once.")
}
