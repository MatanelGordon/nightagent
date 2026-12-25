package main

import (
	"bytes"
	"cmp"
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
		Hint:    "The copies are safe in the old folder. Check that its disk is mounted, that both folders can be read and written and that there is free space, then restart NightAgent.",
		Fields:  []fieldDef{field("from", "The folder before"), field("to", "The folder now"), field("runs", "The runs copied before the problem")}})
)

// bringHistory runs before the loop and the server start, so nothing else uses
// the archive.
func (e *engine) bringHistory() {
	now := folderPath(e.s, "archive")
	before, err := readHistoryMarker(e.s)
	if err != nil {
		e.historyMarkerFailed(err)
		return
	}
	var left, read []string
	for _, from := range before {
		if from == now {
			continue
		}
		copied, err := e.copyHistory(from, now)
		if copied > 0 {
			events.emit(historyCopied, where{}, fmt.Sprintf("The prompt copies of %d runs were copied from %s to %s", copied, from, now), fields{"from": from, "to": now, "runs": copied})
		}
		if err != nil {
			e.historyNotCopied(fmt.Sprintf("Some prompt copies are still only in %s, so History does not show them", from), from, copied, err)
			left = append(left, from)
			continue
		}
		read = append(read, from)
	}
	// The mount point of a disk that is away looks like an empty folder, so a
	// folder is done only once nothing is missing.
	if missing := e.historyMissing(now); missing > 0 {
		for _, from := range read {
			if len(left) == 0 {
				e.historyNotCopied(fmt.Sprintf("The prompt copies of %d runs are neither in %s nor in %s", missing, from, now), from, 0, errors.New("they are not there. If the folder is on a disk that is not mounted, mount it"))
			}
			left = append(left, from)
		}
	}
	if err = writeHistoryMarker(e.s, before, left); err != nil {
		e.historyMarkerFailed(err)
	}
}

func historyMarker(s *settings) string { return filepath.Join(s.folder("results"), historyFolderFile) }

func readHistoryMarker(s *settings) ([]string, error) {
	b, err := os.ReadFile(historyMarker(s))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' }), err
}

// writeHistoryMarker names the folders with copies to fetch and the one in use,
// unless before, what the marker says now, is the same.
func writeHistoryMarker(s *settings, before, left []string) error {
	now := folderPath(s, "archive")
	wanted := append(slices.DeleteFunc(slices.Clone(left), func(path string) bool { return path == now }), now)
	if slices.Equal(wanted, before) {
		return nil
	}
	path := historyMarker(s)
	return savedError(path, atomic(path, []byte(strings.Join(wanted, "\n")+"\n"), 0600))
}

// recordHistoryFolder makes sure that the marker names the folder that a new run
// writes its copies to. A later change of folders.archive finds them by it.
func recordHistoryFolder(s *settings) error {
	before, err := readHistoryMarker(s)
	if err != nil {
		return err
	}
	return writeHistoryMarker(s, before, before)
}

func (e *engine) historyNotCopied(message, from string, copied int, err error) {
	events.emit(historyCopyFailed, where{}, message, fields{"from": from, "to": folderPath(e.s, "archive"), "runs": copied, "err": err})
}

func (e *engine) historyMarkerFailed(err error) {
	from := historyMarker(e.s)
	e.historyNotCopied(fmt.Sprintf("%s, which names the earlier History folders, could not be read or written. No run starts until it can", from), from, 0, err)
}

// historyMissing counts the runs that history keeps and whose copies are not all
// in root.
func (e *engine) historyMissing(root string) (runs int) {
	for _, r := range e.runs {
		folder := filepath.Join(root, r.ID)
		if r.Archive == nil && slices.ContainsFunc(r.Steps, func(p *step) bool {
			info, err := os.Lstat(filepath.Join(folder, p.Name))
			return err != nil || !info.Mode().IsRegular() || p.Files != nil && checkFilesShape(filepath.Join(folder, ".files", p.Name), p.Files) != nil
		}) {
			runs++
		}
	}
	return runs
}

// copyHistory copies what from has of the runs that history keeps and to does
// not have yet. It goes on after a problem with one run and returns the first.
func (e *engine) copyHistory(from, to string) (copied int, err error) {
	switch real, target := resolvedFolder(from), resolvedFolder(to); {
	case real == target:
		return 0, nil
	case contains(real, target): // The copy would copy itself.
		return 0, fmt.Errorf("%s is inside it", to)
	}
	for _, r := range e.runs {
		source := filepath.Join(from, r.ID)
		if _, statErr := os.Lstat(source); r.Archive != nil || errors.Is(statErr, fs.ErrNotExist) {
			continue
		}
		files, runErr := copyHistoryRun(source, filepath.Join(to, r.ID))
		if files > 0 && runErr == nil {
			copied++
		}
		err = cmp.Or(err, runErr)
	}
	return copied, cmp.Or(err, syncRunFolder(to))
}

// copyHistoryRun copies the files of one run that to does not have, so it also
// completes a copy that was cut short or made by hand. The files of a prompt
// come before the prompt, which History shows as soon as it is there.
func copyHistoryRun(from, to string) (copied int, err error) {
	var folders, files []string
	err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		switch { // History shows no links or devices.
		case entry.IsDir():
			folders = append(folders, rel)
		case entry.Type().IsRegular():
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	for _, rel := range folders {
		if err = os.MkdirAll(filepath.Join(to, rel), 0750); err != nil {
			return 0, err
		}
	}
	tmp, err := os.MkdirTemp(filepath.Dir(to), ".snapshot-*") // A later sweep removes it after a crash.
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	ownFiles := func(rel string) int {
		if strings.HasPrefix(rel, ".files"+string(filepath.Separator)) {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(files, func(a, b string) int { return ownFiles(a) - ownFiles(b) })
	for _, rel := range files {
		made, err := copyHistoryFile(filepath.Join(from, rel), filepath.Join(to, rel), filepath.Join(tmp, "copy"))
		if err != nil {
			return copied, err
		}
		if made {
			copied++
		}
	}
	slices.Reverse(folders)
	for _, rel := range folders { // Also when nothing was missing: an earlier start can have failed here.
		if err = syncRunFolder(filepath.Join(to, rel)); err != nil {
			return copied, err
		}
	}
	return copied, nil
}

// copyHistoryFile copies a file that is not there yet. It is written as tmp and
// gets its name once it is on the disk.
func copyHistoryFile(from, to, tmp string) (made bool, err error) {
	source, err := os.Open(from)
	if err != nil {
		return false, err
	}
	defer func() { _ = source.Close() }()
	info, err := source.Stat()
	if err != nil {
		return false, err
	}
	if there, err := os.Lstat(to); err == nil {
		same := there.Mode().IsRegular() && there.Size() == info.Size()
		if same {
			same, err = sameContent(source, to)
		}
		if err == nil && !same {
			err = fmt.Errorf("%s and %s differ. Remove the wrong one", from, to)
		}
		return false, err
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err = writeHistoryFile(source, info, tmp); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, to)
}

// sameContent compares a file with another of the same size.
func sameContent(source io.Reader, path string) (bool, error) {
	other, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = other.Close() }()
	a, b := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		n, err := io.ReadFull(source, a)
		m, otherErr := io.ReadFull(other, b)
		if !bytes.Equal(a[:n], b[:m]) {
			return false, nil
		}
		for _, err := range []error{err, otherErr} {
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				return false, err
			}
		}
		if err != nil {
			return true, nil
		}
	}
}

func writeHistoryFile(source io.Reader, info fs.FileInfo, path string) (err error) {
	target, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, target.Close()) }()
	size, err := io.Copy(target, source)
	if err == nil && size != info.Size() {
		err = fmt.Errorf("copy %s: %d of %d bytes", info.Name(), size, info.Size())
	}
	if err == nil {
		err = target.Sync()
	}
	return err
}
