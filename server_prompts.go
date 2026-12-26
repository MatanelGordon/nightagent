package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
)

// The prompt API: one prompt read, saved, renamed or deleted, and two prompts
// swapped in their chain order.

func (e *engine) promptListAPI(w http.ResponseWriter, r *http.Request, s *settings) {
	list, err := scanPrompts(s, s.folder("inbox"))
	if err != nil {
		failedRequest(r, 500, err)
		apiError(w, 500, err)
		return
	}
	respond(w, list)
}

func (e *engine) promptReorderAPI(w http.ResponseWriter, r *http.Request) {
	var input struct{ First, Second string }
	if err := readJSON(w, r, &input); err != nil {
		apiError(w, 400, err)
		return
	}
	e.draftMu.RLock()
	defer e.draftMu.RUnlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := swapPrompts(e.s, input.First, input.Second); err != nil {
		var wrong wrongInput
		if !errors.As(err, &wrong) {
			promptFailed(input.First, "reorder", err)
		}
		apiError(w, 409, err)
		return
	}
	events.emit(promptReordered, where{}, fmt.Sprintf("The prompts %s and %s changed places", input.First, input.Second), fields{"first": input.First, "second": input.Second})
	respond(w, map[string]bool{"ok": true})
}

type promptInput struct {
	Content, Original string
	Draft             bool
}

func (e *engine) promptAPI(w http.ResponseWriter, r *http.Request, name string) {
	if !safeName(name) {
		apiError(w, 400, errors.New("invalid prompt filename"))
		return
	}
	var input promptInput
	if r.Method == http.MethodPut {
		if err := readJSON(w, r, &input); err != nil {
			apiError(w, 400, err)
			return
		}
	}
	if r.Method != http.MethodGet {
		e.draftMu.RLock()
		defer e.draftMu.RUnlock()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	dir := e.s.folder("inbox")
	path := filepath.Join(dir, name)
	exists, ok := promptExists(w, r, path)
	if !ok {
		return
	}
	switch r.Method {
	case "GET":
		b, err := readInboxPrompt(path)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				failedRequest(r, 400, err)
			}
			apiError(w, 400, err)
			return
		}
		respond(w, map[string]string{"name": name, "content": string(b)})
	case "PUT":
		e.putPrompt(w, r, dir, name, exists, input)
	case "DELETE":
		// The files folder is set aside before the prompt goes and put back if
		// it cannot go (prompt_files_remove.go). A folder that another waiting
		// file maps to as well stays with it.
		other, err := filesSharer(dir, name)
		removing := ""
		if err == nil && other == "" {
			removing, err = setFilesAside(dir, name)
		}
		if err != nil {
			promptFailed(name, "files", err)
			apiError(w, 400, err)
			return
		}
		if err := os.Remove(path); err != nil {
			if !errors.Is(err, fs.ErrNotExist) { // Otherwise the name was wrong.
				promptFailed(name, "delete", err)
			}
			apiError(w, 400, errors.Join(err, putFilesBack(dir, name, removing)))
			return
		}
		// The prompt is deleted. Files that cannot all be deleted yet belong
		// to no prompt; the next sweep deletes them.
		if err := dropFilesAside(removing); err != nil {
			promptFailed(name, "files", err)
		}
		events.emit(promptDeleted, where{}, "The prompt "+name+" was deleted", fields{"file": name})
		respond(w, map[string]bool{"ok": true})
	default:
		apiError(w, 405, errors.New("method not allowed"))
	}
}

// promptExists says whether a prompt has this path. When that cannot be told,
// or something else has it, it answers the request and is not ok.
func promptExists(w http.ResponseWriter, r *http.Request, path string) (exists, ok bool) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, true
	case err != nil: // Not a wrong name: the inbox cannot be searched.
		failedRequest(r, 500, err)
		apiError(w, 500, err)
	case !info.Mode().IsRegular():
		apiError(w, 400, errors.New("prompt must be a regular file"))
	default:
		return true, true
	}
	return false, false
}

// putPrompt creates, changes or renames a prompt. original in the body is the
// name before a rename. draft creates the prompt under its draft name.
func (e *engine) putPrompt(w http.ResponseWriter, r *http.Request, dir, name string, exists bool, input promptInput) {
	if issue := promptSaveIssue(input.Content); issue != nil {
		respondError(w, r, issue)
		return
	}
	if input.Draft {
		if input.Original != "" {
			respondError(w, r, invalidRequest("Only a new prompt can be saved as a draft. Leave original empty."))
			return
		}
		pattern, byName := regexp.MustCompile(e.s.str("chains", "pattern")), e.s.flag("folders", "schedule_by_name")
		name = draftName(pattern, byName, name)
		var ok bool
		if exists, ok = promptExists(w, r, filepath.Join(dir, name)); !ok {
			return
		}
	}
	saved := fields{"file": name, "created": !exists, "bytes": len(input.Content)}
	switch {
	case input.Original != "" && input.Original != name:
		if !safeName(input.Original) || exists {
			apiError(w, 409, errors.New("invalid rename or target already exists"))
			return
		}
		oldPath := filepath.Join(dir, input.Original)
		info, oldErr := os.Lstat(oldPath)
		if oldErr != nil && !errors.Is(oldErr, fs.ErrNotExist) {
			failedRequest(r, 500, oldErr)
			apiError(w, 500, oldErr)
			return
		}
		if oldErr != nil || !info.Mode().IsRegular() {
			apiError(w, 404, errors.New("original prompt not found"))
			return
		}
		oldFiles, newFiles := filepath.Join(dir, filesFolder(input.Original)), filepath.Join(dir, filesFolder(name))
		// A folder moves only with its only owner, and never onto a stem that
		// another waiting file has.
		keepOld, err := filesSharer(dir, input.Original, name)
		var takenNew string
		if err == nil {
			takenNew, err = filesSharer(dir, name, input.Original)
		}
		if err != nil {
			failedRequest(r, 500, err)
			apiError(w, 500, err)
			return
		}
		if oldFiles != newFiles {
			if _, targetErr := os.Lstat(newFiles); targetErr == nil {
				apiError(w, 409, errors.New("the target prompt files folder already exists"))
				return
			} else if !errors.Is(targetErr, fs.ErrNotExist) {
				apiError(w, 409, targetErr)
				return
			}
		}
		movedFiles := false
		info, filesErr := os.Lstat(oldFiles)
		switch {
		case keepOld != "" || errors.Is(filesErr, fs.ErrNotExist):
		case filesErr != nil:
			apiError(w, 400, filesErr)
			return
		case !info.IsDir():
			apiError(w, 409, errors.New("prompt files must be a real folder"))
			return
		case oldFiles != newFiles && takenNew != "":
			apiError(w, 409, fmt.Errorf("%s would share the files folder %s", takenNew, filesFolder(name)))
			return
		default:
			if filesErr = os.Rename(oldFiles, newFiles); filesErr != nil {
				promptFailed(input.Original, "files", filesErr)
				apiError(w, 400, filesErr)
				return
			}
			movedFiles = true
		}
		if err := renamePrompt(oldPath, filepath.Join(dir, name), input.Content); err != nil {
			if movedFiles {
				err = errors.Join(err, os.Rename(newFiles, oldFiles))
			}
			promptFailed(input.Original, "rename", err)
			apiError(w, 400, err)
			return
		}
		saved["was"], saved["created"] = input.Original, false
	case input.Original == "":
		raw := []byte(input.Content)
		var err error
		switch {
		case exists:
			err = fs.ErrExist
		case input.Draft:
			e.mu.Unlock()
			err = e.enqueuePrompt(r.Context(), "", name, raw, "", true)
			e.mu.Lock()
		default:
			inbox := folderSource{inbox: dir}
			err = inbox.Put(r.Context(), name, raw, false)
			if err != nil && !errors.Is(err, fs.ErrExist) {
				promptFailed(name, "save", err)
			}
		}
		if err != nil {
			respondError(w, r, draftWriteError(name, "", err))
			return
		}
	case !exists:
		apiError(w, 404, errors.New("original prompt no longer exists"))
		return
	default:
		if err := atomic(filepath.Join(dir, name), []byte(input.Content), 0640); err != nil {
			promptFailed(name, "save", err)
			apiError(w, 400, err)
			return
		}
	}
	events.emit(promptSaved, where{}, "The prompt "+name+" was saved", saved)
	respond(w, map[string]any{"ok": true, "name": name})
}

// renamePrompt writes the prompt under its new name and removes the old one.
// If that fails, the new file goes again; if even that fails, the error says so.
func renamePrompt(oldPath, path, content string) error {
	if err := atomic(path, []byte(content), 0640); err != nil {
		return err
	}
	if err := os.Remove(oldPath); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// promptFailed writes prompt.save_failed. action is save, rename, delete,
// reorder or files.
func promptFailed(file, action string, err error) {
	events.emit(promptSaveFailed, where{}, fmt.Sprintf("The prompt %s could not be changed (%s): %v", file, action, err), fields{"file": file, "action": action, "err": err})
}

// wrongInput is a mistake of the request, not a problem of the inbox.
type wrongInput struct{ error }

func (w wrongInput) Unwrap() error { return w.error }

func swapPrompts(s *settings, first, second string) error {
	return swapPromptsPattern(s.folder("inbox"), regexp.MustCompile(s.str("chains", "pattern")), first, second)
}

// swappedNames gives the names of two prompts with their order numbers exchanged.
func swappedNames(pattern *regexp.Regexp, first, second string) (newFirst, newSecond string, err error) {
	if !safeName(first) || !safeName(second) || first == second {
		return "", "", wrongInput{errors.New("select two distinct prompt files")}
	}
	a, b := pattern.FindStringSubmatchIndex(first), pattern.FindStringSubmatchIndex(second)
	if a == nil || b == nil || a[2] < 0 || b[2] < 0 {
		return "", "", wrongInput{errors.New("filenames must match the chain pattern")}
	}
	newFirst = first[:a[2]] + second[b[2]:b[3]] + first[a[3]:]
	newSecond = second[:b[2]] + first[a[2]:a[3]] + second[b[3]:]
	if !safeName(newFirst) || !safeName(newSecond) || newFirst == newSecond {
		return "", "", wrongInput{errors.New("cannot reorder these names")}
	}
	return newFirst, newSecond, nil
}

func swapPromptsPattern(dir string, pattern *regexp.Regexp, first, second string) error {
	newFirst, newSecond, err := swappedNames(pattern, first, second)
	if err != nil {
		return err
	}
	firstPath, secondPath := filepath.Join(dir, first), filepath.Join(dir, second)
	for _, path := range []string{firstPath, secondPath} {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return wrongInput{err}
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return wrongInput{errors.New("prompt must be a regular file")}
		}
	}
	for _, name := range []string{newFirst, newSecond} {
		if name == first || name == second {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			return wrongInput{fmt.Errorf("reorder target %s already exists or is inaccessible", name)}
		}
	}
	return swapFiles(dir, firstPath, secondPath, filepath.Join(dir, newFirst), filepath.Join(dir, newSecond))
}

// swapFiles moves two prompts to their new names through a folder of its own.
// A failed step undoes the earlier ones, and a way back that fails is part of
// the error.
func swapFiles(dir, firstPath, secondPath, newFirst, newSecond string) error {
	tmp, err := os.MkdirTemp(dir, ".reorder-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	type move struct{ from, staged, to string }
	moves := []move{{firstPath, filepath.Join(tmp, "first"), newFirst}, {secondPath, filepath.Join(tmp, "second"), newSecond}}
	first, second := filepath.Base(firstPath), filepath.Base(secondPath)
	for _, item := range []struct{ from, to, staged, name, renamed string }{
		{filepath.Join(dir, filesFolder(first)), filepath.Join(dir, filesFolder(filepath.Base(newFirst))), filepath.Join(tmp, "first.files"), first, filepath.Base(newFirst)},
		{filepath.Join(dir, filesFolder(second)), filepath.Join(dir, filesFolder(filepath.Base(newSecond))), filepath.Join(tmp, "second.files"), second, filepath.Base(newSecond)},
	} {
		if item.to != item.from && item.to != filepath.Join(dir, filesFolder(filepath.Base(firstPath))) && item.to != filepath.Join(dir, filesFolder(filepath.Base(secondPath))) {
			if _, targetErr := os.Lstat(item.to); !errors.Is(targetErr, fs.ErrNotExist) {
				return fmt.Errorf("reorder target %s already exists or is inaccessible", filepath.Base(item.to))
			}
		}
		if info, statErr := os.Lstat(item.from); errors.Is(statErr, fs.ErrNotExist) {
			continue
		} else if statErr != nil {
			return statErr
		} else if !info.IsDir() {
			return wrongInput{errors.New("prompt files must be a real folder")}
		}
		// A folder moves only with its only owner, and never onto a stem
		// that another waiting file has.
		if other, err := filesSharer(dir, item.name, first, second); err != nil || other != "" {
			if err != nil {
				return err
			}
			continue
		}
		if other, err := filesSharer(dir, item.renamed, first, second); err != nil || other != "" {
			if err != nil {
				return err
			}
			return wrongInput{fmt.Errorf("%s would share the files folder %s", other, filesFolder(item.renamed))}
		}
		moves = append(moves, move{item.from, item.staged, item.to})
	}
	for i, item := range moves {
		if err = os.Rename(item.from, item.staged); err != nil {
			for j := i - 1; j >= 0; j-- {
				err = errors.Join(err, os.Rename(moves[j].staged, moves[j].from))
			}
			return err
		}
	}
	for i, item := range moves {
		if err = os.Rename(item.staged, item.to); err != nil {
			// Restore staging first. A target can be the other prompt's old name.
			for j := i - 1; j >= 0; j-- {
				err = errors.Join(err, os.Rename(moves[j].to, moves[j].staged))
			}
			for j := len(moves) - 1; j >= 0; j-- {
				err = errors.Join(err, os.Rename(moves[j].staged, moves[j].from))
			}
			return err
		}
	}
	return nil
}
