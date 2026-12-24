package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// A path of a source that is something else than a folder.
var (
	errNotFolder  = errors.New("not a folder")
	errFolderLink = errors.New("a link")
)

func (f *folderSource) Check(ctx context.Context) sourceHealth {
	var health sourceHealth
	started := time.Now()
	err := folderAnswer(ctx, func() error { return statFolder(f.root()) })
	if !health.add(checkReach, f.rootProblem(err), started) {
		return health
	}
	started = time.Now()
	err = folderAnswer(ctx, func() error { _, listErr := f.List(ctx); return listErr })
	if !health.add(checkList, f.inboxProblem("read", err), started) {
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
	health.add(checkWrite, f.inboxProblem("write to", err), started)
	if f.outputs != "" {
		started = time.Now()
		err = folderAnswer(ctx, func() error {
			if err := f.ensureOutputs(); err != nil {
				return err
			}
			return probeFolder(f.outputs)
		})
		health.add(checkOutputs, folderProblem(f.outputs, "write to", err, "Create it, or change the outputs."), started)
	}
	return health
}

// ensureOutputs makes the outputs folder when it is missing. It makes that one
// folder only: a root that is missing may be a share that is not mounted, and a
// link below the root could lead out of the source.
func (f *folderSource) ensureOutputs() error {
	info, err := os.Lstat(f.outputs)
	if errors.Is(err, fs.ErrNotExist) {
		if err = f.outputsParent(); err != nil {
			return err
		}
		if err = os.Mkdir(f.outputs, 0750); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err = os.Lstat(f.outputs)
	}
	if err != nil {
		return err
	}
	return realFolder(info)
}

// outputsParent says why the outputs folder may not be made: its root or a
// folder between them is missing, or one of those between is a link.
func (f *folderSource) outputsParent() error {
	root := filepath.Clean(folderRoot(f.config, f.s))
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errNotFolder
	}
	for dir := filepath.Dir(f.outputs); dir != root && contains(root, dir); dir = filepath.Dir(dir) {
		if info, err = os.Lstat(dir); err != nil {
			return err
		}
		if err = realFolder(info); err != nil {
			return err
		}
	}
	return nil
}

func realFolder(info fs.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		return errFolderLink
	}
	if !info.IsDir() {
		return errNotFolder
	}
	return nil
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

// folderError is an error of a source's folder with the sentence that the
// connection test has for it. Its text and identity stay those of the error.
type folderError struct {
	error
	problem string
}

func (e *folderError) Unwrap() error { return e.error }

// sourceProblem is what a person reads about an error of a source: the sentence
// of the connection test when there is one, else the error.
func sourceProblem(err error) string {
	var folder *folderError
	if errors.As(err, &folder) {
		return folder.problem
	}
	return fieldText(err)
}

// sourceUnavailable is the answer for a source that cannot be used now.
func sourceUnavailable(err error) *scheduleError {
	message := "This source cannot be reached now."
	var folder *folderError
	if errors.As(err, &folder) {
		message = folder.problem
	}
	issue := newScheduleError(http.StatusServiceUnavailable, "source_unavailable", message)
	issue.Retryable = true
	return issue
}

// explain adds the sentence to an error of action in the inbox. As in the
// connection test, a missing root counts before a missing inbox.
func (f *folderSource) explain(action string, err error) error {
	problem := f.rootProblem(statFolder(f.root()))
	if problem == "" {
		problem = f.inboxProblem(action, err)
	}
	return &folderError{error: err, problem: problem}
}

func (f *folderSource) root() string {
	if f.config.ID == defaultSourceID {
		return f.inbox
	}
	return folderRoot(f.config, f.s)
}

func statFolder(path string) error {
	info, err := os.Stat(path)
	if err == nil && !info.IsDir() {
		err = errNotFolder
	}
	return err
}

func (f *folderSource) rootProblem(err error) string {
	return folderProblem(f.root(), "open", err, "Check the path, and that the folder is mounted.")
}

func (f *folderSource) inboxProblem(action string, err error) string {
	return folderProblem(f.inbox, action, err, "Create it, or change the inbox.")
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
