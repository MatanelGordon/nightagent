package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Between the last look at a prompt that ran and its removal, someone can put
// another one in its place. So nothing is deleted by its name in the inbox:
//
//  1. The prompt and its files folder are renamed into a new hidden folder
//     asidePrefix<instance>-<n> of the inbox. No prompt has such a name.
//  2. What was moved is compared with what the run took. Anything else goes back,
//     but never over something that is there by now.
//  3. The folder is renamed to asideRunPrefix<instance>-<n>, which says that its
//     content ran, and deleted.
//
// After a crash the next start of the same instance settles both kinds.
const (
	asidePrefix    = ".nightagent-taken-"
	asideRunPrefix = filesRemovedPrefix
)

var (
	errTakenChanged = errors.New("the prompt changed after the run took it")
	errAsideNewer   = errors.New("a newer prompt or files folder has this name")
)

// removeTaken removes exactly the prompt and the files that a run took.
func (f *folderSource) removeTaken(ctx context.Context, instance string, taken folderTaken) error {
	instance = instanceName(instance)
	dir, err := os.MkdirTemp(f.inbox, asidePrefix+instance+"-*")
	if err != nil {
		return err
	}
	if err = os.Rename(filepath.Join(f.inbox, taken.Name), filepath.Join(dir, taken.Name)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = fmt.Errorf("%w: %s", errPromptGone, taken.Name)
		}
		return errors.Join(err, os.Remove(dir))
	}
	if err = f.checkAside(ctx, dir, taken); err != nil {
		if backErr := f.putAsideBack(dir); backErr != nil {
			err = fmt.Errorf("%w; it is kept in %s and goes back at a later start: %w", err, dir, backErr)
		}
		return err
	}
	ran := filepath.Join(f.inbox, asideRunPrefix+strings.TrimPrefix(filepath.Base(dir), asidePrefix))
	if err = os.Rename(dir, ran); err != nil {
		return err // The claim stays, so the next start puts it back and removes it again.
	}
	// The prompt is out of the way for good. What cannot be deleted now is
	// deleted at the next start.
	_ = os.RemoveAll(ran)
	return nil
}

// checkAside moves the files folder after its prompt, and compares both with
// what the run took.
func (f *folderSource) checkAside(ctx context.Context, dir string, taken folderTaken) error {
	if taken.created != nil {
		info, err := os.Lstat(filepath.Join(dir, taken.Name))
		if err != nil {
			return err
		}
		if !os.SameFile(info, taken.created) {
			return errTakenChanged
		}
	}
	aside := &folderSource{config: f.config, s: f.s, inbox: dir, limits: f.limits}
	_, entry, err := aside.read(ctx, sourceEntry{Name: taken.Name})
	if err != nil {
		return err
	}
	if !sameFolderPrompt(taken, takenFromEntry(entry, "")) {
		return errTakenChanged
	}
	folder := filesFolder(taken.Name)
	// A folder that a waiting file maps to stays with it. That can be another
	// file, or a new prompt with this name.
	if owner, err := filesSharer(f.inbox, folder); err != nil || owner != "" {
		return err
	}
	from, to := filepath.Join(f.inbox, folder), filepath.Join(dir, folder)
	if err = os.Rename(from, to); errors.Is(err, fs.ErrNotExist) {
		if taken.Files != nil {
			return errTakenChanged
		}
		return nil
	}
	if err != nil {
		return err
	}
	if owner, err := filesSharer(f.inbox, folder); err != nil || owner != "" {
		return errors.Join(err, renameFree(to, from)) // The new prompt came just now.
	}
	manifest, err := filesManifestAt(to, f.limits)
	if err != nil {
		return err
	}
	if !sameFilesManifest(taken.Files, manifest) {
		return errTakenChanged
	}
	return nil
}

// renameFree renames a folder unless something has the new name.
func renameFree(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return errAsideNewer
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(from, to)
}

// putAsideBack gives a folder of step 1 back to the inbox: its files first, so
// that the prompt never waits without them. When something newer has one of the
// names, both stay aside and the error is errAsideNewer.
func (f *folderSource) putAsideBack(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	prompt, folder := "", ""
	for _, entry := range entries {
		if entry.IsDir() {
			folder = entry.Name()
		} else {
			prompt = entry.Name()
		}
	}
	from, to := filepath.Join(dir, prompt), filepath.Join(f.inbox, prompt)
	if prompt != "" {
		here, err := os.Lstat(to)
		if err == nil {
			moved, movedErr := os.Lstat(from)
			if movedErr != nil {
				return movedErr
			}
			if !os.SameFile(here, moved) {
				return errAsideNewer
			}
			// A crash came between the link and the removal below.
			if err = os.Remove(from); err != nil {
				return err
			}
			prompt = ""
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if folder != "" {
		if err = renameFree(filepath.Join(dir, folder), filepath.Join(f.inbox, folder)); err != nil {
			return err
		}
	}
	if prompt != "" {
		if err = linkPrompt(from, to); err == nil {
			err = os.Remove(from)
		} else if !errors.Is(err, fs.ErrExist) {
			err = renameFree(from, to) // The share has no hard links.
		}
		if err != nil {
			if errors.Is(err, fs.ErrExist) {
				err = errAsideNewer
			}
			if folder != "" {
				err = errors.Join(err, os.Rename(filepath.Join(f.inbox, folder), filepath.Join(dir, folder)))
			}
			return err
		}
	}
	return os.Remove(dir)
}

// settleAsides ends the removals of this instance that a crash cut off. Prompts
// go back to the inbox, where the claims decide about them as about any other.
// One that cannot go back, because something newer has its name, is deleted when
// it ran, and otherwise waits aside until the name is free.
func (f *folderSource) settleAsides(ctx context.Context, start sourceStart, ledger []folderTaken) error {
	entries, err := os.ReadDir(f.inbox)
	if err != nil {
		return f.explain("read", err)
	}
	instance := instanceName(start.Instance)
	for _, entry := range entries {
		if err = ctx.Err(); err != nil {
			return err
		}
		dir := filepath.Join(f.inbox, entry.Name())
		if !entry.IsDir() {
			continue
		}
		if strings.HasPrefix(entry.Name(), asideRunPrefix+instance+"-") {
			_ = os.RemoveAll(dir) // It belongs to no prompt. The next start tries again.
			continue
		}
		if !strings.HasPrefix(entry.Name(), asidePrefix+instance+"-") {
			continue
		}
		err = f.putAsideBack(dir)
		if errors.Is(err, errAsideNewer) {
			err = nil
			if f.asideRan(ctx, dir, start, ledger) {
				err = os.RemoveAll(dir)
			}
		}
		if err != nil {
			return fmt.Errorf("a prompt that was being removed could not be put back from %s: %w", dir, err)
		}
	}
	return nil
}

// asideRan says whether a folder of step 1 holds what a run took.
func (f *folderSource) asideRan(ctx context.Context, dir string, start sourceStart, ledger []folderTaken) bool {
	aside := &folderSource{config: f.config, s: f.s, inbox: dir, limits: f.limits}
	for _, taken := range ledger {
		if taken.Source != "" && taken.Source != f.config.ID || taken.Token != "" && !start.ran(taken.Token, taken.Name) {
			continue
		}
		_, entry, err := aside.read(ctx, sourceEntry{Name: taken.Name})
		if err != nil || !sameFolderPrompt(taken, takenFromEntry(entry, "")) {
			continue
		}
		files, err := filesManifestAt(filepath.Join(dir, filesFolder(taken.Name)), f.limits)
		if err == nil && (files == nil || sameFilesManifest(files, taken.Files)) {
			return true
		}
	}
	return false
}
