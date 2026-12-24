package main

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
)

// queueSourceRead is a test hook: scheduling has read its prompts and has not
// copied their files yet.
var queueSourceRead = func() {}

// queueFilesStaged is a test hook: scheduling has copied the files of its
// prompts and has not taken e.mu to commit them yet.
var queueFilesStaged = func() {}

// waitingSourcesKept checks under e.mu, just before the queue commit, that
// each scheduled waiting file is still the unchanged file that was read and
// that its files folder still has exactly the files that were copied: none
// when entries[i] has no files. A rename, delete or upload of a waiting prompt
// holds e.mu too, so the commit is on one side of it: otherwise the prompt is
// gone (404) or it or its files changed (400).
func waitingSourcesKept(inbox string, candidates []queueCandidate, entries []queueEntry, lim filesLimits) error {
	for i, c := range candidates {
		if c.waiting == nil {
			continue
		}
		now, err := os.Lstat(filepath.Join(inbox, c.file))
		if errors.Is(err, fs.ErrNotExist) {
			return newScheduleError(http.StatusNotFound, "not_found", "This waiting file does not exist.")
		}
		same := err == nil && os.SameFile(c.waiting, now) && now.Size() == c.waiting.Size() && now.ModTime().Equal(c.waiting.ModTime())
		if same {
			current, err := filesManifestAt(filepath.Join(inbox, filesFolder(c.file)), lim)
			same = err == nil && sameFilesManifest(current, entries[i].Files)
		}
		if !same {
			return invalidRequest("The waiting file or its files changed while they were being scheduled. Try again.")
		}
	}
	return nil
}

func (e *engine) readWaitingPrompt(source, name string) ([]byte, fs.FileInfo, error) {
	if source != "" {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", "This source does not exist.")
	}
	if err := queueNameError(name); err != nil {
		return nil, nil, err
	}
	e.mu.Lock()
	root := e.s.folder("inbox")
	e.mu.Unlock()
	path := filepath.Join(root, name)
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, newScheduleError(http.StatusNotFound, "not_found", "This waiting file does not exist.")
	}
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, invalidRequest("The waiting file must be a regular file, not a link, folder, or pipe.")
	}
	if before.Size() > maxRequestBytes {
		return nil, before, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The waiting prompt is over 8 MiB.")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, before, err
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil {
		return nil, before, err
	}
	if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return nil, before, invalidRequest("The waiting file changed while it was being read.")
	}
	raw, err := readWaitingFile(io.LimitReader(f, maxRequestBytes+1))
	if err != nil {
		return nil, before, err
	}
	if len(raw) > maxRequestBytes {
		return nil, before, newScheduleError(http.StatusRequestEntityTooLarge, "too_large", "The waiting prompt is over 8 MiB.")
	}
	// An editor that saves the file in place during the read can leave a mixture
	// of two versions, so the bytes count only when the file stayed as it was.
	done, err := f.Stat()
	if err != nil {
		return nil, before, err
	}
	if int64(len(raw)) != after.Size() || done.Size() != after.Size() || !done.ModTime().Equal(after.ModTime()) {
		return nil, before, invalidRequest("The waiting file changed while it was being read.")
	}
	return raw, after, nil
}

// readWaitingFile reads an open waiting file. Tests replace it.
var readWaitingFile = io.ReadAll
