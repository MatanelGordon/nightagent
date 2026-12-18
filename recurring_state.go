package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const scheduleRecordVersion = 1

// scheduleRecord is the durable cursor of one schedule, kept in
// results/.schedules/<id>.json. It is a value: every transition returns a new one.
type scheduleRecord struct {
	Version  int    `json:"version"`
	ID       string `json:"id"`
	Revision string `json:"revision"`
	// Timing identifies the rule that Next was calculated from. It is empty
	// while the schedule may not run.
	Timing string `json:"timing"`
	// Next is the oldest occurrence that has not run. It may be in the past.
	Next time.Time `json:"next_at"`
	// Pending is the reference of a calculation that still has to finish.
	Pending time.Time `json:"calculate_after"`
	// Consumed is the admission time of the latest run. Nothing at or before it
	// can run again, even if the folder is deleted and created anew.
	Consumed time.Time `json:"consumed_through"`
	// Issue is the last calculation failure. Only an edit or Recalculate clears it.
	Issue   *scheduleError `json:"issue,omitempty"`
	Retired bool           `json:"retired,omitempty"`
}

// follow returns the record after the service sees definition d. armed says
// whether d may run now. An unchanged rule keeps its cursor, so restarts and
// prompt edits never lose or repeat an occurrence.
func (r scheduleRecord) follow(d definition, armed bool, now time.Time) scheduleRecord {
	r.Revision, r.Retired = d.Revision, d.Revision == ""
	if !armed {
		r.Timing, r.Issue, r.Next, r.Pending = "", nil, time.Time{}, time.Time{}
		return r
	}
	if timing := d.timing(); r.Timing != timing {
		r.Timing = timing
		return r.recalculate(now)
	}
	return r
}

// recalculate drops the cursor and asks for a new one after now.
func (r scheduleRecord) recalculate(now time.Time) scheduleRecord {
	reference := now.UTC().Truncate(time.Millisecond)
	if reference.Before(r.Consumed) { // The clock moved backward.
		reference = r.Consumed
	}
	r.Issue, r.Next, r.Pending = nil, time.Time{}, reference
	return r
}

// calculated stores the result of the pending calculation.
func (r scheduleRecord) calculated(next time.Time, err error) scheduleRecord {
	r.Pending = time.Time{}
	if err == nil {
		r.Next = next.UTC()
		return r
	}
	var issue *scheduleError
	if !errors.As(err, &issue) {
		issue = newScheduleError(http.StatusInternalServerError, "calculation_failed", "The next date could not be calculated.")
	}
	r.Issue = issue
	return r
}

// admitted consumes everything through now. Missed occurrences are covered by
// the one run that was just admitted.
func (r scheduleRecord) admitted(now time.Time) scheduleRecord {
	r.Consumed = now.UTC().Truncate(time.Millisecond)
	return r.recalculate(now)
}

func (r scheduleRecord) due(now time.Time) bool {
	return !r.Next.IsZero() && !now.Before(r.Next)
}

// scheduleStore keeps one JSON file per schedule.
type scheduleStore struct{ dir string }

func (s scheduleStore) path(id string) string { return filepath.Join(s.dir, id+".json") }

func (s scheduleStore) save(r scheduleRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return atomic(s.path(r.ID), b, 0600)
}

// load returns every readable record, and an error for each unreadable one. A
// damaged record must stop its schedule instead of silently starting over.
func (s scheduleStore) load() (map[string]scheduleRecord, map[string]error, error) {
	if err := os.MkdirAll(s.dir, 0750); err != nil {
		return nil, nil, err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, nil, err
	}
	records, damaged := map[string]scheduleRecord{}, map[string]error{}
	for _, entry := range entries {
		id, isRecord := strings.CutSuffix(entry.Name(), ".json")
		if !isRecord || !validScheduleID(id) {
			continue
		}
		if record, err := s.read(id); err != nil {
			damaged[id] = err
		} else {
			records[id] = record
		}
	}
	return records, damaged, nil
}

func (s scheduleStore) read(id string) (scheduleRecord, error) {
	var record scheduleRecord
	b, err := os.ReadFile(s.path(id))
	if err != nil {
		return record, err
	}
	if err = json.Unmarshal(b, &record); err != nil {
		return record, err
	}
	if record.ID != id || record.Version != scheduleRecordVersion {
		return record, fmt.Errorf("record does not belong to %s version %d", id, scheduleRecordVersion)
	}
	return record, nil
}

// loadScheduleRecords is the read-only view used by diagnostics.
func loadScheduleRecords(s *settings) (map[string]scheduleRecord, map[string]error, error) {
	store := newScheduleStore(s)
	if _, err := os.Stat(store.dir); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	return store.load()
}

func newScheduleStore(s *settings) scheduleStore {
	return scheduleStore{filepath.Join(s.folder("results"), ".schedules")}
}
