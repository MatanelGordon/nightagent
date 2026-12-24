package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const queueVersion = 1

type queueDisk struct {
	Version  int              `json:"version"`
	Revision string           `json:"revision"`
	Chains   []string         `json:"chains"`
	Entries  []queueDiskEntry `json:"entries"`
}

type queueDiskEntry struct {
	queueEntry
	Detached bool `json:"detached,omitempty"`
}

var (
	renameQueue     = os.Rename
	writeQueue      = saveQueue
	syncQueueFolder = syncFolder
	detachedQueues  = struct {
		sync.RWMutex
		byFile map[string]map[string]bool
	}{byFile: map[string]map[string]bool{}}
)

func queuePath(s *settings) string { return filepath.Join(queueDir(s), "queue.json") }

func saveQueue(s *settings, q *queueState) error {
	if err := queueCheck(q); err != nil {
		return err
	}
	detached := queueDetachedSnapshot(s)
	entries := make([]queueDiskEntry, 0, len(q.Entries))
	kept := map[string]bool{}
	for _, entry := range q.Entries {
		value := detached[entry.ID]
		entries = append(entries, queueDiskEntry{queueEntry: entry, Detached: value})
		if value {
			kept[entry.ID] = true
		}
	}
	disk := queueDisk{Version: queueVersion, Revision: q.Revision, Chains: q.Chains, Entries: entries}
	b, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	if err = atomic(queuePath(s), b, 0600); err != nil {
		return err
	}
	queueDetachedRestore(s, kept)
	return nil
}

func queueDetachedSnapshot(s *settings) map[string]bool {
	detachedQueues.RLock()
	defer detachedQueues.RUnlock()
	result := map[string]bool{}
	for id, value := range detachedQueues.byFile[queuePath(s)] {
		result[id] = value
	}
	return result
}

func queueDetachedRestore(s *settings, values map[string]bool) {
	copy := map[string]bool{}
	for id, value := range values {
		if value {
			copy[id] = true
		}
	}
	detachedQueues.Lock()
	if len(copy) == 0 {
		delete(detachedQueues.byFile, queuePath(s))
	} else {
		detachedQueues.byFile[queuePath(s)] = copy
	}
	detachedQueues.Unlock()
}

func queueDetachedMark(s *settings, ids []string) {
	values := queueDetachedSnapshot(s)
	for _, id := range ids {
		values[id] = true
	}
	queueDetachedRestore(s, values)
}

func queueEntryIsDetached(s *settings, id string) bool {
	if id == "" {
		return false
	}
	detachedQueues.RLock()
	value := detachedQueues.byFile[queuePath(s)][id]
	detachedQueues.RUnlock()
	return value
}

func (e *engine) queueEntryDetached(id string) bool { return queueEntryIsDetached(e.s, id) }

func (e *engine) loadQueue() error {
	dir := queueDir(e.s)
	if err := os.MkdirAll(dir, 0700); err != nil {
		e.failQueueState(err)
		return err
	}
	b, err := os.ReadFile(queuePath(e.s))
	if errors.Is(err, os.ErrNotExist) {
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			err = readErr
		} else {
			for _, entry := range entries {
				if entry.IsDir() && queueIDPattern.MatchString(entry.Name()) {
					err = fmt.Errorf("queue.json is missing while queued prompt folder %s exists", entry.Name())
					break
				}
			}
		}
		if errors.Is(err, os.ErrNotExist) {
			q := &queueState{Revision: newQueueRevision(), Chains: []string{}, Entries: []queueEntry{}}
			if err = writeQueue(e.s, q); err == nil {
				e.queue = q
				queueSweepNow(e.s, q)
				return nil
			}
		}
	}
	if err == nil {
		var disk queueDisk
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		err = dec.Decode(&disk)
		if err == nil && disk.Version != queueVersion {
			err = fmt.Errorf("unsupported queue version %d", disk.Version)
		}
		entries := make([]queueEntry, 0, len(disk.Entries))
		detached := map[string]bool{}
		for _, entry := range disk.Entries {
			entries = append(entries, entry.queueEntry)
			if entry.Detached {
				detached[entry.ID] = true
			}
		}
		q := &queueState{Revision: disk.Revision, Chains: disk.Chains, Entries: entries}
		if err == nil {
			err = queueCheck(q)
		}
		if err == nil {
			queueDetachedRestore(e.s, detached)
			e.queue = q
			err = e.dropTakenQueueEntries()
			if err == nil {
				err = recoverQueueCopies(e.s, e.queue)
			}
			if err == nil {
				queueSweepNow(e.s, e.queue)
				return nil
			}
		}
	}
	e.failQueueState(err)
	return err
}

func (e *engine) failQueueState(err error) {
	e.queueFault = err
	path := queuePath(e.s)
	queueDetachedRestore(e.s, nil)
	e.queue = &queueState{Revision: newQueueRevision(), Chains: []string{}, Entries: []queueEntry{}}
	events.emit(queueStateFailed, where{}, "The queue state could not be loaded, so no run starts until NightAgent is restarted", fields{"file": path, "err": savedError(path, err)})
}

func (e *engine) dropTakenQueueEntries() error {
	taken := map[string]bool{}
	for _, r := range e.runs {
		for _, step := range r.Steps {
			if step.Entry != "" {
				taken[step.Entry] = true
			}
		}
	}
	next := e.queue
	var ids []string
	for _, entry := range e.queue.Entries {
		if taken[entry.ID] {
			next = queueWithout(next, entry.ID)
			ids = append(ids, entry.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := writeQueue(e.s, next); err != nil {
		return err
	}
	e.queue = next
	for _, id := range ids {
		_ = os.RemoveAll(filepath.Join(queueDir(e.s), id))
	}
	return nil
}

// recoverQueueCopies finishes or undoes a replace that a crash cut off between
// its renames. queue.json is the commit point, so the copy whose bytes match its
// entry goes back to the entry's folder, wherever it was left. The sweep then
// removes the other copy. Nothing is removed here.
func recoverQueueCopies(s *settings, q *queueState) error {
	dir := queueDir(s)
	names, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	earlier := map[string][]string{} // entry id → its .removing- folders
	for _, name := range names {
		if id := queueTransactionID(name.Name()); id != "" {
			earlier[id] = append(earlier[id], filepath.Join(dir, name.Name()))
		}
	}
	recovered := false
	for _, entry := range q.Entries {
		live := filepath.Join(dir, entry.ID)
		if len(earlier[entry.ID]) == 0 && exists(live) || queueCopyMatches(live, entry) {
			continue
		}
		for _, found := range earlier[entry.ID] {
			if !queueCopyMatches(found, entry) {
				continue
			}
			if exists(live) {
				aside, err := queueTemporary(s, ".removing-"+entry.ID+"-*")
				if err == nil {
					err = os.Rename(live, aside)
				}
				if err != nil {
					return fmt.Errorf("recover queued prompt %s: %w", entry.ID, err)
				}
			}
			if err := os.Rename(found, live); err != nil {
				return fmt.Errorf("recover queued prompt %s: %w", entry.ID, err)
			}
			recovered = true
			break
		}
	}
	if recovered {
		return syncFolder(dir)
	}
	return nil
}

// queueTransactionID is the entry id of a .removing- folder, or "".
func queueTransactionID(name string) string {
	rest, ok := strings.CutPrefix(name, ".removing-")
	if !ok || len(rest) < 17 || rest[16] != '-' || !queueIDPattern.MatchString(rest[:16]) {
		return ""
	}
	return rest[:16]
}

func queueCopyMatches(folder string, entry queueEntry) bool {
	raw, err := os.ReadFile(filepath.Join(folder, "prompt.md"))
	return err == nil && int64(len(raw)) == entry.Bytes && digest(raw) == entry.Digest
}

func queueStage(s *settings, raw []byte) (string, error) {
	if err := os.MkdirAll(queueDir(s), 0700); err != nil {
		return "", err
	}
	staged, err := os.MkdirTemp(queueDir(s), ".staging-*")
	if err != nil {
		return "", err
	}
	if err = os.Chmod(staged, 0700); err == nil {
		err = atomic(filepath.Join(staged, "prompt.md"), raw, 0600)
	}
	if err == nil {
		err = syncFolder(queueDir(s))
	}
	if err != nil {
		_ = os.RemoveAll(staged)
		return "", err
	}
	return staged, nil
}

func (e *engine) queueCommit(next *queueState, staged map[string]string) error {
	if err := queueCheck(next); err != nil {
		return err
	}
	old := map[string]bool{}
	for _, entry := range e.queue.Entries {
		old[entry.ID] = true
	}
	var added []queueEntry
	for _, entry := range next.Entries {
		if !old[entry.ID] {
			added = append(added, entry)
			if staged[entry.ID] == "" {
				return fmt.Errorf("entry %s has no staged prompt", entry.ID)
			}
		}
	}
	moved := make([]queueEntry, 0, len(added))
	for _, entry := range added {
		if err := renameQueue(staged[entry.ID], filepath.Join(queueDir(e.s), entry.ID)); err != nil {
			e.restoreQueueStages(moved, staged)
			return err
		}
		moved = append(moved, entry)
	}
	if err := writeQueue(e.s, next); err != nil {
		e.noteQueueSave(queueAction(added, "add"), err)
		if !e.queueUnsettled(next, err) {
			e.restoreQueueStages(moved, staged)
		}
		return err
	}
	e.queue = next
	labels := queueLabels(next)
	for _, entry := range added {
		data := fields{"entry": entry.ID, "file": entry.Name, "chain": entry.Chain, "from": entry.From, "join": len(entry.After) > 1}
		if entry.Source != "" {
			data["source"] = entry.Source
		}
		for _, parent := range entry.After {
			data["after"] = appendField(data["after"], labels[parent])
		}
		events.emit(queueAdded, where{}, entry.Name+" was added to the queue", data)
	}
	return nil
}

func appendField(value any, item string) []string {
	items, _ := value.([]string)
	return append(items, item)
}

func queueAction(entries []queueEntry, fallback string) string {
	for _, entry := range entries {
		if entry.From == "import" || entry.From == "upgrade" {
			return "import"
		}
	}
	return fallback
}

func (e *engine) restoreQueueStages(moved []queueEntry, staged map[string]string) {
	for i := len(moved) - 1; i >= 0; i-- {
		entry := moved[i]
		_ = renameQueue(filepath.Join(queueDir(e.s), entry.ID), staged[entry.ID])
	}
}

func (e *engine) queueReplace(next *queueState, id, staged string) error {
	if err := queueCheck(next); err != nil {
		return err
	}
	var before, after *queueEntry
	for i := range e.queue.Entries {
		if e.queue.Entries[i].ID == id {
			before = &e.queue.Entries[i]
		}
	}
	for i := range next.Entries {
		if next.Entries[i].ID == id {
			after = &next.Entries[i]
		}
	}
	if before == nil || after == nil {
		return errors.New("queue entry not found")
	}
	live := filepath.Join(queueDir(e.s), id)
	removing, err := queueTemporary(e.s, ".removing-"+id+"-*")
	if err != nil {
		return err
	}
	if err = renameQueue(live, removing); err == nil {
		err = renameQueue(staged, live)
	}
	if err != nil {
		_ = renameQueue(removing, live)
		return err
	}
	if err = writeQueue(e.s, next); err != nil {
		e.noteQueueSave("change", err)
		if !e.queueUnsettled(next, err) {
			_ = renameQueue(live, staged)
			_ = renameQueue(removing, live)
		}
		return err
	}
	e.queue = next
	_ = os.RemoveAll(removing)
	data := fields{"entry": id, "file": after.Name, "bytes": after.Bytes}
	if before.Name != after.Name {
		data["was"] = before.Name
	}
	events.emit(queueChanged, where{}, after.Name+" changed in the queue", data)
	return nil
}

func queueTemporary(s *settings, pattern string) (string, error) {
	path, err := os.MkdirTemp(queueDir(s), pattern)
	if err != nil {
		return "", err
	}
	if err = os.Remove(path); err != nil {
		return "", err
	}
	return path, nil
}

func (e *engine) queueDrop(ids []string) ([]string, error) { return e.queueRemove(ids, false) }
func (e *engine) queueTake(ids []string) ([]string, error) { return e.queueRemove(ids, true) }

func (e *engine) queueRemove(ids []string, take bool) ([]string, error) {
	next := e.queue
	removed := map[string]queueEntry{}
	for _, id := range ids {
		for _, entry := range next.Entries {
			if entry.ID == id {
				removed[id] = entry
				break
			}
		}
		if _, ok := removed[id]; !ok {
			return nil, fmt.Errorf("queue entry %s not found", id)
		}
		next = queueWithout(next, id)
	}
	action := "remove"
	if take {
		action = "take"
	}
	if err := writeQueue(e.s, next); err != nil {
		e.noteQueueSave(action, err)
		if !e.queueUnsettled(next, err) && take {
			e.queueFault = err
		}
		return nil, err
	}
	e.queue = next
	var folders []string
	for _, id := range ids {
		live := filepath.Join(queueDir(e.s), id)
		removing, err := queueTemporary(e.s, ".removing-"+id+"-*")
		if err == nil {
			err = renameQueue(live, removing)
		}
		if err != nil {
			folders = append(folders, live)
		} else {
			folders = append(folders, removing)
		}
		if !take {
			entry := removed[id]
			events.emit(queueRemoved, where{}, entry.Name+" was removed from the queue", fields{"entry": id, "file": entry.Name, "spliced": len(entry.After)})
		}
	}
	return folders, nil
}

// queueUnsettled takes a failed write of next. When only the sync after its
// rename failed, queue.json says next, but a power loss may still bring back the
// queue before it, so both must stay readable: the caller keeps every folder,
// and the queue is next and faulted, so that nothing starts or changes. The
// next start reads whichever queue.json is there and recovers its copies, and
// its sweep removes nothing before a sync of the queue folder works.
func (e *engine) queueUnsettled(next *queueState, err error) bool {
	if !errors.Is(err, errUnsynced) {
		return false
	}
	e.queue, e.queueFault = next, err
	return true
}

func (e *engine) noteQueueSave(action string, err error) {
	path := queuePath(e.s)
	events.emit(queueSaveFailed, where{}, "The queue could not be saved", fields{"file": path, "action": action, "err": savedError(path, err)})
}
