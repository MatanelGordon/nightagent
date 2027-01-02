package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// queueVersion stays 2 with several prompts behind one: the file has no new
// key, and a release that allows only one refuses such a chain by itself.
const queueVersion = 2

type queueDisk struct {
	Version  int          `json:"version"`
	Revision string       `json:"revision"`
	Chains   []string     `json:"chains"`
	Entries  []queueEntry `json:"entries"`
}

var (
	renameQueue     = os.Rename
	writeQueue      = saveQueue
	syncQueueFolder = syncFolder
	// checkLoadedQueue checks the queue file at the start. Tests replace it with
	// the rule of the release before.
	checkLoadedQueue = queueCheck
)

func queuePath(s *settings) string { return filepath.Join(queueDir(s), "queue.json") }

func saveQueue(s *settings, q *queueState) error {
	if err := queueCheck(q); err != nil {
		return err
	}
	disk := queueDisk{Version: queueVersion, Revision: q.Revision, Chains: q.Chains, Entries: q.Entries}
	b, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	return atomic(queuePath(s), b, 0600)
}

// queueEntryDetached says whether the queued prompt id lost its source. The
// caller holds e.mu.
func (e *engine) queueEntryDetached(id string) bool {
	if id == "" || e.queue == nil {
		return false
	}
	entry, _ := queueFind(e.queue, id)
	return entry.Detached
}

// loadQueue reads the queue at the start, before anything is dispatched. It also
// finishes the removal of a source that a crash cut off.
func (e *engine) loadQueue() error {
	removal, err := e.unfinishedRemoval()
	if err != nil {
		e.failQueueState(err)
		return err
	}
	if removal == nil {
		return e.loadQueueState(nil)
	}
	if err = errors.Join(e.replayRemovalRuns(removal), e.loadQueueState(removal)); err != nil {
		return err
	}
	return deleteRemoval(e.s)
}

func (e *engine) loadQueueState(removal *sourceRemoval) error {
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
		if err == nil && disk.Version != queueVersion && disk.Version != 1 {
			err = fmt.Errorf("unsupported queue version %d", disk.Version)
		}
		q := &queueState{Revision: disk.Revision, Chains: disk.Chains, Entries: disk.Entries}
		if err == nil {
			err = checkLoadedQueue(q)
		}
		if err == nil && disk.Version == 1 {
			err = queueKeepsOldRule(e.s, q)
		}
		if err == nil {
			e.queue = q
			if removal != nil {
				err = e.replayRemovalQueue(removal)
			}
			if err == nil {
				err = e.dropTakenQueueEntries()
			}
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
	e.queue = &queueState{Revision: newQueueRevision(), Chains: []string{}, Entries: []queueEntry{}}
	events.emit(queueStateFailed, where{}, "The chain could not be loaded, so no run starts until NightAgent is restarted", fields{"file": path, "err": savedError(path, err)})
}

// dropTakenQueueEntries takes out of the chain the prompts that a run holds
// already: NightAgent stopped after it saved the run and before it saved the
// chain. It does what queueTake would have done.
func (e *engine) dropTakenQueueEntries() error {
	next := e.queue
	var ids []string
	for _, r := range e.runs {
		var took []string
		for _, step := range r.Steps {
			if slices.ContainsFunc(e.queue.Entries, func(entry queueEntry) bool { return entry.ID == step.Entry }) {
				took = append(took, step.Entry)
			}
		}
		if len(took) > 0 {
			next, ids = queueLinked(next, took, r.ID), append(ids, took...)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	next = queueWithout(next, ids...)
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
		data := fields{"entry": entry.ID, "file": entry.Name, "chain": entry.Chain, "from": entry.From, "join": len(entry.After) > 1, "requires_success": entry.RequiresSuccess}
		if entry.Source != "" {
			data["source"] = entry.Source
		}
		for _, parent := range entry.After {
			data["after"] = appendField(data["after"], labels[parent])
		}
		for _, ref := range entry.AfterSteps {
			data["after_steps"] = appendField(data["after_steps"], ref.Run+"/"+ref.Step)
		}
		entry.Project.note(data)
		events.emit(queueAdded, where{}, entry.Name+" was added to the chain", data)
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
	if before.RequiresSuccess != after.RequiresSuccess {
		data["requires_success"] = after.RequiresSuccess
	}
	noteProjectChange(before.Project, after.Project, data)
	events.emit(queueChanged, where{}, after.Name+" changed in the chain", data)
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
func (e *engine) queueRemove(ids []string, take bool) ([]string, error) {
	return e.queueRemoveFrom(e.queue, ids, take)
}

// queueTake removes the prompts that run took. A prompt that stays behind one
// of them waits for that step of the run from now on.
func (e *engine) queueTake(ids []string, run string) ([]string, error) {
	return e.queueRemoveFrom(queueLinked(e.queue, ids, run), ids, true)
}

func (e *engine) queueRemoveFrom(next *queueState, ids []string, take bool) ([]string, error) {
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
	}
	next = queueWithoutSteps(next, e.stepsBefore, ids...)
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
			events.emit(queueRemoved, where{}, entry.Name+" was removed from the chain", fields{"entry": id, "file": entry.Name, "spliced": len(entry.After)})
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
	events.emit(queueSaveFailed, where{}, "The chain could not be saved", fields{"file": path, "action": action, "err": savedError(path, err)})
}
