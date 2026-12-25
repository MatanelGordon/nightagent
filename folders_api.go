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
	"strings"
)

// The API of Settings › Folders & history. None of it holds the engine lock
// while it looks at a folder.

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
		draft, rules, err := draftFolders(saved, input.Folders)
		if err != nil {
			respondError(w, r, err)
			return
		}
		view := checkFolders(r.Context(), draft, saved, running)
		view.refuse(inRulesTime(r.Context(), draft, rules))
		respond(w, view)
	default:
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This endpoint does not exist."))
	}
}

// inRulesTime applies the rules of the settings to a draft. They resolve the
// links of the folders, so a share that does not answer can hold them up.
func inRulesTime(ctx context.Context, draft *settings, rules func() error) error {
	paths := make([]string, 0, len(checkedFolders))
	for _, key := range checkedFolders {
		paths = append(paths, folderPath(draft, key))
	}
	_, err := inFolderTime(ctx, "rules "+strings.Join(paths, "\n"), func(context.Context) (struct{}, error) { return struct{}{}, rules() })
	return err
}

// draftFolders is the saved settings with other folders. rules says what the
// rules of the settings refuse about them. A value that the environment sets stays.
func draftFolders(saved *settings, folders map[string]string) (draft *settings, rules func() error, err error) {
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
	return &copied, func() error {
		_, err := effectiveWith(saved.file, stored, contextSet, saved.storedSources, saved.storedModels)
		return err
	}, nil
}

// settleFolders does the slow part of a save before the engine lock is taken: it
// checks the folders that the save changes and creates those that are missing.
// Everything else that is wrong with the request is left to saveSettings, which
// reads the body again. ok says whether the save can go on, and done ends the
// time in which no other save can change a folder.
func (e *engine) settleFolders(w http.ResponseWriter, r *http.Request) (done func(), ok bool) {
	nothing := func() {}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		apiError(w, http.StatusBadRequest, err)
		return nothing, false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var input config
	if json.Unmarshal(body, &input) != nil || len(input["folders"]) == 0 {
		return nothing, true
	}
	e.folderSaves.Lock()
	e.mu.Lock()
	saved, running := e.pending, e.s
	e.mu.Unlock()
	draft, _, err := draftFolders(saved, folderTexts(input["folders"]))
	if err != nil {
		return e.folderSaves.Unlock, true
	}
	var wanted savedDraft
	var refused error
	err = inRulesTime(r.Context(), draft, func() error { wanted, refused = draftSettings(saved, running, input); return nil })
	if err != nil {
		respondError(w, r, err)
		return e.folderSaves.Unlock, false
	}
	if refused != nil {
		return e.folderSaves.Unlock, true
	}
	if err = prepareFolders(r.Context(), wanted.next, saved, running); err != nil {
		apiError(w, http.StatusBadRequest, err)
		return e.folderSaves.Unlock, false
	}
	return e.folderSaves.Unlock, true
}

// folderTexts are the values of a request that name folders.
func folderTexts(values map[string]any) map[string]string {
	folders := map[string]string{}
	for key, value := range values {
		if text, ok := value.(string); ok && slices.Contains(checkedFolders, key) {
			folders[key] = text
		}
	}
	return folders
}

// prepareFolders refuses a save whose changed folders cannot work, and creates
// those that are missing, so that NightAgent starts with them.
func prepareFolders(ctx context.Context, next, before, running *settings) error {
	changed := func(key string) bool { return folderPath(before, key) != folderPath(next, key) }
	if !slices.ContainsFunc(checkedFolders, changed) {
		return nil
	}
	view := checkFolders(ctx, next, before, running)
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
