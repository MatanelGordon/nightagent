package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
)

var (
	errRenameHeld    = newScheduleError(http.StatusConflict, "prompt_held", "A start or another NightAgent has this prompt now, so it cannot be renamed. Try again later.")
	errRenameChanged = newScheduleError(http.StatusConflict, "prompt_changed", "The prompt changed while it was being renamed. Load it again.")
)

// leftBehindError is what could not be removed after a rename or a deletion that took
// place.
type leftBehindError struct{ err error }

func (e *leftBehindError) Error() string { return e.err.Error() }
func (e *leftBehindError) Unwrap() error { return e.err }

// promptRenamer is a source that can rename a prompt while starts of this and
// of other NightAgents go on. The new name appears when its files are complete,
// no start runs both names, and only the version that was listed goes away.
type promptRenamer interface {
	renamePrompt(ctx context.Context, instance string, listed sourceEntry, to string, raw []byte, withFiles bool) error
}

func (e *engine) renameSourcePrompt(ctx context.Context, src source, entries []sourceEntry, listed sourceEntry, to string, raw []byte) error {
	if wrapped, ok := src.(interface{ underlyingSource() source }); ok {
		src = wrapped.underlyingSource()
	}
	withFiles := src.HasFiles(listed.Name) && sourceFilesSharer(entries, listed.Name, to) == ""
	renamer, ok := src.(promptRenamer)
	if !ok {
		if listed.Held {
			return errRenameHeld
		}
		return renameByParts(ctx, src, listed.Name, to, raw, withFiles)
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	instance, err := sourceInstance(s)
	if err != nil {
		return err
	}
	e.enqueueMu.Lock() // The check of the new name and its use belong together.
	defer e.enqueueMu.Unlock()
	return renamer.renamePrompt(ctx, instance, listed, to, raw, withFiles)
}

// sourceWriteError keeps a refusal that says what to do, and turns the rest into
// a source that cannot be reached.
func sourceWriteError(ctx context.Context, err error) error {
	var refusal *scheduleError
	var files *filesError
	if errors.As(err, &refusal) || errors.As(err, &files) || errors.Is(err, fs.ErrExist) {
		return err
	}
	return waitingSourceError(ctx, err)
}

// renamePrompt gives a file its new name with one rename, so there is no moment
// with both names or with none, for whoever looks. The files are copied before
// that and the text is replaced after it. The lock of the inbox keeps starts and
// their claims away; a claim that waits there refuses the rename.
//
// After a crash the prompt has the old name or the new one, with all its files.
// A crash right after the rename leaves the old text under the new name.
func (f *folderSource) renamePrompt(ctx context.Context, _ string, listed sourceEntry, to string, raw []byte, withFiles bool) error {
	lock, err := lockFile(filepath.Join(f.inbox, ".nightagent-claim.lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return errRenameHeld
	}
	if err != nil {
		return f.explain("write to", err)
	}
	defer closeFolderLock(lock)
	holds, err := f.foreignHolds(ctx, "") // No instance, so its own claims count too.
	if err != nil {
		return err
	}
	if _, held := holds[listed.Name]; held {
		return errRenameHeld
	}
	from, target := filepath.Join(f.inbox, listed.Name), filepath.Join(f.inbox, to)
	oldFiles, newFiles := filepath.Join(f.inbox, filesFolder(listed.Name)), filepath.Join(f.inbox, filesFolder(to))
	text, err := stageInboxPrompt(f.inbox, raw)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(text) }()

	var copied *filesManifest
	undo := func(cause error) error {
		if copied == nil {
			return cause
		}
		return errors.Join(cause, os.RemoveAll(newFiles))
	}
	if oldFiles != newFiles {
		if err = mustNotExist(newFiles); err != nil {
			return err
		}
	}
	if withFiles && oldFiles != newFiles {
		staging, err := os.MkdirTemp(f.inbox, ".nightagent-enqueue-*")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(staging) }()
		staged := filepath.Join(staging, "files")
		manifest, err := filesWalk(oldFiles, staged, f.limits)
		if err != nil {
			return err
		}
		if manifest != nil {
			if err = os.Rename(staged, newFiles); err != nil {
				return err
			}
			copied = manifest
		}
	}
	if err = ctx.Err(); err != nil {
		return undo(err)
	}
	if err = f.isListed(from, listed); err == nil {
		err = mustNotExist(target)
	}
	if err == nil {
		err = os.Rename(from, target)
	}
	if err != nil {
		return undo(err)
	}
	// Another program does not know the lock and may have put a new prompt there
	// just before the rename.
	if err = f.isListed(target, listed); err == nil {
		err = os.Rename(text, target)
	}
	if err != nil {
		if back := linkPrompt(target, from); back != nil { // Never over a file that is there by now.
			return errors.Join(err, back)
		}
		return undo(errors.Join(err, os.Remove(target)))
	}
	if err = errors.Join(sharedSync(syncFolder(f.inbox)), f.removeRenamedFiles(oldFiles, copied)); err != nil {
		return &leftBehindError{fmt.Errorf("%s was renamed, but its old files could not be tidied up: %w", listed.Name, err)}
	}
	return nil
}

func mustNotExist(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return &fs.PathError{Op: "rename", Path: path, Err: fs.ErrExist}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// isListed says whether the file at path is still the version that was listed.
func (f *folderSource) isListed(path string, listed sourceEntry) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", errPromptGone, listed.Name)
	}
	if err == nil && (!info.Mode().IsRegular() || folderVersion(info) != listed.Version) {
		return errRenameChanged
	}
	return err
}

// removeRenamedFiles removes the files that were copied to the new name. When
// they changed since, they stay.
func (f *folderSource) removeRenamedFiles(files string, copied *filesManifest) error {
	if copied == nil {
		return nil
	}
	aside, err := os.MkdirTemp(f.inbox, ".nightagent-removing-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(aside) }()
	moved := filepath.Join(aside, "files")
	if err = os.Rename(files, moved); err != nil {
		return err
	}
	if current, err := filesManifestAt(moved, f.limits); err != nil || !sameFilesManifest(copied, current) {
		return errors.Join(err, errors.New("the files changed meanwhile, so they stay"), os.Rename(moved, files))
	}
	return os.RemoveAll(moved)
}

// renameByParts is for a kind of source that has no rename of its own. It writes
// the prompt under its new name, moves its files and removes the original. After a failure it goes back, in time of its own since
// the request may be over, but it never removes the only copy: when it cannot
// see that the original is still there, both stay.
func renameByParts(ctx context.Context, src source, from, to string, raw []byte, moveFiles bool) error {
	if err := src.Put(ctx, to, raw, false); err != nil {
		return err
	}
	moved := false
	var err error
	if moveFiles {
		err = src.MoveFiles(ctx, from, to)
		moved = err == nil
	}
	if err == nil {
		err = src.Remove(ctx, from)
	}
	if err == nil {
		return nil
	}
	back, cancel := sourceTimeout(context.WithoutCancel(ctx), src.Config().Timeout)
	defer cancel()
	left, listErr := src.List(back)
	if listErr != nil {
		return errors.Join(err, listErr)
	}
	if !slices.ContainsFunc(left, func(entry sourceEntry) bool { return entry.Name == from }) {
		if !moveFiles || moved {
			return nil // It was removed, only the answer was lost.
		}
		return err
	}
	if moved {
		if moveErr := src.MoveFiles(back, to, from); moveErr != nil {
			return errors.Join(err, moveErr)
		}
	}
	return errors.Join(err, src.Remove(back, to))
}
