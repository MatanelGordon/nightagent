package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

type sourceDeleteInput struct {
	Queued        string `json:"queued"`
	QueueRevision string `json:"queue_revision"`
}

// removeSource removes a source from the settings, and drops or detaches its
// queued prompts. It opens the other clients without e.mu, and then computes
// the queue and the runs from their state under e.mu and saves them there.
func (e *engine) removeSource(w http.ResponseWriter, req *http.Request, previous, id string, input sourceDeleteInput) {
	pending, active, err := e.sourceSettings(previous)
	if err != nil {
		respondError(w, req, err)
		return
	}
	items := cloneSourceMaps(pending.storedSources)
	index, _ := storedSource(items, id)
	if index < 0 {
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This source does not exist."))
		return
	}
	if input.Queued != "" && input.Queued != "keep" && input.Queued != "drop" {
		respondError(w, req, invalidRequest("queued must be keep or drop."))
		return
	}
	e.mu.Lock()
	_, _, err = e.queueWithoutSource(id, input)
	e.mu.Unlock()
	if err != nil {
		respondError(w, req, err)
		return
	}
	update, err := newSourceUpdate(pending, active, append(items[:index], items[index+1:]...))
	if err == nil {
		err = prepareSourceClients(update.runtime)
	}
	if err != nil {
		respondError(w, req, err)
		return
	}

	e.mu.Lock()
	next, dropped, err := e.queueWithoutSource(id, input)
	if err == nil {
		err = e.saveRemoval(update, id, input.Queued, next)
	}
	e.mu.Unlock()
	if err != nil {
		respondError(w, req, err)
		return
	}
	for _, entry := range dropped {
		events.emit(queueRemoved, where{}, entry.Name+" was removed from the chain", fields{"entry": entry.ID, "file": entry.Name, "spliced": len(entry.After)})
		removeQueueAPIPath(active, filepath.Join(queueDir(active), entry.ID), entry.ID)
	}
	tag := sourcesETag(update.next)
	w.Header().Set("ETag", tag)
	respond(w, map[string]any{"ok": true, "etag": tag})
}

// saveRemoval writes a removal with its note around it. The note stays only when
// a failed removal could not be undone: then the next start finishes it. The
// caller holds e.mu.
func (e *engine) saveRemoval(update *sourceUpdate, id, queued string, next *queueState) error {
	s := e.s
	if err := writeRemoval(s, sourceRemoval{Source: id, Queued: queued, QueueRevision: e.queue.Revision}); err != nil {
		return errors.Join(err, deleteRemoval(s))
	}
	removalStep("intent")
	err := e.saveSources(update, func() (func() error, error) {
		removalStep("settings")
		return e.releaseSource(id, next)
	})
	if errors.Is(err, errSourcesNotRestored) {
		return err
	}
	removalStep("clients")
	noteErr := deleteRemoval(s)
	if err == nil {
		// The removal is complete. A note that stays does nothing at the next start:
		// the queue has another revision and the runs are detached.
		return nil
	}
	return errors.Join(err, noteErr)
}

// queueWithoutSource is the queue after the removal of source id, and the
// entries that it no longer holds. The queue itself is returned when nothing
// from the source is queued. The caller holds e.mu.
func (e *engine) queueWithoutSource(id string, input sourceDeleteInput) (next *queueState, dropped []queueEntry, err error) {
	if e.queueFault != nil {
		return nil, nil, queueUnavailableError(e.queueFault)
	}
	var queued []queueEntry
	for _, entry := range e.queue.Entries {
		if entry.Source == id {
			queued = append(queued, entry)
		}
	}
	switch {
	case len(queued) == 0:
		return e.queue, nil, nil
	case input.Queued == "":
		return nil, nil, newScheduleError(http.StatusConflict, "queued_prompts", "Choose whether the prompts of the chain from this source should stay or be removed.")
	case input.QueueRevision != e.queue.Revision:
		return nil, nil, newScheduleError(http.StatusPreconditionFailed, "queue_changed", "The chain changed. Read it again and choose again.")
	case input.Queued == "drop":
		next = e.queue
		for _, entry := range queued {
			next = queueWithoutSteps(next, e.stepsBefore, entry.ID)
		}
		return next, queued, nil
	}
	next = cloneQueue(e.queue)
	for i := range next.Entries {
		if next.Entries[i].Source == id {
			next.Entries[i].Detached = true
		}
	}
	next.Revision = newQueueRevision()
	return next, nil, nil
}

// releaseSource saves next as the queue and detaches the steps of unfinished
// runs from source id. undo puts back the files and the state, also after an
// error. The caller holds e.mu until undo is no longer needed.
func (e *engine) releaseSource(id string, next *queueState) (undo func() error, err error) {
	var undone []func() error
	undo = func() error {
		var errs []error
		for i := len(undone) - 1; i >= 0; i-- {
			errs = append(errs, undone[i]())
		}
		return errors.Join(errs...)
	}
	if before := e.queue; next != before {
		path := queuePath(e.s)
		backup, err := os.ReadFile(path)
		if err != nil {
			return undo, err
		}
		undone = append(undone, func() error {
			e.queue = before
			if err := restoreLocalFile(path, backup); err != nil {
				// The file may hold the other queue, so nothing starts from it.
				e.queueFault = err
				return fmt.Errorf("restore queue: %w", err)
			}
			return nil
		})
		if err = writeQueue(e.s, next); err != nil {
			e.noteQueueSave("remove", err)
			return undo, err
		}
		e.queue = next
		removalStep("queue")
	}
	for _, r := range e.runs {
		steps := attachedSteps(r, id)
		if len(steps) == 0 {
			continue
		}
		path := e.statePath(r.ID)
		backup, err := os.ReadFile(path)
		if err != nil {
			return undo, err
		}
		undone = append(undone, func() error {
			for _, step := range steps {
				step.Detached = false
			}
			if err := restoreLocalFile(path, backup); err != nil {
				return fmt.Errorf("restore run %s: %w", r.ID, err)
			}
			return nil
		})
		for _, step := range steps {
			step.Detached = true
		}
		b, err := json.MarshalIndent(r, "", "  ")
		if err == nil {
			err = atomic(path, b, 0600)
		}
		if err != nil {
			return undo, err
		}
		removalStep("run")
	}
	return undo, nil
}
