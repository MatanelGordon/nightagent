package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"regexp"
)

// queueDraft is a waiting file that a queued prompt became again.
type queueDraft struct {
	Source string `json:"source"`
	Name   string `json:"name"`
}

// queueDrafts moves every queued prompt to the drafts, all or none. The files
// are read and written without e.mu, so the queue must still be the same when
// it is emptied; otherwise the drafts that were written are taken back.
func (e *engine) queueDrafts(w http.ResponseWriter, r *http.Request, _ string) (any, int, error) {
	var input struct{}
	if err := readScheduleBody(w, r, &input); err != nil {
		return nil, 0, err
	}
	tag, err := queueOptionalTag(r)
	if err != nil {
		return nil, 0, err
	}
	e.mu.Lock()
	q, s := cloneQueue(e.queue), e.s
	e.mu.Unlock()
	if err = queueCheckTag(q, tag); err != nil {
		return nil, 0, err
	}
	drafts, written, retained, err := e.writeDrafts(r.Context(), s, q)
	ids := make([]string, len(q.Entries))
	for i, entry := range q.Entries {
		ids[i] = entry.ID
	}

	// A waiting edit does not change the queue revision. Check the originals
	// again after the last copy, and keep edits out until the queue is saved.
	e.draftMu.Lock()
	if err == nil && len(retained) > 0 {
		var own map[string]bool
		own, err = e.ownWaitingFiles(r.Context(), s, retained)
		if err == nil && len(own) != len(retained) {
			err = waitingChanged()
		}
	}
	e.mu.Lock()
	var folders []string
	if e.queueFault != nil {
		err = queueUnavailableError(e.queueFault)
	} else if changed := queueCheckTag(e.queue, q.Revision); changed != nil {
		err = changed // Also when a start took the copies that could not be read.
	} else if err == nil && e.s != s {
		err = waitingChanged()
	} else if err == nil && len(ids) > 0 {
		folders, err = e.queueDrop(ids)
	}
	next := cloneQueue(e.queue)
	e.mu.Unlock()

	// An unsynced queue.json can be the emptied one after a power loss, and then
	// the drafts are all there is.
	if err != nil && !errors.Is(err, errUnsynced) {
		e.takeBackDrafts(written)
		e.draftMu.Unlock()
		return nil, 0, err
	}
	e.draftMu.Unlock()
	for _, draft := range written {
		events.emit(promptSaved, where{}, "The prompt "+draft.Name+" was saved", fields{"file": draft.Name, "created": true, "bytes": draft.Size})
	}
	if err != nil {
		return nil, 0, err
	}
	for i, folder := range folders {
		removeQueueAPIPath(s, folder, ids[i])
	}
	queueSetTag(w, next)
	answer := map[string]any{"drafts": drafts, "queue": e.queueView(s, next)}
	var lost []string
	for i, entry := range q.Entries {
		if chosen := entry.Project.words(); chosen != "" {
			lost = append(lost, "The prompt "+entry.Name+" was set to work "+chosen+". The draft "+drafts[i].Name+" does not have that choice, so its front matter decides.")
		}
	}
	if len(lost) > 0 {
		answer["warnings"] = lost
	}
	return answer, 0, nil
}

func waitingChanged() error {
	return newScheduleError(http.StatusConflict, "waiting_changed", "A draft or its location changed. Check the Drafts tab and try again.")
}

// writeDrafts writes each prompt of q that does not wait in its source any
// more into the inbox. written are these, each with the name of its draft, also
// when a later one fails.
func (e *engine) writeDrafts(ctx context.Context, s *settings, q *queueState) (drafts []queueDraft, written []folderTaken, retained []queueEntry, err error) {
	own, err := e.ownWaitingFiles(ctx, s, q.Entries)
	if err != nil {
		return nil, nil, nil, err
	}
	pattern, byName := regexp.MustCompile(s.str("chains", "pattern")), s.flag("folders", "schedule_by_name")
	drafts, used := make([]queueDraft, 0, len(q.Entries)), map[string]bool{}
	for _, entry := range q.Entries {
		if own[entry.ID] {
			retained = append(retained, entry)
			drafts = append(drafts, queueDraft{entry.Source, entry.File})
			continue
		}
		draft, err := e.writeDraft(ctx, s, entry, draftName(pattern, byName, entry.Name), used)
		if err != nil {
			return nil, written, nil, draftWriteError(entry.Name, entry.Source, err)
		}
		written = append(written, draft)
		drafts = append(drafts, queueDraft{"", draft.Name})
	}
	return drafts, written, retained, nil
}

// writeDraft writes a queued prompt with its files under name or, when that is
// taken, name with -2, -3 and so on. used are the names that need no other try.
func (e *engine) writeDraft(ctx context.Context, s *settings, entry queueEntry, name string, used map[string]bool) (folderTaken, error) {
	raw, tooLarge, err := readQueueAPIPrompt(s, entry)
	if err == nil && tooLarge {
		err = newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The prompt is over 8 MiB.")
	}
	files := ""
	if err == nil && entry.Files != nil {
		files, err = queuedFilesDir(s, entry)
	}
	if err != nil {
		return folderTaken{}, err
	}
	draft := folderTaken{Size: entry.Bytes, Digest: entry.Digest}
	src, _ := e.sourceNamed("")
	for {
		free := freePromptName(name, used)
		used[foldedName(free)] = true
		if err = e.enqueueTracked(ctx, src, free, raw, files, true, &draft); !errors.Is(err, fs.ErrExist) {
			return draft, err
		}
	}
}

func draftWriteError(name, source string, err error) error {
	var wrong wrongInput
	switch {
	case errors.Is(err, fs.ErrExist):
		return enqueueFieldError(http.StatusConflict, "name_taken", "name", waitingNameTaken(name))
	case errors.Is(err, errSourceGone):
		return newScheduleError(http.StatusConflict, "source_gone", "The Inbox is off or read-only. Enable writing to the Inbox and try again.")
	case errors.As(err, &wrong):
		return enqueueFieldError(http.StatusUnprocessableEntity, "invalid_name", "name", wrong.Error())
	}
	return invalidFiles(name, source, err)
}

func (e *engine) takeBackDrafts(written []folderTaken) {
	inbox, ok := e.currentSources().byID[defaultSourceID].(*folderSource)
	if !ok {
		return
	}
	for _, draft := range written {
		if err := inbox.removeDraft(draft); err != nil {
			promptFailed(draft.Name, "delete", err)
		}
	}
}

// removeDraft checks the linked file and its attachments out of the way of
// new writes. Cancellation of the request must not cancel the rollback.
func (f *folderSource) removeDraft(draft folderTaken) error {
	instance, err := sourceInstance(f.s)
	if err != nil {
		return err
	}
	err = f.removeTaken(context.Background(), instance, draft)
	if err == errTakenChanged || errors.Is(err, errPromptGone) {
		return nil
	}
	return err
}

// ownWaitingFiles are the IDs of the queued prompts whose own file still waits
// in its source as it was queued. A source that is gone or switched off has
// none; one that cannot be reached is an error, since its files are unknown.
func (e *engine) ownWaitingFiles(ctx context.Context, s *settings, entries []queueEntry) (map[string]bool, error) {
	type listing struct {
		src   source
		files map[string]sourceEntry
	}
	listings, own := map[string]listing{}, map[string]bool{}
	for _, entry := range entries {
		if entry.File == "" || entry.Detached {
			continue
		}
		listed, known := listings[entry.Source]
		if !known {
			src, entries, err := e.listWaiting(ctx, entry.Source)
			if err != nil && !errors.Is(err, errSourceGone) {
				return nil, queueSourceError(err)
			}
			listed = listing{src, map[string]sourceEntry{}}
			for _, file := range entries {
				listed.files[file.Name] = file
			}
			listings[entry.Source] = listed
		}
		file, found := listed.files[entry.File]
		if !found || file.Held || file.Size != entry.Bytes {
			continue
		}
		same, err := waitsAsQueued(ctx, s, listed.src, file, entry)
		if err != nil {
			return nil, queueSourceError(waitingSourceError(ctx, err))
		}
		if same {
			own[entry.ID] = true
		}
	}
	return own, nil
}

func (e *engine) listWaiting(ctx context.Context, sourceID string) (source, []sourceEntry, error) {
	_, src, err := e.waitingSource(sourceID)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := sourceTimeout(ctx, src.Config().Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	return src, entries, waitingSourceError(ctx, err)
}

// waitsAsQueued says whether a waiting file and its files are the bytes that
// entry copied.
func waitsAsQueued(ctx context.Context, s *settings, src source, file sourceEntry, entry queueEntry) (bool, error) {
	reading, cancel := sourceTimeout(ctx, src.Config().Timeout)
	defer cancel()
	raw, _, err := src.Read(reading, file)
	if errors.Is(err, errPromptGone) {
		return false, nil
	}
	if err != nil || digest(raw) != entry.Digest {
		return false, err
	}
	_, files, err := queueStageSource(ctx, s, queueCandidate{file: entry.File, files: src}, true)
	var refused *filesError
	if errors.As(err, &refused) { // They were no such files when they were queued.
		return false, nil
	}
	return err == nil && sameFilesManifest(files, entry.Files), err
}
