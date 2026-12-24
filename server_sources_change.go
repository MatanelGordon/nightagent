package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// writeSourceSettings writes the settings file of a source change. Tests replace it.
var writeSourceSettings = writeSettingsFile

// errSourcesNotRestored is in an error of saveSources after which the files may
// hold a part of the change.
var errSourcesNotRestored = errors.New("the change of the sources could not be undone")

// prepareSourceClients proves that every client in a candidate settings value
// can open before the settings file is touched. reopenSources performs the
// final all-at-once swap after the write.
func prepareSourceClients(s *settings) error {
	for _, config := range s.sourceList() {
		kind, ok := sourceKindNamed(config.Kind)
		if !ok || kind.Open == nil {
			return fmt.Errorf("sources.%s.kind is unavailable: %s", config.ID, config.Kind)
		}
		opened, err := kind.Open(config, sourceEnv{Settings: s, StateDir: filepath.Join(s.folder("results"), ".sources", config.ID)})
		if err != nil {
			return fmt.Errorf("sources.%s: %w", config.ID, err)
		}
		if opened == nil {
			return fmt.Errorf("sources.%s: source client is unavailable", config.ID)
		}
	}
	return nil
}

// sourceUpdate is a change of the stored sources, computed from the settings
// pending and active. It is saved only while both are still in use.
type sourceUpdate struct {
	pending, active *settings
	items           []map[string]any
	next, runtime   *settings // pending and active with items
}

func newSourceUpdate(pending, active *settings, items []map[string]any) (*sourceUpdate, error) {
	next, err := effectiveWith(pending.file, pending.stored, pending.contextSet, items)
	if err != nil {
		return nil, invalidRequest(err.Error())
	}
	runtime, err := effectiveWith(active.file, active.stored, active.contextSet, items)
	if err != nil {
		return nil, invalidRequest(err.Error())
	}
	return &sourceUpdate{pending: pending, active: active, items: items, next: next, runtime: runtime}, nil
}

// sourceSettings returns the pending and active settings when the sources are
// still the ones that the request read.
func (e *engine) sourceSettings(previous string) (pending, active *settings, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.Trim(sourcesETag(e.pending), `"`) != previous {
		return nil, nil, newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The sources changed elsewhere. Read them again and merge your changes.")
	}
	return e.pending, e.s, nil
}

// saveSources writes the settings file and uses the update. The caller holds
// e.mu from here to the end of its own changes, as for every settings save, so
// that no other change comes between the check, the files and the swap. local
// may save more local files; undo puts them back when it or a later step fails.
func (e *engine) saveSources(u *sourceUpdate, local func() (undo func() error, err error)) error {
	if e.pending != u.pending || e.s != u.active {
		return newScheduleError(http.StatusPreconditionFailed, "revision_changed", "The settings changed elsewhere. Read them again and merge your changes.")
	}
	backup, existed, err := readSettingsBackup(u.pending.file)
	if err != nil {
		return err
	}
	undo := func() error { return nil }
	err = writeSourceSettings(u.pending.file, sourceDiskConfig(u.pending), u.items)
	if err == nil && local != nil {
		undo, err = local()
	}
	if err == nil {
		err = e.reopenSources(u.runtime)
	}
	if err != nil {
		if left := errors.Join(undo(), restoreSettingsBackup(u.pending.file, backup, existed)); left != nil {
			return errors.Join(err, errSourcesNotRestored, left)
		}
		return err
	}
	changes := sourceSettingChanges(u.pending, u.next)
	e.s, e.pending = u.runtime, u.next
	events.configure(u.runtime)
	if len(changes) > 0 {
		events.emit(settingsChanged, where{}, settingsMessage(changes, false), fields{"changes": changes, "restart_required": false})
	}
	e.notify()
	return nil
}

func sourceDiskConfig(s *settings) config {
	disk := cloneConfig(s.stored)
	if !s.contextSet {
		delete(disk["folders"], "context")
	}
	return disk
}

func readSettingsBackup(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

func restoreSettingsBackup(path string, backup []byte, existed bool) error {
	var err error
	if existed {
		err = restoreLocalFile(path, backup)
	} else if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("restore settings: %w", err)
	}
	return nil
}

// restoreLocalFile puts back a file that a failed change may have replaced. A
// file that still has its bytes is left alone, so a full disk is no new error.
func restoreLocalFile(path string, backup []byte) error {
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, backup) {
		return nil
	}
	return atomic(path, backup, 0600)
}
