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
	"syscall"
)

func filesFolder(name string) string { return promptStem(name) + ".files" }

// filesSharer names another waiting file whose files folder is the same as
// that of name, such as report.txt beside report.md, or "". Names are compared
// as foldedName compares queue names, since a disk that ignores case or Unicode
// normalization keeps Report.files and report.files as one folder. Such a folder
// belongs to neither: nothing moves, removes or changes it on behalf of one of
// them, and no folder moves onto it. Files named in except are left out.
func filesSharer(inbox, name string, except ...string) (string, error) {
	entries, err := os.ReadDir(inbox)
	if err != nil {
		return "", err
	}
	folder := foldedName(filesFolder(name))
	for _, entry := range entries {
		other := entry.Name()
		if other != name && !slices.Contains(except, other) && entry.Type().IsRegular() && safeName(other) && foldedName(filesFolder(other)) == folder {
			return other, nil
		}
	}
	return "", nil
}

func contextFolder(s *settings) string {
	path, _ := checkedContextFolder(s)
	return path
}

// checkedContextFolder is the context folder when it is apart from the share's
// other folders, compared as written and with links resolved, so a linked
// parent cannot place it inside one of them.
func checkedContextFolder(s *settings) (string, error) {
	if s.str("folders", "context") == "" {
		return "", nil
	}
	path, err := filepath.Abs(s.folder("context"))
	if err != nil {
		return "", err
	}
	real := resolvedFolder(path)
	for _, key := range append(slices.Clone(shareFolders), "scheduled") {
		other, err := filepath.Abs(s.folder(key))
		if err != nil {
			return "", err
		}
		otherReal := resolvedFolder(other)
		if contains(path, other) || contains(other, path) || contains(real, otherReal) || contains(otherReal, real) {
			return "", fmt.Errorf("folders.context must be separate from folders.%s", key)
		}
	}
	return path, nil
}

// resolvedFolder resolves the links in the part of an absolute path that can
// be resolved and keeps the rest as written, so a folder not made yet compares
// by where it will be made.
func resolvedFolder(path string) string {
	var rest []string
	for current := path; ; current = filepath.Dir(current) {
		if real, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(append([]string{real}, rest...)...)
		}
		if filepath.Dir(current) == current {
			return path
		}
		rest = append([]string{filepath.Base(current)}, rest...)
	}
}

func (e *engine) prepareContext() { e.ensureContext(true) }

// Retry creation on every save, but report an unavailable path only at
// startup and when the operator changes it.
func (e *engine) ensureContext(report bool) {
	path, err := checkedContextFolder(e.s)
	if err == nil && path == "" {
		return
	}
	if err == nil {
		var info fs.FileInfo
		info, err = os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			err = os.MkdirAll(path, 0750)
			if err == nil {
				info, err = os.Lstat(path)
			}
		}
		if err == nil && !info.IsDir() {
			err = errors.New("the context path is not a real folder")
		}
	}
	if err != nil && report {
		e.noteContextUnavailable(e.s.folder("context"), err)
	}
}

func (e *engine) noteContextUnavailable(path string, err error) {
	events.emit(promptContextUnavailable, where{}, "The shared context folder is unavailable: "+err.Error(), fields{"file": path, "err": err})
}

func availableContext(s *settings) string {
	path := contextFolder(s)
	if path == "" {
		return ""
	}
	if visible, err := hasVisibleEntry(path); err != nil || !visible {
		return ""
	}
	return path
}

// hasVisibleEntry says whether the folder at path, which must not be a link,
// has an entry whose name does not begin with a dot.
func hasVisibleEntry(path string) (bool, error) {
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Close() }()
	for {
		names, err := dir.Readdirnames(64)
		if slices.ContainsFunc(names, func(name string) bool { return !strings.HasPrefix(name, ".") }) {
			return true, nil
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}
