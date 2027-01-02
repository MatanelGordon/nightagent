package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	ctx     context.Context
	changed chan struct{}

	files sync.Mutex // Serialises folder scans and managed saves.

	// folder is root itself, held open, and lock is the lock file in it. folder is the
	// identity of the scheduled folder: another folder in its place, as an empty
	// one where a share was, is not the same file. Open, it also keeps its inode from
	// being given to a new folder. Only adopt, in a scan, changes them, under files.
	folder *os.File
	lock   *os.File
	// away says that the start found none of the schedules that it should have. Only
	// a scan changes it, under files and engine.mu, so either is enough to read it.
	away      bool
	awaySince time.Time

	// The fields below are guarded by engine.mu.
	items      map[string]*scheduleItem
	scanned    time.Time // The last attempt, which sets the next one.
	lastScan   time.Time // The last scan that could read the folder.
	scanIssues []scanIssue
	// unreadable is why the last scan could not read the folder: "", schedulesUnreadable
	// or schedulesElsewhere. It gives the status the same reason as the removal of a project.
	unreadable string
	outage     *scheduleError // Set while storage problems suspend admissions.
	// For the records of an outage. scan clears outage before it knows whether
	// everything works again, so the suspension is remembered here: since when,
	// and the date whose run could not be made.
	suspendedAt time.Time
	failedStart occurrence
}

// occurrence is one date of one schedule.
type occurrence struct {
	id  string
	due time.Time
}

// scheduleItem is the live state of one schedule ID.
type scheduleItem struct {
	definition  definition
	record      scheduleRecord
	damaged     *scheduleError // The saved record is unusable, so never run or replace it.
	unsaved     bool           // The record still has to reach the disk.
	calculating bool
	// missing is a schedule that the records know and that a start with r.away did
	// not find in the folder. Nothing observes, calculates, runs or saves it until a
	// scan finds it again.
	missing bool
	// held stops admissions while the folder differs from definition. candidate
	// is the new revision, accepted once it is stable.
	held      bool
	candidate string
	changedAt time.Time
	waitedFor time.Time // The date already logged as waiting for another run.
}

// startRecurring loads the schedules and begins scanning. Only the service calls
// it, so a standalone run-now never starts extra prompts.
func (e *engine) startRecurring() error {
	root := e.s.folder("scheduled")
	if err := e.s.prepareScheduled(); err != nil {
		return err
	}
	lock, err := lockFile(filepath.Join(root, scheduledLock))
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
	ctx, cancel := context.WithCancel(context.Background())
	r.ctx, r.lock = ctx, lock
	away, markErr := r.stillAway()
	if away {
		r.away, r.awaySince = true, time.Now()
		r.markMissing(markErr)
	}
	r.scan(time.Now())
	e.mu.Lock()
	e.recurring = r
	e.mu.Unlock()
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		defer func() { closeFiles(r.lock, r.folder) }() // Scans have ended, so nothing changes them now.
		defer cancel()
		r.loop()
	}()
	return nil
}

// scheduledLock is the lock file in the scheduled folder.
const scheduledLock = ".nightagent.lock"

// awayMarker is a file beside the records of the schedules. It says that a start
// found none of them. The records are kept while the schedules are away, but the
// marker also tells the next start when the records alone do not.
const awayMarker = ".away"

// writeAwayMarker is a variable for the tests, which make the write fail.
var writeAwayMarker = func(path string) error { return atomic(path, nil, 0600) }

func (r *recurring) awayMark() string { return filepath.Join(r.store.dir, awayMarker) }

// stillAway says that the schedules are missing since this start or an earlier one,
// and remembers it until a start finds a schedule in the folder. markErr is why the
// marker could not be written, when a start that knows it has to.
func (r *recurring) stillAway() (away bool, markErr error) {
	marker := r.awayMark()
	found, _, err := scanSchedules(r.root)
	if _, statErr := os.Lstat(marker); statErr == nil {
		if err == nil && len(found) > 0 { // The way out: there is a schedule again.
			_ = os.Remove(marker)
			return false, nil
		}
		return true, nil
	}
	if !r.knownAway() {
		return false, nil
	}
	// Without the marker this start still knows it, and only the next one does not.
	return true, writeAwayMarker(marker)
}

// known says that the schedule was in the folder when NightAgent last looked. A
// damaged record counts: nobody can tell what was in it.
func (item *scheduleItem) known() bool {
	return item.damaged != nil || item.record.Revision != "" && !item.record.Retired
}

// knownAway says that the folder has none of the schedules that were there when
// NightAgent stopped, as when a share is not mounted yet.
func (r *recurring) knownAway() bool {
	known := false
	for id, item := range r.items {
		if !item.known() {
			continue
		}
		if exists(filepath.Join(r.root, id)) {
			return false
		}
		known = true
	}
	return known
}

// markMissing marks the schedules of the records that this start did not find, and
// writes schedule.missing.
func (r *recurring) markMissing(markErr error) {
	missing := 0
	for id, item := range r.items {
		if !item.known() || item.damaged != nil || exists(filepath.Join(r.root, id)) {
			continue
		}
		item.missing = true
		missing++
	}
	cause := markErr
	if cause == nil {
		cause = errors.New("none of the schedules that NightAgent knew is in the folder")
	} else {
		cause = fmt.Errorf("the mark for the next start could not be written: %w", markErr)
	}
	events.emit(scheduleMissing, where{}, fmt.Sprintf("NightAgent found none of the schedules that it knew (%d). They are kept and do not run", missing), fields{"schedules": missing, "err": cause})
}

func newRecurring(e *engine, root string) (*recurring, error) {
	if err := recoverTransactions(root); err != nil {
		return nil, fmt.Errorf("recover scheduled folder: %w", err)
	}
	folder, err := os.Open(root)
	if err != nil {
		return nil, fmt.Errorf("open scheduled folder: %w", err)
	}
	r := &recurring{e: e, root: root, folder: folder, store: newScheduleStore(e.s), scripts: newScriptRunner(), ctx: context.Background(), changed: make(chan struct{}, 1), items: map[string]*scheduleItem{}}
	records, damaged, err := r.store.load()
	if err != nil {
		_ = folder.Close()
		return nil, err
	}
	for id, record := range records {
		r.items[id] = &scheduleItem{record: record, definition: definition{ID: id, Revision: record.Revision}}
	}
	for id, err := range damaged {
		events.emit(scheduleStateDamaged, where{Schedule: id}, "The saved state of the schedule "+id+" cannot be read, so it does not run: "+err.Error(), fields{"file": r.store.path(id), "err": err})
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
			events.emit(scheduleStateRepaired, where{Schedule: run.Origin.ScheduleID}, "The saved state of the schedule "+run.Origin.ScheduleID+" did not know its run "+run.ID+" and was corrected",
				fields{"last_run": run.ID, "err": "the state was older than the last run"})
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
	elsewhere, adopted := false, false
	// Another folder in the place of the opened one, as an empty one where a share
	// was, must not retire the records. The look is not made under e.mu, because a
	// dead share holds it.
	if err == nil && !r.opened() {
		found, issues, err = r.adopt()
		adopted, elsewhere = err == nil, err != nil
	}
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	r.scanned = now
	if err != nil { // Never mistake an unreachable share for deleted schedules.
		if elsewhere {
			r.unreadable = schedulesElsewhere
			r.suspend("folder", schedulesElsewhere, err)
		} else {
			r.unreadable = schedulesUnreadable
			r.suspend("folder", "The scheduled folder cannot be read.", err)
		}
		return
	}
	noteScanIssues(r.scanIssues, issues)
	r.outage, r.scanIssues, r.lastScan, r.unreadable = nil, issues, now, ""
	for id := range found {
		r.item(id)
	}
	back, missing := adopted, false
	for id, item := range r.items {
		if item.missing && found[id].Revision == "" {
			missing = true
			continue
		}
		back = back || item.missing
		item.missing = false
		r.observe(item, found[id], now)
	}
	if r.away && back && !missing {
		r.awayEnded()
	}
	r.noteResumed(now)
}

// adopt takes the folder that is at root now in place of the opened one, as when a
// share is mounted after the start or comes back as another file system, and gives
// its schedules. Every known schedule has to be in it, so taking it forgets none: an
// old copy under the mount point or a folder that is still being filled can have some
// of them. No other NightAgent may have it. The caller holds r.files and not e.mu.
func (r *recurring) adopt() (map[string]definition, []scanIssue, error) {
	folder, err := os.Open(r.root)
	if err != nil {
		return nil, nil, err
	}
	if _, _, err = r.readKnown(folder); err != nil {
		closeFiles(folder)
		return nil, nil, err
	}
	folderLooked()
	lock, err := lockFile(filepath.Join(r.root, scheduledLock))
	if err != nil {
		closeFiles(folder)
		return nil, nil, fmt.Errorf("lock the scheduled folder %s: %w", r.root, err)
	}
	var found map[string]definition
	var issues []scanIssue
	if err = recoverTransactions(r.root); err == nil {
		found, issues, err = r.readKnown(folder) // The share can go away at any time.
	}
	if err != nil {
		closeFiles(lock, folder)
		return nil, nil, err
	}
	// A share that is dead can hold the close, and with it the scan.
	go closeFiles(r.lock, r.folder)
	r.lock, r.folder = lock, folder
	return found, issues, nil
}

// readKnown reads the schedules at root and fails unless root is this folder, also
// after the reading, and has every known schedule. When none is known, nothing can be
// lost, and any schedule is enough.
func (r *recurring) readKnown(folder *os.File) (map[string]definition, []scanIssue, error) {
	found, issues, err := scanSchedules(r.root)
	if err != nil {
		return nil, nil, err
	}
	if !isFolderAt(folder, r.root) {
		return nil, nil, fmt.Errorf("the scheduled folder %s changed while it was read", r.root)
	}
	known, lacking := 0, 0
	r.e.mu.Lock()
	for id, item := range r.items {
		if !item.known() {
			continue
		}
		known++
		if found[id].Revision == "" {
			lacking++
		}
	}
	r.e.mu.Unlock()
	if lacking > 0 || len(found) == 0 {
		return nil, nil, fmt.Errorf("the scheduled folder %s is not the folder that NightAgent opened, and %d of the %d schedules that it knows are not in it", r.root, lacking, known)
	}
	return found, issues, nil
}

// folderLooked is a test hook: adopt has read the folder and not taken it yet.
var folderLooked = func() {}

// closeFiles closes files that were only read or locked, so an error says nothing.
func closeFiles(files ...*os.File) {
	for _, file := range files {
		_ = file.Close()
	}
}

// awayEnded forgets that the start found none of the schedules, because a scan has
// them all. The suspension that noteResumed tells of began with the start.
func (r *recurring) awayEnded() {
	r.away = false
	_ = os.Remove(r.awayMark()) // A start that finds it beside schedules removes it too.
	if r.suspendedAt.IsZero() || r.awaySince.Before(r.suspendedAt) {
		r.suspendedAt = r.awaySince
	}
}

// noteScanIssues writes schedule.invalid for each problem of the folder that
// the scan before did not have.
func noteScanIssues(before, now []scanIssue) {
	for _, issue := range now {
		if slices.ContainsFunc(before, func(old scanIssue) bool {
			return old.Entry == issue.Entry && old.Issue.Code == issue.Issue.Code && old.Issue.Message == issue.Issue.Message
		}) {
			continue
		}
		at := where{}
		if validScheduleID(issue.Entry) {
			at.Schedule = issue.Entry
		}
		events.emit(scheduleInvalid, at, "The entry "+issue.Entry+" of the scheduled folder cannot be used: "+issue.Issue.Message,
			fields{"code": issue.Issue.Code, "file": issue.Entry, "err": issue.Issue.Message})
	}
}

// noteResumed writes schedule.resumed when nothing suspends recurring prompts
// any more. A run that could not be made counts until one is made or its date
// is gone.
func (r *recurring) noteResumed(now time.Time) {
	if item := r.items[r.failedStart.id]; item == nil || !item.due(now) || !item.record.Next.Equal(r.failedStart.due) {
		r.failedStart = occurrence{}
	}
	if r.suspendedAt.IsZero() || r.outage != nil || r.failedStart.id != "" {
		return
	}
	events.emit(scheduleResumed, where{}, "Schedules start again", fields{"suspended_s": int(time.Since(r.suspendedAt).Seconds())})
	r.suspendedAt = time.Time{}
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
	previous := item.definition
	item.definition, item.held = d, false
	if d.Revision != previous.Revision {
		noteChange(previous, d)
	}
	r.update(item, item.record.follow(d, r.armed(d), now))
}

// noteChange writes schedule.changed for a new version of a schedule, and
// schedule.invalid when that version cannot be used.
func noteChange(previous, d definition) {
	change, kind := "edited", d.Settings.Schedule.Type
	known := previous.Settings.Version != 0 && previous.Issue == nil && d.Issue == nil
	switch {
	case d.Revision == "":
		change, kind = "removed", previous.Settings.Schedule.Type
	case previous.Revision == "":
		change = "added"
	case known && !previous.Settings.Enabled && d.Settings.Enabled:
		change = "enabled"
	case known && previous.Settings.Enabled && !d.Settings.Enabled:
		change = "disabled"
	}
	at := where{Schedule: d.ID}
	events.emit(scheduleChanged, at, "The schedule "+d.ID+" was "+change, fields{"change": change, "revision": d.Revision, "type": kind})
	if d.Issue == nil {
		return
	}
	invalid := fields{"code": d.Issue.Code, "err": d.Issue.Message}
	if file := issueFile(d.Issue); file != "" {
		invalid["file"] = d.ID + "/" + file
	}
	events.emit(scheduleInvalid, at, "The schedule "+d.ID+" cannot be used: "+d.Issue.Message, invalid)
}

// issueFile is the file of a definition that an issue is about, or "".
func issueFile(issue *scheduleError) string {
	for field := range issue.Fields {
		for prefix, file := range map[string]string{"settings": scheduleSettingsFile, "prompt": schedulePromptFile, "script": scheduleScriptFile} {
			if strings.HasPrefix(field, prefix) {
				return file
			}
		}
	}
	return ""
}

// refresh applies a settings change to every schedule at once. During an outage
// the definitions may not be loaded, so the next good scan does it instead.
func (r *recurring) refresh(now time.Time) {
	for _, item := range r.items {
		if r.outage == nil && !item.held && !item.missing {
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
	if item.damaged != nil || item.missing || next == item.record && !item.unsaved {
		return
	}
	item.record = next
	err := r.store.save(next)
	item.unsaved = err != nil
	if err != nil {
		r.suspend("state", "The schedule state cannot be saved.", err)
	}
}

// suspend stops admissions until a scan finds everything working. reason is
// folder, state or run. Only the start of an outage is a record.
func (r *recurring) suspend(reason, message string, err error) {
	r.outage = newScheduleError(http.StatusServiceUnavailable, "storage_unavailable", message)
	r.outage.Retryable = true
	if !r.suspendedAt.IsZero() {
		return
	}
	r.suspendedAt = time.Now()
	events.emit(scheduleSuspended, where{}, "Schedules are suspended. "+message+" "+err.Error(), fields{"reason": reason, "err": err})
}

// startCalculations works out missing due times outside the engine lock.
func (r *recurring) startCalculations() {
	if r.outage != nil {
		return
	}
	for _, item := range r.items {
		if item.record.Pending.IsZero() || item.calculating || item.held || item.damaged != nil || item.missing {
			continue
		}
		item.calculating = true
		r.e.tasks.Add(1)
		go func(d definition, after time.Time) {
			defer r.e.tasks.Done()
			started := time.Now()
			next, err := r.scripts.nextFor(r.ctx, r.scripts.live, d, after)
			r.finishCalculation(d, after, next, err, time.Since(started))
		}(item.definition, item.record.Pending)
	}
}

// finishCalculation drops a result that an edit has made obsolete. took is how
// long the calculation ran.
func (r *recurring) finishCalculation(d definition, after, next time.Time, err error, took time.Duration) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	item := r.items[d.ID]
	item.calculating = false
	if r.ctx.Err() != nil { // The service is stopping. The next start resumes it.
		return
	}
	used := item.record.Timing == d.timing() && item.record.Pending.Equal(after)
	if used {
		r.update(item, item.record.calculated(next, err))
	}
	noteCalculation(d, "next_run", next, err, took, used)
	r.notify()
	r.e.notify()
}

// calculationCodes are the codes of a date that could not be worked out.
var calculationCodes = []string{"script_timeout", "script_limit", "script_error", "script_syntax", "script_output", "no_occurrence", "runtime_unavailable", "calculation_failed"}

// noteCalculation writes what working out the next date of d gave. purpose is
// next_run or save. A script that gave a date is schedule.evaluated, even when
// the date is not used; a date that could not be worked out is
// schedule.eval_failed, for every type, when it counts.
func noteCalculation(d definition, purpose string, next time.Time, err error, took time.Duration, used bool) {
	at, kind := where{Schedule: d.ID}, d.Settings.Schedule.Type
	if err == nil {
		if kind == "script" {
			events.emit(scheduleEvaluated, at, fmt.Sprintf("The script of %s gave its next date, %s", d.ID, next.UTC().Format(time.RFC3339)),
				fields{"for": purpose, "next_at": next.UTC(), "duration_ms": took.Milliseconds(), "revision": d.Revision, "used": used})
		}
		return
	}
	var issue *scheduleError
	code := "calculation_failed"
	if errors.As(err, &issue) {
		code = issue.Code
	}
	if !used || !slices.Contains(calculationCodes, code) || errors.Is(err, context.Canceled) {
		return
	}
	effect := "blocked"
	if purpose == "save" {
		effect = "save_refused"
	}
	failed := fields{"for": purpose, "effect": effect, "code": code, "type": kind, "revision": d.Revision, "err": err}
	if kind == "script" {
		failed["duration_ms"] = took.Milliseconds()
	}
	events.emit(scheduleEvalFailed, at, "The next date of "+d.ID+" could not be worked out: "+err.Error(), failed)
}

// dispatch starts the next due schedule if no run is unfinished. The caller holds
// engine.mu.
func (r *recurring) dispatch(now time.Time) {
	if r.outage != nil || !r.e.s.flag("recurring", "enabled") {
		return
	}
	r.skipOverlaps(now)
	if r.outage != nil {
		return
	}
	if owner := r.e.slotOwner(); owner != nil {
		r.noteWaiting(owner, now)
		return
	}
	r.admit(now)
}

// noteWaiting writes schedule.waiting once for each date that waits for
// another run.
func (r *recurring) noteWaiting(owner *run, now time.Time) {
	for id, item := range r.items {
		if !item.due(now) || item.waitedFor.Equal(item.record.Next) {
			continue
		}
		item.waitedFor = item.record.Next
		events.emit(scheduleWaiting, where{Schedule: id}, "The schedule "+id+" is due and waits for the run "+owner.ID,
			fields{"due_at": item.record.Next, "active_run": owner.ID})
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
		previous := latest[id].active
		if previous == nil {
			previous = latest[id].last
		}
		events.emit(scheduleSkipped, where{Schedule: id}, fmt.Sprintf("The date %s of %s was left out, because its run %s was still working", item.record.Next.Format(time.RFC3339), id, previous.ID),
			fields{"due_at": item.record.Next, "previous_run": previous.ID})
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
	return !item.held && !item.missing && item.damaged == nil && item.record.due(now)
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
	// A date whose run could not be made is tried again after each scan. Only
	// the first try is a record.
	date := occurrence{d.ID, source.ScheduledFor}
	again := r.failedStart.id == d.ID && r.failedStart.due.Equal(date.due)
	at := where{Schedule: d.ID}
	if !again {
		events.emit(scheduleTriggered, at, fmt.Sprintf("The schedule %s starts its run of %s", d.ID, source.ScheduledFor.Format(time.RFC3339)),
			fields{"kind": "recurring", "due_at": source.ScheduledFor, "late_s": int(now.Sub(source.ScheduledFor) / time.Second), "revision": d.Revision})
	}
	audit := map[string][]byte{scheduleSettingsFile: d.Files.Settings}
	if d.Files.Script != nil {
		audit[scheduleScriptFile] = d.Files.Script
	}
	work := prompt{Name: schedulePromptFile, Chain: "a", Order: 1, Slug: d.ID, Raw: d.Files.Prompt, Options: d.Options}
	_, err := r.e.createRun(now, []prompt{work}, source, audit, "recurring")
	if err != nil {
		if !again {
			r.failedStart = date
			noteNotStarted(at, err)
		}
		r.suspend("run", "A scheduled run could not be created.", err)
		return
	}
	r.failedStart = occurrence{}
	r.update(item, item.record.admitted(now))
	r.noteResumed(now)
	r.notify()
}

// noteNotStarted writes run.not_started for a recurring prompt.
func noteNotStarted(at where, err error) {
	failed := fields{"trigger": "recurring", "reason": "error", "err": err}
	var start *startError
	if errors.As(err, &start) {
		failed["reason"] = start.Reason
		if start.File != "" {
			failed["file"] = start.File
		}
		if len(start.Leftover) > 0 {
			failed["leftover"] = start.Leftover
		}
	}
	events.emit(runNotStarted, at, "The schedule "+at.Schedule+" could not start its run: "+err.Error(), failed)
}
