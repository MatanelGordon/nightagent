package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
)

func (e *engine) sourcePromptsAPI(w http.ResponseWriter, req *http.Request, sourceID string, parts []string) {
	if canonicalWaitingSource(sourceID) == "" {
		e.defaultSourcePromptsAPI(w, req, parts)
		return
	}
	switch {
	case len(parts) == 0 && req.Method == http.MethodGet:
		e.listSourcePrompts(w, req, sourceID)
	case len(parts) == 1 && parts[0] == "reorder" && req.Method == http.MethodPost:
		e.reorderSourcePrompts(w, req, sourceID)
	case len(parts) == 1:
		e.sourcePromptAPI(w, req, sourceID, parts[0])
	default:
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "This source prompt route does not exist."))
	}
}

// The default source deliberately uses the original handlers, including their
// status codes, prompt-files rules and event text.
func (e *engine) defaultSourcePromptsAPI(w http.ResponseWriter, req *http.Request, parts []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.s
	switch {
	case len(parts) == 0 && req.Method == http.MethodGet:
		e.promptListAPI(w, req, s)
	case len(parts) == 1 && parts[0] == "reorder" && req.Method == http.MethodPost:
		e.promptReorderAPI(w, req, s)
	case len(parts) == 1:
		e.promptAPI(w, req, parts[0])
	default:
		apiError(w, http.StatusNotFound, errors.New("prompt route not found"))
	}
}

func (e *engine) listSourcePrompts(w http.ResponseWriter, req *http.Request, sourceID string) {
	s, src, err := e.waitingSource(sourceID)
	if err != nil {
		respondError(w, req, sourcePromptAPIError(err))
		return
	}
	ctx, cancel := sourceTimeout(req.Context(), src.Config().Timeout)
	defer cancel()
	entries, _, err := e.listSourceEntries(ctx, sourceID, src, req.URL.Query().Get("refresh") == "1")
	if err != nil {
		respondError(w, req, sourcePromptAPIError(waitingSourceError(ctx, err)))
		return
	}
	items, err := checkPrompts(s, entries, func(entry sourceEntry) ([]byte, error) {
		raw, _, err := src.Read(ctx, entry)
		return raw, err
	}, src)
	if err != nil {
		respondError(w, req, sourcePromptAPIError(waitingSourceError(ctx, err)))
		return
	}
	held := map[string]bool{}
	for _, entry := range entries {
		held[entry.Name] = entry.Held
	}
	views := make([]map[string]any, 0, len(items))
	for _, item := range items {
		encoded, _ := json.Marshal(item)
		view := map[string]any{}
		_ = json.Unmarshal(encoded, &view)
		view["held"] = held[item.Name]
		views = append(views, view)
	}
	respond(w, views)
}

func (e *engine) sourcePromptAPI(w http.ResponseWriter, req *http.Request, sourceID, name string) {
	if !safeName(name) {
		respondError(w, req, invalidRequest("Invalid prompt filename."))
		return
	}
	_, src, err := e.waitingSource(sourceID)
	if err != nil {
		respondError(w, req, sourcePromptAPIError(err))
		return
	}
	switch req.Method {
	case http.MethodGet:
		raw, _, err := readSourceWaiting(req.Context(), src, name)
		if err != nil {
			respondError(w, req, sourcePromptAPIError(err))
			return
		}
		respond(w, map[string]string{"name": name, "content": string(raw)})
	case http.MethodPut:
		e.putSourcePrompt(w, req, sourceID, name, src)
	case http.MethodDelete:
		e.deleteSourcePrompt(w, req, sourceID, name, src)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		respondError(w, req, newScheduleError(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not allowed here."))
	}
}

func (e *engine) putSourcePrompt(w http.ResponseWriter, req *http.Request, sourceID, name string, src source) {
	if src.Config().ReadOnly {
		respondError(w, req, sourceReadOnlyError())
		return
	}
	var input struct{ Content, Original string }
	if err := readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if input.Original != "" && !safeName(input.Original) {
		respondError(w, req, invalidRequest("Invalid original prompt filename."))
		return
	}
	ctx, cancel := sourceTimeout(req.Context(), src.Config().Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	if err != nil {
		e.sourcePromptFailure(req, sourceID, name, "save", err)
		respondError(w, req, sourcePromptAPIError(waitingSourceError(ctx, err)))
		return
	}
	exists := false
	originalExists := input.Original == ""
	for _, entry := range entries {
		exists = exists || entry.Name == name
		originalExists = originalExists || entry.Name == input.Original
	}
	saved := fields{"source": sourceID, "file": name, "created": !exists, "bytes": len(input.Content)}
	switch {
	case input.Original != "" && input.Original != name:
		if exists {
			respondError(w, req, newScheduleError(http.StatusConflict, "name_taken", "The target prompt already exists."))
			return
		}
		if !originalExists {
			respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "The original prompt does not exist."))
			return
		}
		err = renameSourcePrompt(ctx, src, entries, input.Original, name, []byte(input.Content))
		saved["was"], saved["created"] = input.Original, false
	case input.Original == "" && exists:
		respondError(w, req, newScheduleError(http.StatusConflict, "name_taken", "The prompt already exists."))
		return
	case input.Original != "" && !exists:
		respondError(w, req, newScheduleError(http.StatusNotFound, "not_found", "The original prompt no longer exists."))
		return
	default:
		err = src.Put(ctx, name, []byte(input.Content), input.Original == name)
	}
	if err != nil {
		e.sourcePromptFailure(req, sourceID, name, "save", err)
		respondError(w, req, sourcePromptAPIError(waitingSourceError(ctx, err)))
		return
	}
	invalidateSourceWaitingCache(e, sourceID)
	events.emit(promptSaved, where{}, "The prompt "+name+" was saved", saved)
	respond(w, map[string]bool{"ok": true})
}

// renameSourcePrompt writes the prompt under its new name, moves its files and
// removes the original. After a failure it goes back, in time of its own since
// the request may be over, but it never removes the only copy: when it cannot
// see that the original is still there, both stay.
func renameSourcePrompt(ctx context.Context, src source, entries []sourceEntry, from, to string, raw []byte) error {
	moveFiles := src.HasFiles(from) && sourceFilesSharer(entries, from, to) == ""
	if err := src.Put(ctx, to, raw, false); err != nil {
		return err
	}
	moved := false
	var err error
	if moveFiles {
		err = src.MoveFiles(ctx, from, to)
		moved = err == nil
	}
	if err == nil {
		err = src.Remove(ctx, from)
	}
	if err == nil {
		return nil
	}
	back, cancel := sourceTimeout(context.WithoutCancel(ctx), src.Config().Timeout)
	defer cancel()
	left, listErr := src.List(back)
	if listErr != nil {
		return errors.Join(err, listErr)
	}
	if !slices.ContainsFunc(left, func(entry sourceEntry) bool { return entry.Name == from }) {
		if !moveFiles || moved {
			return nil // It was removed, only the answer was lost.
		}
		return err
	}
	if moved {
		if moveErr := src.MoveFiles(back, to, from); moveErr != nil {
			return errors.Join(err, moveErr)
		}
	}
	return errors.Join(err, src.Remove(back, to))
}

func (e *engine) deleteSourcePrompt(w http.ResponseWriter, req *http.Request, sourceID, name string, src source) {
	if src.Config().ReadOnly {
		respondError(w, req, sourceReadOnlyError())
		return
	}
	var input struct{}
	if err := readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	ctx, cancel := sourceTimeout(req.Context(), src.Config().Timeout)
	defer cancel()
	var err error
	if folder, ok := src.(*folderSource); ok {
		err = folder.removePromptAndFiles(ctx, name)
	} else {
		var entries []sourceEntry
		entries, err = src.List(ctx)
		if err == nil && sourceFilesSharer(entries, name) == "" && src.HasFiles(name) {
			err = src.RemoveFiles(ctx, name, "")
		}
		if err == nil {
			err = src.Remove(ctx, name)
		}
	}
	if err != nil {
		e.sourcePromptFailure(req, sourceID, name, "delete", err)
		respondError(w, req, sourcePromptAPIError(waitingSourceError(ctx, err)))
		return
	}
	invalidateSourceWaitingCache(e, sourceID)
	events.emit(promptDeleted, where{}, "The prompt "+name+" was deleted", fields{"source": sourceID, "file": name})
	respond(w, map[string]bool{"ok": true})
}

func sourceFilesSharer(entries []sourceEntry, name string, except ...string) string {
	folder := foldedName(filesFolder(name))
	for _, entry := range entries {
		if entry.Name == name || slices.Contains(except, entry.Name) {
			continue
		}
		if foldedName(filesFolder(entry.Name)) == folder {
			return entry.Name
		}
	}
	return ""
}

func (e *engine) reorderSourcePrompts(w http.ResponseWriter, req *http.Request, sourceID string) {
	s, src, err := e.waitingSource(sourceID)
	if err != nil {
		respondError(w, req, sourcePromptAPIError(err))
		return
	}
	config := src.Config()
	if config.ReadOnly {
		respondError(w, req, sourceReadOnlyError())
		return
	}
	dir, ok := folderInbox(config, s)
	if !ok {
		respondError(w, req, newScheduleError(http.StatusConflict, "unsupported", "This source does not support reordering."))
		return
	}
	var input struct{ First, Second string }
	if err = readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	if err = swapPromptsIn(dir, input.First, input.Second); err != nil {
		var wrong wrongInput
		if !errors.As(err, &wrong) {
			e.sourcePromptFailure(req, sourceID, input.First, "reorder", err)
		}
		respondError(w, req, sourcePromptAPIError(err))
		return
	}
	invalidateSourceWaitingCache(e, sourceID)
	events.emit(promptReordered, where{}, fmt.Sprintf("The prompts %s and %s changed places", input.First, input.Second), fields{"source": sourceID, "first": input.First, "second": input.Second})
	respond(w, map[string]bool{"ok": true})
}

func sourceReadOnlyError() *scheduleError {
	return newScheduleError(http.StatusConflict, "read_only", "This source is read-only.")
}

func sourcePromptAPIError(err error) error {
	if err == nil {
		return nil
	}
	var issue *scheduleError
	var wrong wrongInput
	switch {
	case errors.As(err, &issue):
		return issue
	case errors.As(err, &wrong):
		return invalidRequest(oneLine(err.Error()))
	case errors.Is(err, errSourceGone):
		return newScheduleError(http.StatusNotFound, "not_found", "This source does not exist.")
	case errors.Is(err, errPromptGone), errors.Is(err, fs.ErrNotExist):
		return newScheduleError(http.StatusNotFound, "not_found", "This prompt does not exist.")
	case errors.Is(err, fs.ErrExist):
		return newScheduleError(http.StatusConflict, "name_taken", "A prompt with this name already exists.")
	case errors.Is(err, errSourceUnavailable):
		issue := newScheduleError(http.StatusServiceUnavailable, "source_unavailable", "This source cannot be reached now.")
		issue.Retryable = true
		return issue
	default:
		return err
	}
}

func (e *engine) sourcePromptFailure(req *http.Request, sourceID, file, action string, err error) {
	if req.Context().Err() != nil && errors.Is(err, req.Context().Err()) {
		return
	}
	events.emit(promptSaveFailed, where{}, fmt.Sprintf("The prompt %s could not be changed (%s): %v", file, action, err), fields{"source": sourceID, "file": file, "action": action, "err": err})
}
