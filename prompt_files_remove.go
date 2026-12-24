package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Removing a waiting prompt together with its files folder takes three steps
// in the inbox, all under e.mu:
//
//  1. The folder is renamed to .nightagent-removing-<stem>-<n> and the inbox
//     synced. The prompt still exists, so if NightAgent stops here the next
//     start gives the folder back to it.
//  2. The prompt is removed; if that fails, the folder is renamed back.
//  3. The folder is renamed to .nightagent-removed-<stem>-<n> and deleted.
//     A stop or a failed delete leaves only a name that is always deleted,
//     never a folder that a later prompt of that name would take.
const (
	filesRemovingPrefix = ".nightagent-removing-"
	filesRemovedPrefix  = ".nightagent-removed-"
)

// setFilesAside is step 1 for the waiting prompt name: it gives the name the
// folder now has, or "" when there is no files folder to remove.
func setFilesAside(inbox, name string) (string, error) {
	folder := filepath.Join(inbox, filesFolder(name))
	info, err := os.Lstat(folder)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	removing, err := os.MkdirTemp(inbox, filesRemovingPrefix+promptStem(name)+"-*")
	if err != nil {
		return "", err
	}
	if err = os.Remove(removing); err == nil {
		err = os.Rename(folder, removing)
	}
	if err != nil {
		return "", err
	}
	if err = syncFolder(inbox); err != nil {
		return "", errors.Join(err, os.Rename(removing, folder))
	}
	return removing, nil
}

// putFilesBack undoes step 1 after the prompt could not be removed.
func putFilesBack(inbox, name, removing string) error {
	if removing == "" {
		return nil
	}
	return os.Rename(removing, filepath.Join(inbox, filesFolder(name)))
}

// dropFilesAside is step 3, once the prompt is removed. Its error is only
// that the files could not all be deleted yet; they belong to no prompt.
func dropFilesAside(removing string) error {
	if removing == "" {
		return nil
	}
	removed := filepath.Join(filepath.Dir(removing), filesRemovedPrefix+strings.TrimPrefix(filepath.Base(removing), filesRemovingPrefix))
	if err := os.Rename(removing, removed); err != nil {
		// The prompt is gone, so a start would delete this folder too.
		return os.RemoveAll(removing)
	}
	return os.RemoveAll(removed)
}

// settleFilesAside finishes a removal that was cut off in step 1 or 2. The
// folder goes back to its prompt while that prompt still waits and nothing
// took the folder's name; it is deleted when no waiting file can own it, and
// otherwise left as it is. It reports whether path was such a folder.
func settleFilesAside(inbox, path string) bool {
	name := filepath.Base(path)
	if !strings.HasPrefix(name, filesRemovingPrefix) {
		return false
	}
	rest := strings.TrimPrefix(name, filesRemovingPrefix)
	cut := strings.LastIndex(rest, "-")
	if cut <= 0 {
		return false
	}
	folder := rest[:cut] + ".files"
	owner, err := filesSharer(inbox, folder)
	switch {
	case err != nil:
	case owner == "":
		_ = os.RemoveAll(path)
	default:
		if _, err := os.Lstat(filepath.Join(inbox, folder)); errors.Is(err, fs.ErrNotExist) {
			_ = os.Rename(path, filepath.Join(inbox, folder))
		}
	}
	return true
}
