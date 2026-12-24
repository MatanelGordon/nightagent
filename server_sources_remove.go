package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type sourceDeleteInput struct {
	Queued        string `json:"queued"`
	QueueRevision string `json:"queue_revision"`
}

type detachedRun struct {
	original *run
	copy     *run
	backup   []byte
}

func (e *engine) removeSource(w http.ResponseWriter, req *http.Request, previous, id string, input sourceDeleteInput) {
	sourceChangeMu.Lock()
	defer sourceChangeMu.Unlock()

	e.mu.Lock()
	if strings.Trim(sourcesETag(e.pending), `"`) != previous {
		e.mu.Unlock()
		respondError(w, req, newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The sources changed elsewhere. Read them again and merge your changes."))
		return
	}
	pending, active := e.pending, e.s
	if _, exists := pending.sourceNamed(id); !exists {
		e.mu.Unlock()
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This source does not exist."))
		return
	}
	items := cloneSourceMaps(pending.storedSources)
	index, _ := storedSource(items, id)
	if index < 0 {
		e.mu.Unlock()
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This source does not exist."))
		return
	}
	queueBefore := cloneQueue(e.queue)
	var queuedIDs []string
	for _, entry := range queueBefore.Entries {
		if entry.Source == id {
			queuedIDs = append(queuedIDs, entry.ID)
		}
	}
	if input.Queued != "" && input.Queued != "keep" && input.Queued != "drop" {
		e.mu.Unlock()
		respondError(w, req, invalidRequest("queued must be keep or drop."))
		return
	}
	if len(queuedIDs) > 0 && input.Queued == "" {
		e.mu.Unlock()
		respondError(w, req, newScheduleError(http.StatusConflict, "queued_prompts", "Choose whether queued prompts from this source should stay or be removed."))
		return
	}
	if len(queuedIDs) > 0 && input.QueueRevision != queueBefore.Revision {
		e.mu.Unlock()
		respondError(w, req, newScheduleError(http.StatusPreconditionFailed, "queue_changed", "The queue changed. Read it again and choose again."))
		return
	}
	runs, err := e.detachedRunsLocked(id)
	e.mu.Unlock()
	if err != nil {
		respondError(w, req, err)
		return
	}
	if err = readDetachedRunBackups(e, runs); err != nil {
		respondError(w, req, err)
		return
	}

	items = append(items[:index], items[index+1:]...)
	next, err := effectiveWith(pending.file, pending.stored, pending.contextSet, items)
	if err != nil {
		respondError(w, req, invalidRequest(err.Error()))
		return
	}
	runtime, err := effectiveWith(active.file, active.stored, active.contextSet, items)
	if err != nil {
		respondError(w, req, invalidRequest(err.Error()))
		return
	}
	if err = prepareSourceClients(runtime); err != nil {
		respondError(w, req, err)
		return
	}
	queueAfter := removalQueue(queueBefore, id, input.Queued)
	settingsBackup, settingsExisted, err := readSettingsBackup(pending.file)
	if err != nil {
		respondError(w, req, err)
		return
	}
	queueBackup, queueExisted, err := readSettingsBackup(queuePath(active))
	if err != nil {
		respondError(w, req, err)
		return
	}
	detachedBefore := queueDetachedSnapshot(active)
	if input.Queued == "keep" {
		queueDetachedMark(active, queuedIDs)
	}
	if err = writeSettingsFile(pending.file, sourceDiskConfig(pending), items); err == nil && queueAfter.Revision != queueBefore.Revision {
		err = writeQueue(active, queueAfter)
	}
	if err == nil {
		err = writeDetachedRuns(e, runs)
	}
	if err == nil {
		e.mu.Lock()
		err = e.reopenSources(runtime)
		if err != nil {
			e.mu.Unlock()
		}
	}
	if err != nil {
		err = rollbackSourceRemoval(e, pending.file, settingsBackup, settingsExisted, queueBackup, queueExisted, runs, err)
		queueDetachedRestore(active, detachedBefore)
		respondError(w, req, err)
		return
	}

	e.queue = queueAfter
	for _, changed := range runs {
		for i, copied := range changed.copy.Steps {
			if copied.Detached {
				changed.original.Steps[i].Detached = true
			}
		}
	}
	changes := sourceSettingChanges(pending, next)
	e.s, e.pending = runtime, next
	events.configure(runtime)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, false), fields{"changes": changes, "restart_required": false})
	}
	e.notify()
	tag := sourcesETag(next)
	w.Header().Set("ETag", tag)
	e.mu.Unlock()
	if input.Queued == "drop" {
		for _, entryID := range queuedIDs {
			removeQueueAPIPath(active, filepath.Join(queueDir(active), entryID), entryID)
		}
	}
	respond(w, map[string]any{"ok": true, "etag": tag})
}

func removalQueue(before *queueState, sourceID, choice string) *queueState {
	next := cloneQueue(before)
	changed := false
	for _, entry := range before.Entries {
		if entry.Source != sourceID {
			continue
		}
		changed = true
		if choice == "drop" {
			next = queueWithout(next, entry.ID)
		}
	}
	if changed && choice == "keep" {
		next.Revision = newQueueRevision()
	}
	return next
}

func (e *engine) detachedRunsLocked(sourceID string) ([]detachedRun, error) {
	var result []detachedRun
	for _, current := range e.runs {
		if !current.Finished.IsZero() {
			continue
		}
		encoded, err := json.Marshal(current)
		if err != nil {
			return nil, err
		}
		var copied run
		if err = json.Unmarshal(encoded, &copied); err != nil {
			return nil, err
		}
		changed := false
		for _, step := range copied.Steps {
			if step.Source == sourceID {
				step.Detached, changed = true, true
			}
		}
		if !changed {
			continue
		}
		result = append(result, detachedRun{original: current, copy: &copied})
	}
	return result, nil
}

func readDetachedRunBackups(e *engine, runs []detachedRun) error {
	for i := range runs {
		backup, err := os.ReadFile(e.statePath(runs[i].original.ID))
		if err != nil {
			return err
		}
		runs[i].backup = backup
	}
	return nil
}

func writeDetachedRuns(e *engine, runs []detachedRun) error {
	for _, changed := range runs {
		b, err := json.MarshalIndent(changed.copy, "", "  ")
		if err == nil {
			err = atomic(e.statePath(changed.copy.ID), b, 0600)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func rollbackSourceRemoval(e *engine, settingsPath string, settings []byte, settingsExisted bool, queue []byte, queueExisted bool, runs []detachedRun, cause error) error {
	err := restoreSettingsBackup(settingsPath, settings, settingsExisted, cause)
	err = restoreRemovalFile(queuePath(e.s), queue, queueExisted, err)
	for _, changed := range runs {
		err = restoreRemovalFile(e.statePath(changed.original.ID), changed.backup, true, err)
	}
	return err
}

func restoreRemovalFile(path string, backup []byte, existed bool, cause error) error {
	var err error
	if existed {
		err = atomic(path, backup, 0600)
	} else {
		err = os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	}
	return errors.Join(cause, err)
}
