package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

func filesFolder(name string) string { return promptStem(name) + ".files" }

func contextFolder(s *settings) string {
	path, _ := checkedContextFolder(s)
	return path
}

func checkedContextFolder(s *settings) (string, error) {
	if s.str("folders", "context") == "" {
		return "", nil
	}
	path, err := filepath.Abs(s.folder("context"))
	if err != nil {
		return "", err
	}
	for _, key := range append(slices.Clone(shareFolders), "scheduled") {
		other, err := filepath.Abs(s.folder(key))
		if err != nil {
			return "", err
		}
		if contains(path, other) || contains(other, path) {
			return "", fmt.Errorf("folders.context must be separate from folders.%s", key)
		}
	}
	return path, nil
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
	dir, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return ""
	}
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(64)
		for _, name := range names {
			if !strings.HasPrefix(name, ".") {
				return path
			}
		}
		if err != nil {
			return ""
		}
	}
}
