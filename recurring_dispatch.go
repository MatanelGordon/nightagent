package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// settleDelay is how long an edited folder must stay unchanged before it counts.
const settleDelay = 500 * time.Millisecond

// recurring schedules the prompts in the scheduled folder. The folder is the only
// source of definitions and scheduleStore the only source of due times.
//
// Lock order: files before engine.mu. Scans, saves and scripts work outside
// engine.mu. Admission reads its one folder under it, as the inbox snapshot does.
type recurring struct {
	e       *engine
	root    string
	store   scheduleStore
	scripts *scriptRunner
	lock    *os.File
	ctx     context.Context
	changed chan struct{}

	files sync.Mutex // Serialises folder scans and managed saves.

	// The fields below are guarded by engine.mu.
	items      map[string]*scheduleItem
	scanned    time.Time // The last attempt, which sets the next one.
	lastScan   time.Time // The last scan that could read the folder.
	scanIssues []scanIssue
	outage     *scheduleError // Set while storage problems suspend admissions.
	cleaned    time.Time
}

// scheduleItem is the live state of one schedule ID.
type scheduleItem struct {
	definition  definition
	record      scheduleRecord
	damaged     *scheduleError // The saved record is unusable, so never run or replace it.
	unsaved     bool           // The record still has to reach the disk.
	calculating bool
	// held stops admissions while the folder differs from definition. candidate
	// is the new revision, accepted once it is stable.
	held      bool
	candidate string
	changedAt time.Time
}

// startRecurring loads the schedules and begins scanning. Only the service calls
// it, so a standalone run-now never starts extra prompts.
func (e *engine) startRecurring() error {
	root := e.s.folder("scheduled")
	if err := e.s.prepareScheduled(); err != nil {
		return err
	}
	lock, err := lockFile(filepath.Join(root, ".nightagent.lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return fmt.Errorf("scheduled directory is already owned by another NightAgent process: %w", err)
	}
	if err != nil {
		return err
	}
	r, err := newRecurring(e, root)
	if err != nil {
		lock.Close()
		return err
	}
	r.lock = lock
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx = ctx
	r.scan(time.Now())
	e.mu.Lock()
	e.recurring = r
	e.mu.Unlock()
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		defer lock.Close()
		defer cancel()
		r.loop()
	}()
	return nil
}

func newRecurring(e *engine, root string) (*recurring, error) {
	scripts, err := newScriptRunner()
	if err != nil {
		return nil, err
	}
	if err = recoverTransactions(root); err != nil {
		return nil, fmt.Errorf("recover scheduled folder: %w", err)
	}
	r := &recurring{e: e, root: root, store: newScheduleStore(e.s), scripts: scripts, ctx: context.Background(), changed: make(chan struct{}, 1), items: map[string]*scheduleItem{}}
	records, damaged, err := r.store.load()
	if err != nil {
		return nil, err
	}
	for id, record := range records {
		r.items[id] = &scheduleItem{record: record, definition: definition{ID: id, Revision: record.Revision}}
	}
	for id, err := range damaged {
		log.Printf("schedule %s: %v", id, err)
		r.item(id).damaged = newScheduleError(http.StatusServiceUnavailable, "state_unavailable", "The saved state of this schedule is damaged. Restore or remove "+r.store.path(id)+", then restart NightAgent.")
	}
	r.reconcileRuns()
	return r, nil
}

// item returns the state for an ID and creates it when needed.
func (r *recurring) item(id string) *scheduleItem {
	if r.items[id] == nil {
		r.items[id] = &scheduleItem{definition: definition{ID: id}, record: scheduleRecord{Version: scheduleRecordVersion, ID: id}}
	}
	return r.items[id]
}

// reconcileRuns repairs cursors after a crash. A committed run.json proves that
// its occurrence was admitted, even if the schedule record was not updated.
func (r *recurring) reconcileRuns() {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	for _, run := range r.e.runs {
		if run.Origin == nil {
			continue
		}
		if item := r.item(run.Origin.ScheduleID); run.Origin.AdmittedAt.After(item.record.Consumed) {
			r.update(item, item.record.admitted(run.Origin.AdmittedAt))
		}
	}
}

func (r *recurring) loop() {
	for {
		r.e.mu.Lock()
		r.startCalculations()
		delay := time.Until(r.scanned.Add(r.scanDelay()))
		r.e.mu.Unlock()
		timer := time.NewTimer(delay)
		select {
		case <-r.e.stop:
			timer.Stop()
			return
		case <-r.changed:
			timer.Stop()
		case <-timer.C:
			r.scan(time.Now())
		}
	}
}

// scanDelay shortens the wait while an edit has to prove that it is stable.
func (r *recurring) scanDelay() time.Duration {
	for _, item := range r.items {
		if item.held {
			return settleDelay
		}
	}
	return r.e.s.duration("recurring", "scan_interval")
}

func (r *recurring) notify() {
	select {
	case r.changed <- struct{}{}:
	default:
	}
}

// scan compares the scheduled folder with the known definitions.
func (r *recurring) scan(now time.Time) {
	r.files.Lock()
	defer r.files.Unlock()
	found, issues, err := scanSchedules(r.root)
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	r.scanned = now
	if err != nil { // Never mistake an unreachable share for deleted schedules.
		r.suspend("The scheduled folder cannot be read.", err)
		return
	}
	r.outage, r.scanIssues, r.lastScan = nil, issues, now
	for id := range found {
		r.item(id)
	}
	for id, item := range r.items {
		r.observe(item, found[id], now)
	}
}

// observe accepts a definition once two scans agree on it. A missing folder has
// an empty revision and is treated like any other edit.
func (r *recurring) observe(item *scheduleItem, seen definition, now time.Time) {
	if seen.Revision != item.definition.Revision {
		if !item.held || item.candidate != seen.Revision {
			item.hold(seen.Revision, now)
			return
		}
		if now.Sub(item.changedAt) < settleDelay {
			return
		}
	}
	seen.ID = item.definition.ID
	r.accept(item, seen, now)
}

func (item *scheduleItem) hold(revision string, now time.Time) {
	item.held, item.candidate, item.changedAt = true, revision, now
}

// accept makes d the current definition and moves the cursor if needed.
func (r *recurring) accept(item *scheduleItem, d definition, now time.Time) {
	item.definition, item.held = d, false
	r.update(item, item.record.follow(d, r.armed(d), now))
}

// refresh applies a settings change to every schedule at once. During an outage
// the definitions may not be loaded, so the next good scan does it instead.
func (r *recurring) refresh(now time.Time) {
	for _, item := range r.items {
		if r.outage == nil && !item.held {
			r.accept(item, item.definition, now)
		}
	}
	r.notify()
}

// armed reports whether the settings and the definition allow automatic runs.
func (r *recurring) armed(d definition) bool {
	return r.e.s.flag("recurring", "enabled") && d.Revision != "" && d.Issue == nil && d.Settings.Enabled &&
		(d.Settings.Schedule.Type != "script" || r.e.s.flag("recurring", "scripts_enabled"))
}

// update stores a changed record. If that fails, admissions stop until a later
// scan manages to save it.
func (r *recurring) update(item *scheduleItem, next scheduleRecord) {
	if item.damaged != nil || next == item.record && !item.unsaved {
		return
	}
	item.record = next
	err := r.store.save(next)
	item.unsaved = err != nil
	if err != nil {
		r.suspend("The schedule state cannot be saved.", err)
	}
}

func (r *recurring) suspend(message string, err error) {
	log.Printf("recurring prompts suspended: %s %v", message, err)
	r.outage = newScheduleError(http.StatusServiceUnavailable, "storage_unavailable", message)
	r.outage.Retryable = true
}

// startCalculations works out missing due times outside the engine lock.
func (r *recurring) startCalculations() {
	if r.outage != nil {
		return
	}
	for _, item := range r.items {
		if item.record.Pending.IsZero() || item.calculating || item.held || item.damaged != nil {
			continue
		}
		item.calculating = true
		r.e.tasks.Add(1)
		go func(d definition, after time.Time) {
			defer r.e.tasks.Done()
			next, err := r.next(r.ctx, r.scripts.live, d, after)
			r.finishCalculation(d, after, next, err)
		}(item.definition, item.record.Pending)
	}
}

// next returns the first occurrence of d after an instant. Scripts wait for slot.
func (r *recurring) next(ctx context.Context, slot chan struct{}, d definition, after time.Time) (time.Time, error) {
	if d.Settings.Schedule.Type == "script" {
		return r.scripts.next(ctx, slot, d.Files.Script, d.Settings.Timezone, after)
	}
	rule, issue := newTimeRule(d.Settings.Schedule, d.Settings.Timezone)
	if issue != nil {
		return time.Time{}, issue
	}
	return rule.next(after)
}

// finishCalculation drops a result that an edit has made obsolete.
func (r *recurring) finishCalculation(d definition, after, next time.Time, err error) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	item := r.items[d.ID]
	item.calculating = false
	if r.ctx.Err() != nil { // The service is stopping. The next start resumes it.
		return
	}
	if item.record.Timing == d.timing() && item.record.Pending.Equal(after) {
		r.update(item, item.record.calculated(next, err))
	}
	r.notify()
	r.e.notify()
}

// dispatch starts the next due schedule if no run is unfinished. The caller holds
// engine.mu.
func (r *recurring) dispatch(now time.Time) {
	if r.outage != nil || !r.e.s.flag("recurring", "enabled") {
		return
	}
	r.skipOverlaps(now)
	if r.outage == nil && r.e.slotOwner() == nil {
		r.admit(now)
	}
}

// skipOverlaps drops dates that arrived while a run of the same schedule was still
// working. Without it a long run would be followed at once by another.
func (r *recurring) skipOverlaps(now time.Time) {
	var latest map[string]scheduleRuns
	for id, item := range r.items {
		if !item.due(now) {
			continue
		}
		if latest == nil {
			latest = r.latestRuns()
		}
		ended := latest[id].workingUntil(now)
		if ended.Before(item.record.Next) {
			continue
		}
		log.Printf("recurring %s: skipped %s, the previous run was still working", id, item.record.Next.Format(time.RFC3339))
		r.update(item, item.record.recalculate(ended))
		r.notify()
	}
}

// admit starts the longest-waiting due schedule.
func (r *recurring) admit(now time.Time) {
	for item := r.oldestDue(now); item != nil; item = r.oldestDue(now) {
		// The folder may have changed since the last scan. Never run stale text.
		d, err := readDefinition(r.root, item.definition.ID)
		if err == nil && d.Revision == item.definition.Revision {
			r.startRun(item, d, now)
			return
		}
		item.hold(d.Revision, now)
		r.notify()
	}
}

func (item *scheduleItem) due(now time.Time) bool {
	return !item.held && item.damaged == nil && item.record.due(now)
}

func (r *recurring) oldestDue(now time.Time) *scheduleItem {
	var oldest *scheduleItem
	for _, item := range r.items {
		if !item.due(now) {
			continue
		}
		if oldest == nil || item.record.Next.Before(oldest.record.Next) ||
			item.record.Next.Equal(oldest.record.Next) && item.record.ID < oldest.record.ID {
			oldest = item
		}
	}
	return oldest
}

func (r *recurring) startRun(item *scheduleItem, d definition, now time.Time) {
	source := newOrigin(d, item.record.Next, now)
	audit := map[string][]byte{scheduleSettingsFile: d.Files.Settings}
	if d.Files.Script != nil {
		audit[scheduleScriptFile] = d.Files.Script
	}
	work := prompt{Name: schedulePromptFile, Chain: "a", Order: 1, Slug: d.ID, Raw: d.Files.Prompt, Options: d.Options}
	run, err := r.e.createRun(now, []prompt{work}, source, audit)
	if err != nil {
		r.suspend("A scheduled run could not be created.", err)
		return
	}
	log.Printf("recurring %s: run %s, revision %s, %s late", d.ID, run.ID, d.Revision, now.Sub(source.ScheduledFor).Round(time.Second))
	r.update(item, item.record.admitted(now))
	r.notify()
	// Without a nightly run nothing else would remove old worktrees.
	if now.Sub(r.cleaned) > 24*time.Hour {
		r.cleaned = now
		r.e.cleanup(now)
	}
}
