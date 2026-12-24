package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// When folders.archive names another folder, the copies of the runs so far are
// still in the old one. bringHistory copies them at the next start, before any
// run begins. It never changes the old folder.

// historyFolderFile, in folders.results, has the folders that held history, one
// on each line: those whose copies are still to be fetched, then the one in use.
const historyFolderFile = ".history-folder"

var (
	historyCopied = define(eventDef{Name: "history.copied", Level: "info",
		Meaning: "folders.archive changed, and the prompt copies of earlier runs were copied to the new folder. The old folder is as it was",
		Fields:  []fieldDef{field("from", "The folder before"), field("to", "The folder now"), field("runs", "The runs copied")}})
	historyCopyFailed = define(eventDef{Name: "history.copy_failed", Level: "warn",
		Meaning: "folders.archive changed, but not all prompt copies of earlier runs could be copied to the new folder. The next start tries again",
		Hint:    "The copies are safe in the old folder. Check that both folders can be read and written and that there is free space, then restart NightAgent.",
		Fields:  []fieldDef{field("from", "The folder before"), field("to", "The folder now"), field("runs", "The runs copied before the problem")}})
)

// bringHistory runs before the loop and the server start, so nothing else uses
// the archive.
func (e *engine) bringHistory() {
	marker := filepath.Join(e.s.folder("results"), historyFolderFile)
	now := folderPath(e.s, "archive")
	b, err := os.ReadFile(marker)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.historyNotCopied(marker, now, 0, err)
		return
	}
	var left []string
	for _, from := range strings.Split(string(b), "\n") {
		if from == "" || from == now || slices.Contains(left, from) {
			continue
		}
		copied, err := e.copyHistory(from, now)
		if err != nil {
			e.historyNotCopied(from, now, copied, err)
			left = append(left, from)
		} else if copied > 0 {
			events.emit(historyCopied, where{}, fmt.Sprintf("The prompt copies of %d runs were copied from %s to %s", copied, from, now), fields{"from": from, "to": now, "runs": copied})
		}
	}
	wanted := strings.Join(append(left, now), "\n") + "\n"
	if wanted == string(b) {
		return
	}
	if err = atomic(marker, []byte(wanted), 0600); err != nil {
		e.historyNotCopied(marker, now, 0, savedError(marker, err))
	}
}

func (e *engine) historyNotCopied(from, to string, copied int, err error) {
	events.emit(historyCopyFailed, where{}, fmt.Sprintf("Some prompt copies are still only in %s, so History does not show them", from), fields{"from": from, "to": to, "runs": copied, "err": err})
}

// copyHistory copies each run that history keeps and that to does not have yet.
func (e *engine) copyHistory(from, to string) (copied int, err error) {
	var wanted []string
	for _, r := range e.runs {
		if _, err = os.Lstat(filepath.Join(to, r.ID)); r.Archive == nil && errors.Is(err, fs.ErrNotExist) {
			wanted = append(wanted, r.ID)
		}
	}
	if len(wanted) == 0 {
		return 0, nil
	}
	if _, err = os.Stat(from); err != nil { // Such as a disk that is not mounted.
		return 0, err
	}
	for _, id := range wanted {
		err = copyHistoryRun(filepath.Join(from, id), filepath.Join(to, id))
		if errors.Is(err, errNotKept) {
			continue
		}
		if err != nil {
			return copied, err
		}
		copied++
	}
	return copied, nil
}

var errNotKept = errors.New("the old folder has no copies of this run")

// copyHistoryRun copies one run under a name that a later start removes, and
// gives it its own name once every file is on the disk.
func copyHistoryRun(from, to string) error {
	if _, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
		return errNotKept
	}
	tmp, err := os.MkdirTemp(filepath.Dir(to), ".snapshot-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var folders []string
	err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(tmp, rel)
		switch {
		case entry.IsDir():
			folders = append(folders, target)
			return os.MkdirAll(target, 0750)
		case entry.Type().IsRegular():
			return copyHistoryFile(path, target)
		}
		return nil // History shows no links or devices.
	})
	if err != nil {
		return err
	}
	slices.Reverse(folders)
	for _, folder := range folders {
		if err = syncRunFolder(folder); err != nil {
			return err
		}
	}
	if err = os.Rename(tmp, to); err != nil {
		return err
	}
	return syncRunFolder(filepath.Dir(to))
}

func copyHistoryFile(from, to string) (err error) {
	source, err := os.Open(from)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	target, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, target.Close()) }()
	size, err := io.Copy(target, source)
	if err == nil && size != info.Size() {
		err = fmt.Errorf("copy %s: %d of %d bytes", from, size, info.Size())
	}
	if err == nil {
		err = target.Sync()
	}
	return err
}
