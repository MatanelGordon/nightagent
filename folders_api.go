package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
)

// The API of Settings › Folders & history. None of it holds the engine lock
// while it looks at a folder.

var (
	folderCreated = define(eventDef{Name: "folder.created", Level: "info",
		Meaning: "A folder was created from the Settings page, by the picker, by Create it or by a save",
		Fields:  []fieldDef{field("path", "The new folder")}})
)

// foldersAPI answers GET /api/folders, for the saved settings, and POST
// /api/folders/check, for a draft.
func (e *engine) foldersAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	e.mu.Lock()
	saved, running := e.pending, e.s
	e.mu.Unlock()
	switch {
	case len(parts) == 0 && r.Method == "GET":
		respond(w, checkFolders(r.Context(), saved, saved, running))
	case len(parts) == 1 && parts[0] == "check" && r.Method == "POST":
		var input struct {
			Folders map[string]string `json:"folders"`
		}
		if err := readScheduleBody(w, r, &input); err != nil {
			respondError(w, r, err)
			return
		}
		draft, invalid, err := draftFolders(saved, input.Folders)
		if err != nil {
			respondError(w, r, err)
			return
		}
		view := checkFolders(r.Context(), draft, saved, running)
		view.refuse(invalid)
		respond(w, view)
	default:
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This endpoint does not exist."))
	}
}

// draftFolders is the saved settings with other folders. invalid is what the
// rules of the settings say about them. A value that the environment sets stays.
func draftFolders(saved *settings, folders map[string]string) (draft *settings, invalid, err error) {
	stored := cloneConfig(saved.stored)
	contextSet := saved.contextSet
	copied := *saved
	copied.values = cloneConfig(saved.values)
	for key, value := range folders {
		if !slices.Contains(checkedFolders, key) {
			return nil, nil, invalidRequest(fmt.Sprintf("folders.%s is not a folder.", key))
		}
		if saved.env["folders."+key] != "" {
			continue
		}
		contextSet = contextSet || key == "context"
		stored["folders"][key], copied.values["folders"][key] = value, value
	}
	_, invalid = effectiveWith(saved.file, stored, contextSet, saved.storedSources, saved.storedModels)
	return &copied, invalid, nil
}

// settleFolders does the slow part of a save before the engine lock is taken: it
// checks the folders that the save changes and creates those that are missing.
// Anything else that is wrong with the request is left to saveSettings, which
// reads the body again. It says whether the save can go on.
func (e *engine) settleFolders(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var input config
	if json.Unmarshal(body, &input) != nil || len(input["folders"]) == 0 {
		return true
	}
	e.mu.Lock()
	saved := e.pending
	e.mu.Unlock()
	stored := cloneConfig(saved.stored)
	if merge(stored, currentNames(input)) != nil {
		return true
	}
	_, context := input["folders"]["context"]
	next, err := effectiveWith(saved.file, stored, saved.contextSet || context, saved.storedSources, saved.storedModels)
	if err != nil {
		return true
	}
	if err = prepareFolders(r.Context(), saved, next); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

// prepareFolders refuses a save whose changed folders cannot work, and creates
// those that are missing, so that NightAgent starts with them.
func prepareFolders(ctx context.Context, before, next *settings) error {
	changed := func(key string) bool { return folderPath(before, key) != folderPath(next, key) }
	if !slices.ContainsFunc(checkedFolders, changed) {
		return nil
	}
	view := checkFolders(ctx, next, before, before)
	for _, report := range view.Folders {
		if problem := report.problem(); problem != "" && changed(report.Key) {
			return fmt.Errorf("folders.%s: %s", report.Key, problem)
		}
	}
	for _, change := range view.Changes {
		if !change.Creates {
			continue
		}
		_, err := inFolderTime(ctx, "create "+change.To, func(ctx context.Context) (string, error) { return createFolder(ctx, next, change.To) })
		var issue *scheduleError
		if errors.As(err, &issue) && issue.Code == "exists" { // The folder of another change made it.
			continue
		}
		if err != nil {
			return fmt.Errorf("folders.%s: %w", change.Key, err)
		}
	}
	return nil
}

// fsAPI answers GET /api/fs/dirs?path=, the folders in a folder, and POST
// /api/fs/dirs, which makes one.
func (e *engine) fsAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	e.mu.Lock()
	s := e.pending
	e.mu.Unlock()
	if len(parts) != 1 || parts[0] != "dirs" || r.Method != "GET" && r.Method != "POST" {
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This endpoint does not exist."))
		return
	}
	if r.Method == "GET" {
		path := r.URL.Query().Get("path")
		view, err := inFolderTime(r.Context(), "browse "+path, func(ctx context.Context) (browseView, error) { return browseFolders(ctx, s, path) })
		if err != nil {
			respondError(w, r, err)
			return
		}
		respond(w, view)
		return
	}
	var input struct {
		Path string `json:"path"`
	}
	if err := readScheduleBody(w, r, &input); err != nil {
		respondError(w, r, err)
		return
	}
	path, err := inFolderTime(r.Context(), "create "+input.Path, func(ctx context.Context) (string, error) { return createFolder(ctx, s, input.Path) })
	if err != nil {
		respondError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	respond(w, map[string]string{"path": path})
}
