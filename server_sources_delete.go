package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

var errDeleteChanged = newScheduleError(http.StatusConflict, "prompt_changed", "The prompt changed while it was being deleted. Load it again.")

func (e *engine) deleteSourcePrompt(w http.ResponseWriter, req *http.Request, sourceID, name string, src source) {
	if src.Config().ReadOnly {
		respondError(w, req, sourceReadOnlyError())
		return
	}
	var input struct{}
	if err := readScheduleBody(w, req, &input); err != nil {
		respondError(w, req, err)
		return
	}
	e.draftMu.RLock()
	defer e.draftMu.RUnlock()
	ctx, cancel := sourceTimeout(req.Context(), src.Config().Timeout)
	defer cancel()
	entries, err := src.List(ctx)
	if err == nil {
		listed := slices.IndexFunc(entries, func(entry sourceEntry) bool { return entry.Name == name })
		if listed < 0 {
			err = fmt.Errorf("%w: %s", errPromptGone, name)
		} else {
			err = e.deleteListedPrompt(ctx, src, entries, entries[listed])
		}
	}
	var left *leftBehindError
	if errors.As(err, &left) { // The prompt is gone.
		e.sourcePromptFailure(req, sourceID, name, "remove files", err)
		err = nil
	}
	if err != nil {
		e.sourcePromptFailure(req, sourceID, name, "delete", err)
		invalidateSourceWaitingCache(e, sourceID)
		respondError(w, req, sourcePromptAPIError(sourceWriteError(ctx, err)))
		return
	}
	invalidateSourceWaitingCache(e, sourceID)
	events.emit(promptDeleted, where{}, "The prompt "+name+" was deleted", fields{"source": sourceID, "file": name})
	respond(w, map[string]bool{"ok": true})
}

// promptRemover is a source that can delete one version of a prompt with its
// files, and nothing that comes in its place meanwhile.
type promptRemover interface {
	removeListed(ctx context.Context, instance string, listed sourceEntry) error
}

func (e *engine) deleteListedPrompt(ctx context.Context, src source, entries []sourceEntry, listed sourceEntry) error {
	if wrapped, ok := src.(interface{ underlyingSource() source }); ok {
		src = wrapped.underlyingSource()
	}
	if remover, ok := src.(promptRemover); ok {
		e.mu.Lock()
		s := e.s
		e.mu.Unlock()
		instance, err := sourceInstance(s)
		if err != nil {
			return err
		}
		return remover.removeListed(ctx, instance, listed)
	}
	if sourceFilesSharer(entries, listed.Name) == "" && src.HasFiles(listed.Name) {
		if err := src.RemoveFiles(ctx, listed.Name, ""); err != nil {
			return err
		}
	}
	return src.Remove(ctx, listed.Name)
}

func (f *folderSource) removeListed(ctx context.Context, instance string, listed sourceEntry) error {
	taken, err := f.currentTaken(ctx, listed.Name)
	var refused *filesError
	if err != nil && !errors.As(err, &refused) {
		return err
	}
	if version := fmt.Sprintf("%d:%d", taken.Size, taken.ChangedNS); version != listed.Version {
		return errDeleteChanged
	}
	if refused != nil {
		// Files that no start would take, such as a link, have no manifest to
		// compare with. They can still be deleted, with the prompt.
		return f.removePromptAndFiles(ctx, listed.Name)
	}
	if err = f.removeTaken(ctx, instance, taken); errors.Is(err, errTakenChanged) {
		return errDeleteChanged
	}
	return err
}

// removeListed deletes the prompt first, so that no start takes it without its
// files, and then the files that were there with it.
func (s *s3Source) removeListed(ctx context.Context, _ string, listed sourceEntry) error {
	files, err := s.client.List(ctx, s.filesPrefix(listed.Name), "")
	if err != nil {
		return err
	}
	record := s3Claim{Name: listed.Name, ETag: listed.Version, LastModified: listed.Changed, Files: s.takenFiles(listed.Name, files)}
	object, err := s.client.Head(ctx, s.inbox+listed.Name)
	if err == nil && !record.names(object) {
		return errDeleteChanged
	}
	if err == nil {
		err = s.client.Delete(ctx, s.inbox+listed.Name, listed.Version)
	}
	switch s3Status(err) {
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", errPromptGone, listed.Name)
	case http.StatusPreconditionFailed:
		return errDeleteChanged
	}
	if err != nil {
		return err
	}
	kept, err := s.removeTakenFiles(ctx, record)
	if err == nil && len(kept) > 0 {
		err = fmt.Errorf("these files changed meanwhile, so they stay: %s", strings.Join(kept, ", "))
	}
	if err != nil {
		return &leftBehindError{fmt.Errorf("%s was deleted, but not all its files: %w", listed.Name, err)}
	}
	return nil
}
