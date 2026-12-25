package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var promptFilesChanged = define(eventDef{Name: "prompt.files_changed", Level: "info",
	Meaning: "A file beside a waiting prompt was saved or deleted",
	Fields: []fieldDef{
		field("file", "The waiting prompt"), field("path?", "The path inside its files folder"),
		field("action", "saved or deleted"), field("bytes?", "The size of a saved file"),
	}})

type filesAPIRef struct {
	kind, name, run, rel string
}

func parseFilesAPIRef(kind string, parts []string) (filesAPIRef, error) {
	ref := filesAPIRef{kind: kind}
	switch kind {
	case "prompt", "queue":
		if len(parts) < 2 || parts[1] != "files" {
			return ref, filesNotFound("This endpoint does not exist.")
		}
		ref.name, ref.rel = parts[0], strings.Join(parts[2:], "/")
	case "history":
		if len(parts) < 3 || parts[2] != "files" {
			return ref, filesNotFound("This endpoint does not exist.")
		}
		ref.run, ref.name, ref.rel = parts[0], parts[1], strings.Join(parts[3:], "/")
	default:
		return ref, filesNotFound("This endpoint does not exist.")
	}
	return ref, nil
}

func filesMethodError(w http.ResponseWriter, ref filesAPIRef, method string) error {
	allowed := []string{http.MethodGet}
	if ref.kind == "prompt" {
		allowed = append(allowed, http.MethodDelete)
		if ref.rel != "" {
			allowed = append(allowed, http.MethodPut)
		}
	}
	for _, candidate := range allowed {
		if method == candidate {
			return nil
		}
	}
	for _, candidate := range allowed {
		w.Header().Add("Allow", candidate)
	}
	return newScheduleError(http.StatusMethodNotAllowed, "method_not_allowed", "This method is not allowed here.")
}

// filesAPI serves the files routes without holding e.mu while it reads a body
// or sends file content. Only waiting-prompt files may be changed.
func (e *engine) filesAPI(w http.ResponseWriter, r *http.Request, kind string, parts []string) {
	ref, err := parseFilesAPIRef(kind, parts)
	if err == nil {
		err = filesMethodError(w, ref, r.Method)
	}
	if err == nil && ref.rel != "" {
		if issue := checkFilesName(ref.rel); issue != nil {
			err = invalidFilesPath(issue)
		}
	}
	if err != nil {
		respondError(w, r, err)
		return
	}
	switch r.Method {
	case http.MethodPut:
		err = e.uploadPromptFile(r, ref)
	case http.MethodDelete:
		err = e.deletePromptFiles(r.Context(), ref)
	default:
		var root *filesDir
		var s *settings
		root, s, err = e.filesReadRoot(ref)
		if err == nil && ref.rel == "" {
			err = listFilesAPI(w, root, s)
		} else if err == nil {
			err = downloadFileAPI(w, r, root, ref.rel)
		}
		if root != nil {
			_ = root.Close()
		}
	}
	if err != nil {
		respondError(w, r, err)
		return
	}
	if r.Method != http.MethodGet {
		respond(w, map[string]any{})
	}
}

func invalidFilesPath(err error) *scheduleError {
	return newScheduleError(http.StatusBadRequest, "invalid_path", "Invalid prompt files path: "+err.Error())
}

func filesNotFound(message string) *scheduleError {
	return newScheduleError(http.StatusNotFound, "not_found", message)
}

func filesPathResult(err error) error {
	if err == nil {
		return nil
	}
	var issue *filesError
	if errors.As(err, &issue) {
		return invalidFilesPath(issue)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return filesNotFound("This file does not exist.")
	}
	return err
}

func promptFilesLimit(issue *filesError) *scheduleError {
	err := newScheduleError(http.StatusUnprocessableEntity, "invalid_files", "The prompt's files cannot be used: "+issue.Error())
	err.Fields = map[string]string{"files": issue.Error()}
	return err
}

func (e *engine) promptFilesSettingsLocked(name string) (*settings, error) {
	if !safeName(name) || !utf8.ValidString(name) {
		return nil, invalidFilesPath(&filesError{Why: "bad_name", Path: name})
	}
	s := e.s
	info, err := os.Lstat(filepath.Join(s.folder("inbox"), name))
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil, filesNotFound("This waiting prompt does not exist.")
	}
	return s, err
}

// promptFilesWritableLocked is promptFilesSettingsLocked for a change: the
// files folder must belong to this waiting prompt alone.
func (e *engine) promptFilesWritableLocked(name string) (*settings, error) {
	s, err := e.promptFilesSettingsLocked(name)
	if err != nil {
		return nil, err
	}
	other, err := filesSharer(s.folder("inbox"), name)
	if err != nil {
		return nil, err
	}
	if other != "" {
		return nil, newScheduleError(http.StatusConflict, "files_shared", fmt.Sprintf("%s and %s share the files folder %s. Rename one of them first.", name, other, filesFolder(name)))
	}
	return s, nil
}

// filesReadRoot opens the folder of a read route; nil when it does not exist.
func (e *engine) filesReadRoot(ref filesAPIRef) (*filesDir, *settings, error) {
	e.mu.Lock()
	var s *settings
	var err error
	switch ref.kind {
	case "prompt":
		s, err = e.promptFilesSettingsLocked(ref.name)
	case "queue":
		if err = queueIDError(ref.name); err == nil {
			if e.queueFault != nil {
				err = queueUnavailableError(e.queueFault)
			} else if _, ok := queueFind(e.queue, ref.name); !ok {
				err = filesNotFound("This queue entry does not exist.")
			} else {
				s = e.s
			}
		}
	case "history":
		if _, _, err = e.historyStep(ref.run, ref.name); err == nil {
			s = e.s
		}
	}
	e.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	base, rel := s.folder("inbox"), filesFolder(ref.name)
	switch ref.kind {
	case "queue":
		base, rel = queueDir(s), ref.name+"/files"
	case "history":
		base, rel = s.folder("archive"), ref.run+"/.files/"+ref.name
	}
	root, err := openFilesRoot(base, rel)
	return root, s, err
}

func listFilesAPI(w http.ResponseWriter, root *filesDir, s *settings) error {
	items, manifest, err := filesListIn(root, limitsOf(s))
	answer := map[string]any{"items": []fileItem{}, "count": 0, "bytes": int64(0), "issue": nil}
	if err != nil {
		var issue *filesError
		if errors.As(err, &issue) {
			answer["issue"] = oneLine(issue.Error())
			respond(w, answer)
			return nil
		}
		return err
	}
	if manifest != nil {
		answer["items"], answer["count"], answer["bytes"] = items, manifest.Count, manifest.Bytes
	}
	respond(w, answer)
	return nil
}

func downloadFileAPI(w http.ResponseWriter, r *http.Request, root *filesDir, rel string) error {
	if root == nil {
		return filesNotFound("This file does not exist.")
	}
	dir, name, _, err := openFilesParent(root, rel, false)
	if err != nil {
		return filesPathResult(err)
	}
	defer func() { _ = dir.Close() }()
	filesRouteResolved()
	f, err := openFilesFile(dir, name, rel)
	if err != nil {
		return filesPathResult(err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return invalidFilesPath(&filesError{Why: "bad_name", Path: rel})
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(rel)})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
	return nil
}

func (e *engine) uploadPromptFile(r *http.Request, ref filesAPIRef) error {
	e.mu.Lock()
	s, err := e.promptFilesWritableLocked(ref.name)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	limit := limitsOf(s).MaxBytes
	tmp, err := os.CreateTemp(s.folder("inbox"), ".nightagent-upload-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	written, readErr := io.Copy(tmp, io.LimitReader(r.Body, limit+1))
	if readErr == nil && written <= limit {
		readErr = errors.Join(tmp.Chmod(0640), tmp.Sync())
	}
	readErr = errors.Join(readErr, tmp.Close())
	if readErr != nil {
		return readErr
	}
	if written > limit {
		return newScheduleError(http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("The file is larger than files.max_mb (%d MiB).", limit>>20))
	}

	e.draftMu.RLock()
	defer e.draftMu.RUnlock()
	e.mu.Lock()
	s, err = e.promptFilesWritableLocked(ref.name)
	if err == nil {
		err = commitPromptFile(s, ref.name, ref.rel, tmp.Name(), written)
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	events.emit(promptFilesChanged, where{}, ref.name+" saved "+ref.rel,
		fields{"file": ref.name, "path": ref.rel, "action": "saved", "bytes": written})
	return nil
}

func commitPromptFile(s *settings, name, rel, temporary string, written int64) error {
	root, err := openFilesRoot(s.folder("inbox"), filesFolder(name))
	if err != nil {
		return err
	}
	if root != nil {
		defer func() { _ = root.Close() }()
	}
	old, err := uploadTarget(root, rel)
	if err != nil {
		return filesPathResult(err)
	}
	_, manifest, err := filesListIn(root, limitsOf(s))
	if err != nil {
		var issue *filesError
		if errors.As(err, &issue) {
			return promptFilesLimit(issue)
		}
		return err
	}
	count, total := 1, written
	if manifest != nil {
		count, total = manifest.Count+1, manifest.Bytes+written
		if old != nil {
			count, total = manifest.Count, manifest.Bytes-old.Size()+written
		}
	}
	limits := limitsOf(s)
	if count > limits.MaxCount {
		return promptFilesLimit(&filesError{Why: "too_many", Path: rel, Limit: int64(limits.MaxCount)})
	}
	if total > limits.MaxBytes {
		return promptFilesLimit(&filesError{Why: "too_large", Path: rel, Limit: limits.MaxBytes})
	}
	return filesPathResult(placeFile(s.folder("inbox"), filesFolder(name), rel, temporary))
}

// uploadTarget is the file an upload replaces, or nil. Folders on the way may
// be missing; a link or a non-folder on the way is refused.
func uploadTarget(root *filesDir, rel string) (fs.FileInfo, error) {
	if root == nil {
		return nil, nil
	}
	dir, name, _, err := openFilesParent(root, rel, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	return filesEntry(dir, name, rel)
}

func (e *engine) deletePromptFiles(ctx context.Context, ref filesAPIRef) error {
	e.draftMu.RLock()
	defer e.draftMu.RUnlock()
	e.mu.Lock()
	s, err := e.promptFilesWritableLocked(ref.name)
	var root *filesDir
	if err == nil {
		root, err = openFilesRoot(s.folder("inbox"), filesFolder(ref.name))
	}
	switch {
	case err != nil:
	case root == nil:
		err = filesNotFound("This prompt files folder does not exist.")
	case ref.rel == "":
		_ = root.Close()
		err = folderFiles{s: s}.RemoveFiles(ctx, ref.name, "")
	default:
		err = removeFilesEntry(root, ref.rel, false)
		_ = root.Close()
	}
	e.mu.Unlock()
	if err != nil {
		return filesPathResult(err)
	}
	data := fields{"file": ref.name, "action": "deleted"}
	if ref.rel != "" {
		data["path"] = ref.rel
	}
	events.emit(promptFilesChanged, where{}, ref.name+" deleted prompt files", data)
	return nil
}
