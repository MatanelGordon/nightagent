package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// A path of a source that is something else than a folder.
var (
	errNotFolder  = errors.New("not a folder")
	errFolderLink = errors.New("a link")
)

func (f *folderSource) Check(ctx context.Context) sourceHealth {
	var health sourceHealth
	root := f.inbox
	if f.config.ID != defaultSourceID {
		root = folderRoot(f.config, f.s)
	}
	started := time.Now()
	err := folderAnswer(ctx, func() error {
		info, err := os.Stat(root)
		if err == nil && !info.IsDir() {
			err = errNotFolder
		}
		return err
	})
	if !health.add(checkReach, folderProblem(root, "open", err, "Check the path, and that the folder is mounted."), started) {
		return health
	}
	started = time.Now()
	err = folderAnswer(ctx, func() error { _, listErr := f.List(ctx); return listErr })
	if !health.add(checkList, folderProblem(f.inbox, "read", err, "Create it, or change the inbox."), started) {
		return health
	}
	if f.config.ReadOnly {
		if f.outputs != "" {
			health.Warnings = append(health.Warnings, outputsNotTested)
		}
		return health
	}
	started = time.Now()
	err = folderAnswer(ctx, func() error { return probeFolder(f.inbox) })
	health.add(checkWrite, folderProblem(f.inbox, "write to", err, "Create it, or change the inbox."), started)
	if f.outputs != "" {
		started = time.Now()
		err = folderAnswer(ctx, func() error {
			// As publishFolderOutputs asks for it.
			info, err := os.Lstat(f.outputs)
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return errFolderLink
			}
			if !info.IsDir() {
				return errNotFolder
			}
			return probeFolder(f.outputs)
		})
		health.add(checkOutputs, folderProblem(f.outputs, "write to", err, "Create it, or change the outputs."), started)
	}
	return health
}

// folderAnswer runs f until ctx ends. A share whose server is gone can block a
// file operation for good; f then ends by itself later, if ever.
func folderAnswer(ctx context.Context, f func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// probeFolder writes a new file with a random name into dir and deletes it.
// The name is only taken when it is free, so no other file is touched.
func probeFolder(dir string) error {
	probe, err := os.CreateTemp(dir, ".nightagent-source-check-*")
	if err != nil {
		return err
	}
	_, err = probe.WriteString("NightAgent tests this source.\n")
	err = errors.Join(err, probe.Close())
	if removeErr := os.Remove(probe.Name()); removeErr != nil {
		return &probeLeftError{path: probe.Name(), err: removeErr}
	}
	return err
}

// folderProblem is a sentence about what could not be done with a folder, or
// "". missing is what to do when it does not exist.
func folderProblem(path, action string, err error, missing string) string {
	var left *probeLeftError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &left):
		return fmt.Sprintf("NightAgent can write to %s, but not delete there. The test file %s is still there.", path, left.path)
	case errors.Is(err, errNotFolder):
		return path + " is not a folder."
	case errors.Is(err, errFolderLink):
		return path + " is a link. Use the folder it points to."
	case errors.Is(err, fs.ErrNotExist):
		return path + " does not exist. " + missing
	case errors.Is(err, fs.ErrPermission):
		return fmt.Sprintf("NightAgent may not %s %s. Check the permissions.", action, path)
	case errors.Is(err, context.DeadlineExceeded):
		return path + " did not answer in time."
	case errors.Is(err, context.Canceled):
		return "The test was stopped before " + path + " answered."
	}
	var detail *fs.PathError
	if errors.As(err, &detail) {
		err = detail.Err
	}
	return fmt.Sprintf("NightAgent could not %s %s: %s.", action, path, oneLine(err.Error()))
}
