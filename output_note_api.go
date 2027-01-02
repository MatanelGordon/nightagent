package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The API of the output note in Settings > Harness. NightAgent overwrites or
// removes only a file that is a valid note, or makes one where nothing is: the
// setting could name any file by mistake, and a Reset must never delete a file
// that is not a note.

// outputNoteView is the answer of /api/output-note.
type outputNoteView struct {
	Text        string `json:"text"`
	DefaultText string `json:"default_text"`
	IsDefault   bool   `json:"is_default"`
	Path        string `json:"path"`
	Editable    bool   `json:"editable"`
	Problem     string `json:"problem"`
	OutputDir   string `json:"output_dir"`
}

// noteLook is what one look at the disk found.
type noteLook struct {
	view    outputNoteView
	tag     string
	missing bool        // nothing is at the path, and the setting names a path
	mode    os.FileMode // the permissions of a file that is there
}

// noteWriting is held by the one change of the file that runs, from the check of
// the tag to the write. A write can hang on a dead share, so others wait for it
// only as long as they wait for a folder.
var noteWriting = make(chan struct{}, 1)

// writeNoteFile writes the file. Tests let it fail.
var writeNoteFile = atomic

// noteTurn waits for the change that runs. done lets the next one go on.
func noteTurn(ctx context.Context) (done func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, browseTime)
	defer cancel()
	select {
	case noteWriting <- struct{}{}:
		return func() { <-noteWriting }, nil
	case <-ctx.Done():
		return nil, newScheduleError(http.StatusServiceUnavailable, "no_answer", "Another change of the note is not finished. Check that the disk or the network share of the file is there.")
	}
}

// outputNoteAPI answers GET, PUT and DELETE of /api/output-note.
func (e *engine) outputNoteAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	if len(parts) != 0 || r.Method != "GET" && r.Method != "PUT" && r.Method != "DELETE" {
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This endpoint does not exist."))
		return
	}
	var err error
	switch r.Method {
	case "GET":
		var look noteLook
		if look, err = lookAtNoteInTime(r, e.savedSettings()); err == nil {
			sendNote(w, look)
		}
	case "PUT":
		err = e.changeNote(w, r, true)
	default:
		err = e.changeNote(w, r, false)
	}
	if err != nil {
		respondError(w, r, err)
	}
}

// savedSettings are the settings as the file has them, also before the restart
// that some of them wait for.
func (e *engine) savedSettings() *settings {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pending
}

// changeNote saves the text of a PUT, or removes the file for a DELETE, and
// answers with the note as it is after that.
func (e *engine) changeNote(w http.ResponseWriter, r *http.Request, save bool) error {
	tag, err := requiredTag(r)
	if err != nil {
		return err
	}
	var input struct {
		Text *string `json:"text"`
	}
	if err = readScheduleBody(w, r, &input); err != nil {
		return err
	}
	if save {
		if input.Text == nil {
			return invalidRequest("Send the text of the note as text.")
		}
		if err = checkOutputNote(*input.Text); err != nil {
			return fieldError("invalid_output_note", "text", "The note cannot be saved: "+err.Error()+".")
		}
	}
	done, err := noteTurn(r.Context())
	if err != nil {
		return err
	}
	defer done()
	s := e.savedSettings() // Read here, so that a path that was just changed in Settings gives another tag.
	look, err := lookAtNoteInTime(r, s)
	switch {
	case err != nil:
		return err
	case look.tag != tag:
		return newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The note changed since it was opened. Read it again and repeat your change.")
	case !save && look.missing:
		sendNote(w, look) // There is nothing to remove.
		return nil
	case !look.view.Editable:
		return newScheduleError(http.StatusConflict, "not_editable", look.view.Problem)
	}
	// The answer is what was just done. Another look could fail, and then a
	// change that was made would be reported as refused.
	if save {
		err = saveNote(look, *input.Text)
		look.view.Text, look.tag = strings.TrimSpace(*input.Text), noteTag(look.view.Path, true, []byte(*input.Text))
	} else {
		if err = os.Remove(look.view.Path); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		look.view.Text, look.tag = look.view.DefaultText, noteTag(look.view.Path, false, nil)
	}
	if err != nil {
		return err
	}
	look.view.IsDefault = look.view.Text == look.view.DefaultText
	sendNote(w, look)
	return nil
}

func sendNote(w http.ResponseWriter, look noteLook) {
	w.Header().Set("ETag", `"`+look.tag+`"`)
	respond(w, look.view)
}

// saveNote writes text as it was sent, because reading trims it. A file that is
// there keeps its mode. An error after the rename means that the file is saved.
func saveNote(look noteLook, text string) error {
	path := look.view.Path
	mode := os.FileMode(0o640)
	if !look.missing {
		mode = look.mode
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	if err := writeNoteFile(path, []byte(text), mode); err != nil && !errors.Is(err, errUnsynced) {
		return err
	}
	return nil
}

// lookAtNoteInTime looks at the disk, which can be a share that does not answer.
// The key has the path, and each call has its own answer.
func lookAtNoteInTime(r *http.Request, s *settings) (noteLook, error) {
	return inFolderTime(r.Context(), "output note "+s.path(s.str("harness", "output_note")), func(context.Context) (noteLook, error) {
		return lookAtNote(s), nil
	})
}

// lookAtNote reads the file of the setting and says what can be done with it.
func lookAtNote(s *settings) noteLook {
	builtin := builtinOutputNote()
	look := noteLook{view: outputNoteView{Text: builtin, DefaultText: builtin, OutputDir: outputDir(s)}}
	setting := s.str("harness", "output_note")
	if setting == "" {
		look.view.Problem = "The Output note setting names no file, so the built-in text is used and the note cannot be edited."
		look.view.IsDefault = true
		look.tag = noteTag("", false, nil)
		return look
	}
	path := s.path(setting)
	look.view.Path = path
	info, statErr := os.Lstat(path)
	raw, readErr := readOutputNote(path)
	look.missing = errors.Is(statErr, fs.ErrNotExist)
	look.tag = noteTag(path, statErr == nil, []byte(raw))
	if info != nil {
		look.mode = info.Mode().Perm()
	}
	if readErr == nil {
		readErr = checkOutputNote(raw)
		if readErr == nil {
			look.view.Text = strings.TrimSpace(raw)
		}
	}
	look.view.IsDefault = look.view.Text == builtin
	look.view.Problem = noteProblem(path, info, statErr, readErr)
	look.view.Editable = look.view.Problem == ""
	return look
}

// noteProblem is why the note cannot be edited, or "". statErr is the look at
// the path itself, and readErr the reading of what is there.
func noteProblem(path string, info os.FileInfo, statErr, readErr error) string {
	switch {
	case errors.Is(statErr, fs.ErrNotExist):
		if danglingLink(filepath.Dir(path)) == "" && folderCreatable(path) {
			return ""
		}
		if folder, err := os.Stat(filepath.Dir(path)); err == nil && folder.IsDir() {
			return "The note file does not exist and NightAgent may not write to its folder, so the built-in text is used."
		}
		return "The note file does not exist and its folder cannot be made here, so the built-in text is used."
	case statErr != nil:
		return "The note file cannot be looked at (" + templateProblem(statErr).Error() + "), so the built-in text is used."
	case info.Mode()&os.ModeSymlink != 0:
		return "The note file is a symbolic link, and saving would replace the link. Name the file it points to in the Output note setting."
	case readErr != nil:
		return "The note file cannot be used (" + templateProblem(readErr).Error() + "), so the built-in text is used. It is not changed here, because it may not be a note."
	case syscall.Access(path, 2) != nil || syscall.Access(filepath.Dir(path), mayWrite) != nil:
		return "NightAgent may not write the note file or its folder."
	}
	return ""
}

// noteTag is the tag of the file: the path, whether it is there, and its bytes.
func noteTag(path string, present bool, content []byte) string {
	hash := sha256.New()
	hash.Write([]byte(path))
	if present {
		hash.Write([]byte("\x00present\x00"))
	} else {
		hash.Write([]byte("\x00missing\x00"))
	}
	hash.Write(content)
	return hex.EncodeToString(hash.Sum(nil))
}
