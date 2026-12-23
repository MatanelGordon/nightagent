package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const maxImportedLeft = 20

func (e *engine) queueImportOnce(now time.Time) {
	marker := filepath.Join(queueDir(e.s), "imported")
	if _, err := os.Stat(marker); err == nil || !errors.Is(err, os.ErrNotExist) || e.queueFault != nil {
		return
	}
	if len(e.runs) > 0 {
		if _, _, err := e.queueImport("", "upgrade", "upgrade", now); err != nil {
			return
		}
	}
	_ = atomic(marker, []byte(now.UTC().Format(time.RFC3339)), 0600)
}

func (e *engine) queueImport(sourceID, from, why string, now time.Time) (added []queueEntry, left []string, err error) {
	if sourceID != "" {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", "This source does not exist.")
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	items, err := scanPrompts(s, s.folder("inbox"))
	if err != nil {
		return nil, nil, err
	}
	badChains := map[string]bool{}
	for _, item := range items {
		if !item.Ignored && item.Issue != "" {
			badChains[item.Chain] = true
		}
	}
	var runnable []prompt
	for _, item := range items {
		if item.Ignored {
			continue
		}
		item.Source, item.File = sourceID, item.Name
		if badChains[item.Chain] {
			left = append(left, item.Name)
			continue
		}
		runnable = append(runnable, item)
	}
	if why == "api" && len(left) > 0 {
		issue := newScheduleError(http.StatusUnprocessableEntity, "invalid_prompt", "One or more waiting prompts cannot run, so nothing was imported.")
		issue.Fields = map[string]string{}
		for _, name := range left {
			issue.Fields[name] = "This prompt or another prompt in its chain has an issue."
		}
		return nil, left, issue
	}

	for {
		e.mu.Lock()
		if e.queueFault != nil {
			err := e.queueFault
			e.mu.Unlock()
			return nil, left, err
		}
		revision := e.queue.Revision
		var pending []prompt
		for _, item := range runnable {
			if !e.queueHolds(sourceID, item.File, digest(item.Raw)) {
				pending = append(pending, item)
			}
		}
		next, entries := queueFromNames(e.queue, pending, from)
		for i := range entries {
			entries[i].Added = now.UTC()
			for j := range next.Entries {
				if next.Entries[j].ID == entries[i].ID {
					next.Entries[j].Added = entries[i].Added
				}
			}
		}
		e.mu.Unlock()
		if len(entries) == 0 {
			return nil, left, nil
		}
		staged := map[string]string{}
		for i, entry := range entries {
			staged[entry.ID], err = queueStage(s, pending[i].Raw)
			if err != nil {
				for _, path := range staged {
					_ = os.RemoveAll(path)
				}
				return nil, left, err
			}
		}
		e.mu.Lock()
		if e.queue.Revision != revision {
			e.mu.Unlock()
			for _, path := range staged {
				_ = os.RemoveAll(path)
			}
			continue
		}
		err = e.queueCommit(next, staged)
		e.mu.Unlock()
		if err != nil {
			for _, path := range staged {
				_ = os.RemoveAll(path)
			}
			return nil, left, err
		}
		added = entries
		chains := map[string]bool{}
		for _, entry := range added {
			chains[entry.Chain] = true
		}
		data := fields{"why": why, "entries": len(added), "chains": len(chains)}
		if len(left) > 0 {
			data["left"] = slices.Clone(left[:min(len(left), maxImportedLeft)])
		}
		events.emit(queueImported, where{}, fmt.Sprintf("%d waiting prompts were imported into %d queue chains", len(added), len(chains)), data)
		return added, left, nil
	}
}

func queueFromNames(q *queueState, items []prompt, from string) (*queueState, []queueEntry) {
	next := cloneQueue(q)
	usedNames, usedChains := map[string]bool{}, map[string]bool{}
	for _, entry := range next.Entries {
		usedNames[foldedName(entry.Name)], usedChains[entry.Chain] = true, true
	}
	chains, previous := map[string]string{}, map[string]string{}
	var added []queueEntry
	for _, item := range items {
		chain, ok := chains[item.Chain]
		if !ok {
			chain = item.Chain
			if chain == "default" || usedChains[chain] {
				chain = queueNewChain(&queueState{Chains: mapKeysInOrder(usedChains)})
			}
			chains[item.Chain], usedChains[chain] = chain, true
		}
		name := freePromptName(item.Name, usedNames)
		usedNames[foldedName(name)] = true
		entry := queueEntry{
			ID: newQueueEntryID(next), Name: name, Chain: chain, Title: promptTitle(item.Raw),
			Digest: digest(item.Raw), Bytes: int64(len(item.Raw)), Added: time.Now().UTC(),
			From: from, Source: item.Source, File: item.File, RerunOf: item.RerunOf,
		}
		if parent := previous[item.Chain]; parent != "" {
			entry.After = []string{parent}
		}
		var err error
		next, err = queueWith(next, entry)
		if err != nil {
			panic(err)
		}
		previous[item.Chain] = entry.ID
		added = append(added, entry)
	}
	return next, added
}

func newQueueEntryID(q *queueState) string {
	used := map[string]bool{}
	for _, entry := range q.Entries {
		used[entry.ID] = true
	}
	for {
		id := newQueueRevision()
		if !used[id] {
			return id
		}
	}
}
