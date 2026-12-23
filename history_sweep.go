package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultSweepBatchSize  = 50
	defaultSweepMaxBatches = 10
	sweepSnapshotAge       = 24 * time.Hour
)

var sweepBatchSize, sweepMaxBatches = defaultSweepBatchSize, defaultSweepMaxBatches

// Hooks let the sweep tests stop at either filesystem commit point.
var renameArchive = os.Rename
var removeArchive = os.RemoveAll

var (
	sweepHistoryRemoved = define(eventDef{Name: "history.removed", Level: "info",
		Meaning: "The prompt copies of old runs were removed, one record per retention round",
		Fields: []fieldDef{
			field("runs", "How many runs lost their prompt copies"),
			field("files", "How many prompt files were removed"),
			field("bytes", "Their size together"),
			field("keep_days", "The history.keep_days value for this round"),
		}})
	sweepHistoryRemoveFailed = define(eventDef{Name: "history.remove_failed", Level: "warn",
		Meaning: "Prompt copies or retention leftovers could not be removed. err is the first error",
		Hint:    "Check the permissions and free space of the archive folder.",
		Fields: []fieldDef{
			field("runs", "How many runs had a removal failure"),
			field("paths", "At most 5 paths that could not be read, marked, moved or removed"),
		}})
)

type sweepStaged struct {
	path  string
	runID string
	known bool
}

type sweepRound struct {
	removedRuns map[string]bool
	failedRuns  map[string]bool
	failedPaths map[string]bool
	paths       []string
	files       int
	bytes       int64
	first       error
}

func sweepNewRound() *sweepRound {
	return &sweepRound{removedRuns: map[string]bool{}, failedRuns: map[string]bool{}, failedPaths: map[string]bool{}}
}

func (round *sweepRound) failed(path, runID string, err error) {
	if err == nil {
		return
	}
	if runID != "" {
		round.failedRuns[runID] = true
	}
	if !round.failedPaths[path] {
		round.failedPaths[path] = true
		round.paths = append(round.paths, path)
	}
	round.first = firstError(round.first, err)
}

func (round *sweepRound) removed(runID string, files int, bytes int64) {
	if runID == "" || files == 0 {
		return
	}
	round.removedRuns[runID] = true
	round.files += files
	round.bytes += bytes
}

func (round *sweepRound) emit(days int) {
	if len(round.removedRuns) > 0 {
		events.emit(sweepHistoryRemoved, where{}, fmt.Sprintf("The prompt copies of %d old runs were removed, %d files", len(round.removedRuns), round.files), fields{
			"runs": len(round.removedRuns), "files": round.files, "bytes": round.bytes, "keep_days": days,
		})
	}
	if len(round.paths) > 0 {
		events.emit(sweepHistoryRemoveFailed, where{}, fmt.Sprintf("The prompt copies or retention leftovers of %d runs could not be removed", len(round.failedRuns)), fields{
			"runs": len(round.failedRuns), "paths": round.paths[:min(5, len(round.paths))], "err": round.first,
		})
	}
}

// removeOldPrompts removes only prompt copies of finished runs after the
// history.keep_days grace and retention periods. It marks each run durably and
// moves its archive while holding e.mu, then deletes the staged folder without
// the lock. A round handles at most 500 runs, and a save of the settings ends
// it at the next batch, so that the loop starts the next round with them.
func (e *engine) removeOldPrompts(now time.Time) {
	round := sweepNewRound()
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	days := s.integer("history", "keep_days")
	var since time.Time
	var err error
	if days != 0 {
		since, err = historySince(s, now)
	}
	if err != nil {
		marker := filepath.Join(s.folder("results"), historySinceFile)
		round.failed(marker, "", err)
		round.emit(days)
		return
	}

	if days != 0 {
		for batches := 0; batches < sweepMaxBatches; batches++ {
			staged, full, stop := e.sweepBatch(s, since, days, now, round)
			e.sweepDelete(staged, round)
			if stop || !full {
				break
			}
		}
	}
	e.sweepStragglers(s, now, round)
	round.emit(days)
}

// sweepBatch marks and moves at most 50 due archives with one lock hold.
func (e *engine) sweepBatch(s *settings, since time.Time, days int, now time.Time, round *sweepRound) (staged []sweepStaged, full, stop bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.s != s {
		return nil, false, true
	}
	var due []*run
	for _, r := range e.runs {
		if r.Archive != nil || round.failedRuns[r.ID] || sweepWorking(e, r.ID) {
			continue
		}
		removesAt := historyRemovesAt(r, since, s)
		if removesAt.IsZero() || removesAt.After(now) {
			continue
		}
		due = append(due, r)
	}
	sort.Slice(due, func(i, j int) bool {
		a, b := historyRemovesAt(due[i], since, s), historyRemovesAt(due[j], since, s)
		if !a.Equal(b) {
			return a.Before(b)
		}
		return due[i].ID < due[j].ID
	})
	if len(due) > sweepBatchSize {
		due = due[:sweepBatchSize]
	}
	full = len(due) == sweepBatchSize
	for _, r := range due {
		statePath := e.statePath(r.ID)
		stored, err := sweepReadRun(statePath, r.ID)
		if err != nil {
			round.failed(statePath, r.ID, err)
			continue
		}
		if stored.Archive != nil {
			round.failed(statePath, r.ID, errors.New("run.json already says its prompt copies were removed"))
			continue
		}
		mark := &outputState{State: "removed", At: now.UTC(), KeepDays: days}
		r.Archive = mark
		if err = e.persist(r); err != nil {
			r.Archive = nil
			round.failed(statePath, r.ID, err)
			return staged, full, true
		}
		from := filepath.Join(s.folder("archive"), r.ID)
		to := filepath.Join(s.folder("archive"), ".removing-"+r.ID)
		info, statErr := os.Lstat(from)
		switch {
		case errors.Is(statErr, fs.ErrNotExist):
			continue
		case statErr != nil:
			round.failed(from, r.ID, statErr)
			continue
		case !info.IsDir():
			round.failed(from, r.ID, errors.New("archive is not a folder"))
			continue
		}
		if _, statErr = os.Lstat(to); statErr == nil {
			// The straggler pass deletes the earlier staging folder first, then
			// comes back to this now-marked source folder.
			continue
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			round.failed(to, r.ID, statErr)
			continue
		}
		if err = renameArchive(from, to); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				round.failed(from, r.ID, err)
			}
			continue
		}
		staged = append(staged, sweepStaged{path: to, runID: r.ID, known: true})
	}
	return staged, full, false
}

func sweepWorking(e *engine, runID string) bool {
	for work := range e.workers {
		if work.run == runID {
			return true
		}
	}
	return false
}

// sweepReadRun verifies that the durable state exists, is valid JSON and
// still belongs to the run before the sweep can remove its only prompt copy.
func sweepReadRun(path, runID string) (*run, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var stored run
	if err = json.Unmarshal(b, &stored); err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	if stored.ID != runID {
		return nil, fmt.Errorf("load %s: run ID is %q, want %q", path, stored.ID, runID)
	}
	return &stored, nil
}

// sweepDelete removes staged archive folders outside e.mu.
func (e *engine) sweepDelete(staged []sweepStaged, round *sweepRound) {
	for _, item := range staged {
		e.sweepDeleteOne(item, round)
	}
}

func (e *engine) sweepDeleteOne(item sweepStaged, round *sweepRound) {
	if item.known {
		e.mu.Lock()
		statePath := e.statePath(item.runID)
		e.mu.Unlock()
		stored, err := sweepReadRun(statePath, item.runID)
		if err != nil {
			round.failed(statePath, item.runID, err)
			return
		}
		if stored.Archive == nil || stored.Archive.State != "removed" {
			round.failed(statePath, item.runID, errors.New("run.json does not mark its prompt copies as removed"))
			return
		}
	}
	files, bytes, exists, err := sweepMeasure(item.path)
	if err != nil {
		round.failed(item.path, item.runID, err)
		return
	}
	if !exists {
		return
	}
	if err = removeArchive(item.path); err != nil {
		round.failed(item.path, item.runID, err)
		return
	}
	round.removed(item.runID, files, bytes)
}

// sweepMeasure counts the prompt files that a successful deletion reports.
func sweepMeasure(path string) (files int, bytes int64, exists bool, err error) {
	err = filepath.WalkDir(path, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		exists = true
		if entry.IsDir() {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		files++
		bytes += info.Size()
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, false, nil
	}
	return files, bytes, exists, err
}

type sweepKnownRun struct {
	r        *run
	archived bool
}

// sweepStragglers reads archive once. It removes old snapshots and staged
// crash leftovers, then moves and removes folders whose durable run state was
// marked before a crash or failed rename.
func (e *engine) sweepStragglers(s *settings, now time.Time, round *sweepRound) {
	root := s.folder("archive")
	entries, err := os.ReadDir(root)
	if err != nil {
		round.failed(root, "", err)
		return
	}
	e.mu.Lock()
	known := make(map[string]sweepKnownRun, len(e.runs))
	for _, r := range e.runs {
		known[r.ID] = sweepKnownRun{r: r, archived: r.Archive != nil}
	}
	e.mu.Unlock()

	var candidates []fs.DirEntry
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		switch {
		case entry.IsDir() && strings.HasPrefix(entry.Name(), ".removing-"):
			id := strings.TrimPrefix(entry.Name(), ".removing-")
			state, found := known[id]
			if found && !state.archived {
				round.failed(path, id, errors.New("staged archive belongs to a run that is not marked removed"))
				continue
			}
			e.sweepDeleteOne(sweepStaged{path: path, runID: id, known: found}, round)
		case entry.IsDir() && strings.HasPrefix(entry.Name(), ".snapshot-"):
			info, infoErr := entry.Info()
			if infoErr != nil {
				round.failed(path, "", infoErr)
				continue
			}
			if !info.ModTime().After(now.Add(-sweepSnapshotAge)) {
				e.sweepDeleteOne(sweepStaged{path: path}, round)
			}
		case entry.IsDir() && !strings.HasPrefix(entry.Name(), "."):
			candidates = append(candidates, entry)
		}
	}

	for start := 0; start < len(candidates); start += sweepBatchSize {
		end := min(start+sweepBatchSize, len(candidates))
		var staged []sweepStaged
		e.mu.Lock()
		for _, entry := range candidates[start:end] {
			state, found := known[entry.Name()]
			if !found || state.r.Archive == nil {
				continue
			}
			statePath := e.statePath(state.r.ID)
			stored, readErr := sweepReadRun(statePath, state.r.ID)
			if readErr != nil {
				round.failed(statePath, state.r.ID, readErr)
				continue
			}
			if stored.Archive == nil || stored.Archive.State != "removed" {
				round.failed(statePath, state.r.ID, errors.New("run.json does not mark its prompt copies as removed"))
				continue
			}
			from := filepath.Join(root, state.r.ID)
			to := filepath.Join(root, ".removing-"+state.r.ID)
			if _, statErr := os.Lstat(to); statErr == nil {
				continue
			} else if !errors.Is(statErr, fs.ErrNotExist) {
				round.failed(to, state.r.ID, statErr)
				continue
			}
			if renameErr := renameArchive(from, to); renameErr != nil {
				if !errors.Is(renameErr, fs.ErrNotExist) {
					round.failed(from, state.r.ID, renameErr)
				}
				continue
			}
			staged = append(staged, sweepStaged{path: to, runID: state.r.ID, known: true})
		}
		e.mu.Unlock()
		e.sweepDelete(staged, round)
	}
}
