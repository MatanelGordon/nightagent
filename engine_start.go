package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// slotOwner returns the unfinished run that may launch steps. Only one run works
// at a time. An inbox snapshot taken during a recurring run waits behind it.
func (e *engine) slotOwner() *run {
	for i := len(e.runs) - 1; i >= 0; i-- { // Oldest first.
		if e.runs[i].Finished.IsZero() {
			return e.runs[i]
		}
	}
	return nil
}

// startedDirectly says which triggers make a run without taking the inbox.
func startedDirectly(trigger string) bool { return trigger == "rerun" || trigger == "immediate" }

// unfinishedInbox returns the inbox run that is active or waiting for the slot.
// A run of a schedule is not one, and neither is a run started directly: the
// nightly snapshot waits behind those.
func (e *engine) unfinishedInbox() *run {
	for _, r := range e.runs {
		if r.Finished.IsZero() && r.Origin == nil && !startedDirectly(r.Trigger) {
			return r
		}
	}
	return nil
}

// startError says why a start did not happen. trigger and createRun return it.
type startError struct {
	Reason   string   // run_active, nothing, invalid_prompt or error
	File     string   // the prompt with the mistake, for invalid_prompt
	Leftover []string // folders of the failed start that could not be removed
	Waiting  int      // waiting Markdown files, when by-name scheduling is off
	Busy     bool     // for run_active: no run is active, and a moment later the start can work
	Written  bool     // the run could not be saved well, but its run.json exists
	Err      error
}

func (e *startError) Error() string { return e.Err.Error() }
func (e *startError) Unwrap() error { return e.Err }

// trigger starts the inbox, by the schedule or by hand. It is the one way to do
// it: the nightly start, POST runs and run-now call it. Any unfinished run
// blocks a manual start. The nightly snapshot waits behind a recurring run and
// behind a directly started run.
func (e *engine) trigger(by string, now time.Time) (*run, error) {
	return e.triggerAgreed(by, now, nil)
}

// triggerAgreed is trigger with a last look at the prompts and their files
// before the run is made. What agree refuses is no failed start.
func (e *engine) triggerAgreed(by string, now time.Time, agree func([]prompt) error) (*run, error) {
	r, err := e.triggerOnce(by, now, false, agree)
	var refused *toolError
	if err != nil && !errors.As(err, &refused) {
		e.noteStartError(by, err)
	}
	return r, err
}

// triggerOnce is trigger without its record. regardless starts also while a
// prompt is being scheduled.
func (e *engine) triggerOnce(by string, now time.Time, regardless bool, agree func([]prompt) error) (*run, error) {
	active := e.slotOwner()
	if by == "schedule" {
		active = e.unfinishedInbox()
	}
	if active != nil {
		return nil, &startError{Reason: "run_active", Err: errors.New("a run is already active")}
	}
	if e.startToken != "" {
		return nil, busyError("another start is collecting its prompts right now")
	}
	return e.startInbox(now, by, true, true, regardless, agree)
}

// busyError is a start that is refused only for a moment.
func busyError(why string) *startError {
	return &startError{Reason: "run_active", Busy: true, Err: errors.New(why + ", so try again in a moment")}
}

// stopping says whether the engine is being shut down.
func (e *engine) stopping() bool {
	select {
	case <-e.stop:
		return true
	default:
		return false
	}
}

// noteStartError writes why a start of the inbox did not happen.
func (e *engine) noteStartError(by string, err error) {
	failed := &startError{Reason: "error", Err: err}
	errors.As(err, &failed)
	if failed.Reason == "nothing" {
		data := fields{"trigger": by}
		if failed.Waiting > 0 {
			data["waiting"] = failed.Waiting
		}
		events.emit(runNothingToStart, where{}, "Nothing was started, because nothing is scheduled", data)
		return
	}
	refused := fields{"trigger": by, "reason": failed.Reason, "err": err}
	if failed.File != "" {
		refused["file"] = failed.File
	}
	if len(failed.Leftover) > 0 {
		refused["leftover"] = failed.Leftover
	}
	message := "The run could not start: " + err.Error()
	if failed.Busy {
		message = "The run was not started: " + err.Error()
	} else if failed.Reason == "run_active" {
		message = "The run was not started, because another run is active"
	}
	events.emit(runNotStarted, where{}, message, refused)
}

// noteMissedNight looks once at the start whether a nightly start lies between
// the last record of the log and now. Of several, it names the newest. A night
// whose start the marker of dispatchInbox holds did run, even when the log has
// no record of it: at level warn a night writes none.
func (e *engine) noteMissedNight(last, now time.Time) {
	due := e.lastNightly(now)
	if last.IsZero() || due.IsZero() || !due.After(last) {
		return
	}
	if marker, err := os.ReadFile(filepath.Join(e.s.folder("results"), ".last-schedule")); err == nil && string(marker) == due.Format(time.RFC3339) {
		return
	}
	at := due.In(e.s.zone).Format("15:04")
	events.emit(scheduleMissed, where{}, fmt.Sprintf("NightAgent was not running at %s on %s, so that nightly run was left out", at, due.In(e.s.zone).Format("2006-01-02")), fields{"due_at": due.UTC(), "last_record_at": last.UTC(), "err": "NightAgent was not running at " + at})
}

// lastNightly is the newest nightly start whose minute is over, within a week.
func (e *engine) lastNightly(now time.Time) time.Time {
	local := now.In(e.s.zone)
	for back := 0; back <= 7; back++ {
		day := local.AddDate(0, 0, -back)
		if !slices.Contains(e.s.list("schedule", "days"), day.Weekday().String()) {
			continue
		}
		if due := wall(day, e.s.str("schedule", "start")); !due.Add(time.Minute).After(now) {
			return due
		}
	}
	return time.Time{}
}

func (e *engine) snapshotInbox(now time.Time, by string) (*run, error) {
	return e.startInbox(now, by, false, false, false, nil)
}

// beingScheduled refuses a start that would take a prompt by its name while the
// queue is copying it, since it would then run twice.
const beingScheduled = "a prompt is being scheduled right now"

func (e *engine) startInbox(now time.Time, by string, releaseLock, recheckSlot, regardless bool, agree func([]prompt) error) (*run, error) {
	if e.fault != nil { // Collecting would settle claims against runs that the restart may know better.
		return nil, &startError{Reason: "error", Err: e.fault}
	}
	if e.queueStaging != 0 && !regardless && e.byNameSources() { // Before any source is asked.
		return nil, busyError(beingScheduled)
	}
	collected, err := e.collectStart(by, releaseLock)
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	defer func() { e.startToken = "" }()
	if e.stopping() { // It also cut the collection short.
		e.finishStart(collected, false, releaseLock)
		return nil, &startError{Reason: "error", Err: errStopping}
	}
	if e.queueStaging != 0 && !regardless && len(collected.items) > 0 || collected.queueChanged {
		e.finishStart(collected, false, releaseLock)
		return nil, busyError(beingScheduled)
	}
	if recheckSlot {
		active := e.slotOwner()
		if by == "schedule" {
			active = e.unfinishedInbox()
		}
		if active != nil {
			e.finishStart(collected, false, releaseLock)
			return nil, &startError{Reason: "run_active", Err: errors.New("a run became active while prompts were being collected")}
		}
	}
	var named []prompt
	for _, item := range collected.items {
		if item != nil && item.reason == "" {
			named = append(named, item.prompts...)
		}
	}
	r, err := e.snapshotCollected(now, by, named, collected.firstSkipped, collected.token, agree)
	var failed *startError
	if errors.As(err, &failed) && failed.Written {
		e.abandonStart(collected)
		return nil, err
	}
	left := e.finishStart(collected, err == nil, releaseLock)
	if err == nil {
		noteSourceLeft(r.ID, left)
	}
	return r, err
}

func noteSourceLeft(id string, sources map[string][]sourceLeft) {
	for source, entries := range sources {
		for _, entry := range entries {
			message := fmt.Sprintf("%s stayed in its source and will not run again; removal will be retried", entry.Name)
			if entry.Why == "changed" {
				message = fmt.Sprintf("%s or its files changed after the run took them, so what is in the source now stays there", entry.Name)
			}
			data := fields{"file": entry.Name, "why": entry.Why, "err": entry.Err}
			if source != defaultSourceID {
				data["source"] = source
			}
			events.emit(promptKept, where{Run: id}, message, data)
		}
	}
}

func (e *engine) snapshotCollected(now time.Time, by string, named []prompt, skipped *startError, token string, agree func([]prompt) error) (*run, error) {
	if e.queueFault != nil {
		return nil, &startError{Reason: "error", Err: fmt.Errorf("queue state %s is unavailable: %w", queuePath(e.s), e.queueFault)}
	}
	queued, err := e.queuePrompts()
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	for _, p := range queued {
		if p.Issue != "" {
			return nil, &startError{Reason: "invalid_prompt", File: p.Name, Err: fmt.Errorf("%s: %s", p.Name, p.Issue)}
		}
	}
	runnable := mergeSourcePrompts(queued, named)
	runnable, err = orderPrompts(runnable)
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	if len(runnable) == 0 {
		if skipped != nil {
			return nil, skipped
		}
		waiting := 0
		if !e.s.flag("folders", "schedule_by_name") {
			waiting = waitingPromptCount(e.s.folder("inbox"))
		}
		return nil, &startError{Reason: "nothing", Waiting: waiting, Err: errors.New("no runnable prompts: nothing is scheduled")}
	}
	filesStaging, err := e.stageByNameFiles(runnable)
	if err != nil {
		return nil, err
	}
	if filesStaging != "" {
		defer os.RemoveAll(filesStaging)
	}
	if agree != nil {
		if err = agree(runnable); err != nil {
			return nil, err
		}
	}
	r, err := e.createRunWithToken(now, runnable, nil, nil, by, token)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, p := range runnable {
		if p.Entry != "" {
			ids = append(ids, p.Entry)
		}
	}
	if folders, takeErr := e.queueTake(ids); takeErr == nil {
		for _, folder := range folders {
			_ = removeFolder(folder)
		}
	}
	return r, nil
}

func (e *engine) stageByNameFiles(items []prompt) (string, error) {
	staging := ""
	for i := range items {
		item := &items[i]
		if item.Entry != "" || item.FilesDir != "" {
			continue
		}
		if staging == "" {
			var err error
			staging, err = os.MkdirTemp(e.s.folder("archive"), ".files-staging-*")
			if err != nil {
				return "", &startError{Reason: "error", Err: err}
			}
		}
		file := item.File
		if file == "" {
			file = item.Name
		}
		src, ok := e.sourceNamed(item.Source)
		if !ok {
			_ = os.RemoveAll(staging)
			return "", &startError{Reason: "error", File: file, Err: errSourceGone}
		}
		manifest, err := src.CopyFiles(context.Background(), file, filepath.Join(staging, item.Name), limitsOf(e.s))
		if err != nil {
			_ = os.RemoveAll(staging)
			var issue *filesError
			if errors.As(err, &issue) {
				noteFilesRefused(file, item.Source, issue)
				return "", &startError{Reason: "invalid_prompt", File: file, Err: fmt.Errorf("%s: its files were refused: %w", file, issue)}
			}
			return "", &startError{Reason: "error", File: file, Err: err}
		}
		if manifest != nil {
			item.Files, item.FilesDir = manifest, filepath.Join(staging, item.Name)
		}
	}
	return staging, nil
}

var removeInboxPrompt = os.Remove

// clearInbox removes the prompts that a run took from the inbox. One that
// changed meanwhile, or that cannot be read or removed, stays and runs again
// next time. One that is gone already is normal.
func (e *engine) clearInbox(id string, items []prompt) {
	src, ok := e.sourceNamed(defaultSourceID)
	if !ok {
		return
	}
	dir, ok := folderInbox(src.Config(), e.s)
	if !ok {
		return
	}
	for _, p := range items {
		name := p.Name
		if p.File != "" {
			name = p.File
		}
		path := filepath.Join(dir, name)
		current, err := readInboxPrompt(path)
		why := "unreadable"
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
		case !bytes.Equal(current, p.Raw):
			why, err = "changed", errors.New("the prompt changed after the run took it")
		default:
			folder := filepath.Join(dir, filesFolder(name))
			_, folderErr := os.Lstat(folder)
			folderPresent := folderErr == nil
			if folderErr != nil && !errors.Is(folderErr, os.ErrNotExist) {
				err = folderErr
				break
			}
			manifest, manifestErr := filesManifestAt(folder, limitsOf(e.s))
			if manifestErr != nil {
				err = manifestErr
				break
			}
			if !sameFilesManifest(manifest, p.Files) {
				why, err = "changed", errors.New("the prompt's files changed after the run took them")
				break
			}
			// A folder that another waiting file maps to as well stays with it.
			if folderPresent {
				var other string
				if other, err = filesSharer(dir, name); err != nil {
					break
				}
				folderPresent = other == ""
			}
			removing := ""
			if folderPresent {
				if removing, err = setFilesAside(dir, name); err != nil {
					why = "not_removed"
					break
				}
			}
			if err = removeInboxPrompt(path); err == nil {
				// The run has its own copy; a failed delete leaves only a
				// name that the next sweep deletes.
				_ = dropFilesAside(removing)
				continue
			}
			why = "not_removed"
			err = errors.Join(err, putFilesBack(dir, name, removing))
		}
		events.emit(promptKept, where{Run: id}, fmt.Sprintf("%s stayed in the inbox, so it runs again next time", name), fields{"file": name, "why": why, "err": err})
	}
}

// runFolders hold one folder for each run, named after its ID.
var runFolders = []string{"archive", "results", "responses"}

// newRunID formats the start time and adds a suffix when the ID is taken.
func (e *engine) newRunID(now time.Time) (string, error) {
	base := now.In(e.s.zone).Format(e.s.str("folders", "run_id_format"))
	for n := 1; ; n++ {
		id := base
		if n > 1 {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		taken := false
		for _, key := range runFolders {
			_, err := os.Stat(filepath.Join(e.s.folder(key), id))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			taken = taken || err == nil
		}
		if !taken {
			return id, nil
		}
	}
}

// createRun archives the prompts and commits run.json, which is the moment the
// run exists. audit holds extra private files to keep beside run.json. by is
// what started it: schedule, manual, recurring, immediate or rerun.
func (e *engine) createRun(now time.Time, items []prompt, source *origin, audit map[string][]byte, by string) (*run, error) {
	return e.createRunWithToken(now, items, source, audit, by, "")
}

func (e *engine) createRunWithToken(now time.Time, items []prompt, source *origin, audit map[string][]byte, by, token string) (*run, error) {
	if e.fault != nil {
		return nil, &startError{Reason: "error", Err: e.fault}
	}
	id, err := e.newRunID(now)
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	r, err := e.writeRunWithToken(id, now, items, source, audit, by, token)
	if err != nil {
		failed := &startError{Reason: "error", Err: err}
		if _, statErr := os.Stat(e.statePath(id)); errors.Is(statErr, os.ErrNotExist) { // The run was not committed. Leave nothing behind.
			failed.Leftover = e.discardRun(id)
		} else {
			failed.Written = true
		}
		return nil, failed
	}
	e.runs = append([]*run{r}, e.runs...)
	noteStarted(r, by)
	for _, p := range items {
		noteRemoved(where{Run: r.ID, Step: p.Name}, removedInPrompt(p))
	}
	e.updateIndex(r)
	e.notify()
	return r, nil
}

// noteStarted writes run.started for a run that now exists.
func noteStarted(r *run, by string) {
	chains := map[string]bool{}
	joins := 0
	for _, p := range r.Steps {
		chains[p.Chain] = true
		if len(p.After) > 1 {
			joins++
		}
	}
	started := fields{"trigger": by, "steps": len(r.Steps), "chains": len(chains)}
	if joins > 0 {
		started["joins"] = joins
	}
	if again := rerunNames(r); len(again) > 0 {
		started["rerun_of"] = again
	}
	if !r.Stop.IsZero() {
		started["stop_at"] = r.Stop.UTC()
	}
	if !r.Cutoff.IsZero() {
		started["cutoff_at"] = r.Cutoff.UTC()
	}
	at := where{Run: r.ID}
	if r.Origin != nil {
		at.Schedule = r.Origin.ScheduleID
	}
	events.emit(runStarted, at, fmt.Sprintf("Run %s started (%s) with %d steps in %d chains", r.ID, by, len(r.Steps), len(chains)), started)
}

// maxRerunNames is the most steps that run.started names in rerun_of.
const maxRerunNames = 20

// rerunNames are the run/step of each prompt that a run takes again, at most maxRerunNames.
func rerunNames(r *run) []string {
	var names []string
	for _, p := range r.Steps {
		if p.RerunOf != nil && len(names) < maxRerunNames {
			names = append(names, p.RerunOf.Run+"/"+p.RerunOf.Step)
		}
	}
	return names
}

// removeFolder removes a folder of a failed start. Tests replace it.
var removeFolder = os.RemoveAll

// syncRunFolder makes the new names of a run durable. Tests replace it.
var syncRunFolder = syncFolder

// discardRun removes the folders of a start that failed before its run.json was
// written, and returns those that stayed.
func (e *engine) discardRun(id string) []string {
	var leftover []string
	for _, key := range runFolders {
		folder := filepath.Join(e.s.folder(key), id)
		if err := removeFolder(folder); err != nil {
			leftover = append(leftover, folder)
		}
	}
	return leftover
}

// saveNewRun commits a new run. Tests replace it.
var saveNewRun = func(e *engine, r *run) error { return e.persist(r) }

// writeRunWithToken writes the folders and state of a new run. The archive
// keeps each prompt's bytes exactly, and recurring runs and reruns pin them
// with their digest. token is non-empty only for the run made by a collection.
func (e *engine) writeRunWithToken(id string, now time.Time, items []prompt, source *origin, audit map[string][]byte, by, token string) (*run, error) {
	stop, cutoff := e.runDeadlines(now, by)
	r := &run{ID: id, Origin: source, Trigger: by, Token: token, Started: now, Stop: stop, Cutoff: cutoff}
	tmp, err := os.MkdirTemp(e.s.folder("archive"), ".snapshot-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	filesRoot := ""
	for _, p := range items {
		if err = atomic(filepath.Join(tmp, p.Name), p.Raw, 0600); err != nil {
			return nil, err
		}
		if p.Files != nil {
			if filesRoot == "" {
				filesRoot = filepath.Join(tmp, ".files")
				if err = os.Mkdir(filesRoot, 0750); err != nil {
					return nil, err
				}
			}
			if err = filesLink(p.FilesDir, filepath.Join(filesRoot, p.Name)); err != nil {
				return nil, err
			}
		}
		s := &step{Name: p.Name, Chain: p.Chain, Slug: p.Slug, Options: p.Options, Source: p.Source, File: p.File, RerunOf: p.RerunOf, After: slices.Clone(p.After), Entry: p.Entry, Files: p.Files, Detached: e.queueEntryDetached(p.Entry) || e.historyPromptDetached(p), Status: "queued", Events: []event{{At: now, Status: "queued"}}}
		if source != nil || p.RerunOf != nil {
			s.Digest = digest(p.Raw)
		}
		r.Steps = append(r.Steps, s)
	}
	if filesRoot != "" {
		if err = syncRunFolder(filesRoot); err != nil {
			return nil, err
		}
		if err = syncRunFolder(tmp); err != nil {
			return nil, err
		}
	}
	if err = os.Rename(tmp, filepath.Join(e.s.folder("archive"), id)); err != nil {
		return nil, err
	}
	state := filepath.Dir(e.statePath(id))
	for _, dir := range []string{state, filepath.Join(e.s.folder("responses"), id)} {
		if err = os.MkdirAll(dir, 0750); err != nil {
			return nil, err
		}
	}
	// Once run.json exists the queue and the inbox let go of their prompts, so the
	// archive and the run's folders must outlast a power loss before it is written.
	for _, dir := range []string{e.s.folder("archive"), e.s.folder("results"), filepath.Dir(state), e.s.folder("responses")} {
		if err = syncRunFolder(dir); err != nil {
			return nil, err
		}
	}
	for name, content := range audit {
		if err = atomic(filepath.Join(state, name), content, 0600); err != nil {
			return nil, err
		}
	}
	if err = saveNewRun(e, r); err != nil {
		return nil, err
	}
	return r, nil
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// errStopping is a start that the end of the service cut short.
var errStopping = errors.New("NightAgent is stopping")

// maxNightlyWait is how long the night waits for a prompt that is being
// scheduled. After it, the night starts and takes that prompt if its name says
// so; the scheduling then finds that it ran (scheduleWaiting).
const maxNightlyWait = 5 * time.Minute

// nightlyStart is a nightly start that came due at the given tick.
type nightlyStart struct {
	key string
	at  time.Time
}

// waitingScheduleFile holds the key of a night that waits, in the results folder.
const waitingScheduleFile = ".waiting-schedule"

// dispatchInbox starts the nightly run once, in its configured minute. While a
// prompt is being scheduled or a manual start collects, the night waits for a
// later tick, also after its minute.
func (e *engine) dispatchInbox(now time.Time) {
	path := filepath.Join(e.s.folder("results"), ".last-schedule")
	night := e.waitingNight
	if night == nil {
		if night = e.nightlyDue(path, now); night == nil {
			return
		}
	}
	// Commit the snapshot before the marker, so a crash between them cannot lose
	// the night. A night that waited keeps the time at which it came due, because
	// its stop time and cutoff are the next ones after that.
	_, err := e.triggerOnce("schedule", night.at, now.Sub(night.at) >= maxNightlyWait, nil)
	var failed *startError
	if errors.As(err, &failed) && failed.Busy {
		e.holdNight(night)
		return
	}
	if err != nil {
		e.noteStartError("schedule", err)
	}
	if errors.Is(err, errStopping) { // A quick restart starts the night.
		e.holdNight(night)
		return
	}
	e.nightly = night.key
	if err = atomic(path, []byte(night.key), 0600); err != nil {
		noteNightlyState(path, savedError(path, err))
	}
	e.releaseNight() // After the marker, so a crash between them cannot lose the night.
}

// holdNight lets the night wait, also over a restart.
func (e *engine) holdNight(night *nightlyStart) {
	if e.waitingNight != nil {
		return
	}
	e.waitingNight = night
	path := filepath.Join(e.s.folder("results"), waitingScheduleFile)
	if err := atomic(path, []byte(night.key), 0600); err != nil {
		noteNightlyState(path, savedError(path, err))
	}
}

// releaseNight ends the wait of a night that is settled.
func (e *engine) releaseNight() {
	if e.waitingNight == nil {
		return
	}
	e.waitingNight = nil
	path := filepath.Join(e.s.folder("results"), waitingScheduleFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		noteNightlyState(path, err)
	}
}

// resumeNight looks once at the start for a night that waited when NightAgent
// stopped. It waits on when it was due less than maxNightlyWait ago, and is
// missed otherwise. It says whether there was one.
func (e *engine) resumeNight(last, now time.Time) bool {
	path := filepath.Join(e.s.folder("results"), waitingScheduleFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	var due time.Time
	if err == nil {
		due, err = time.Parse(time.RFC3339, string(raw))
	}
	if err != nil {
		noteNightlyState(path, err)
		return false
	}
	e.waitingNight = &nightlyStart{key: string(raw), at: due.In(e.s.zone)}
	marker, err := os.ReadFile(filepath.Join(e.s.folder("results"), ".last-schedule"))
	settled := err == nil && string(marker) == string(raw)
	if !settled && !now.Before(due) && now.Sub(due) < maxNightlyWait {
		return true
	}
	e.releaseNight()
	if settled || now.Before(due) || e.lastNightly(now).After(due) { // A newer night that was missed is named instead.
		return false
	}
	at := due.In(e.s.zone)
	events.emit(scheduleMissed, where{}, fmt.Sprintf("NightAgent stopped while the nightly run of %s on %s waited to start, so it was left out", at.Format("15:04"), at.Format("2006-01-02")), fields{"due_at": due.UTC(), "last_record_at": last.UTC(), "err": "NightAgent stopped while the nightly run of " + at.Format("15:04") + " waited to start"})
	return true
}

// nightlyDue is the nightly start of this minute, or nil if there is none or it
// began already. It writes schedule.triggered.
func (e *engine) nightlyDue(path string, now time.Time) *nightlyStart {
	scheduled := wall(now.In(e.s.zone), e.s.str("schedule", "start"))
	if !slices.Contains(e.s.list("schedule", "days"), scheduled.Weekday().String()) || now.Before(scheduled) || now.Sub(scheduled) >= time.Minute {
		return nil
	}
	key := scheduled.Format(time.RFC3339)
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		noteNightlyState(path, err)
	}
	// A marker that cannot be written is remembered here, so the night starts once.
	if string(b) == key || e.nightly == key {
		return nil
	}
	events.emit(scheduleTriggered, where{}, fmt.Sprintf("The nightly run of %s starts", scheduled.Format("15:04")), fields{"kind": "nightly", "due_at": scheduled.UTC(), "late_s": int(now.Sub(scheduled).Seconds())})
	return &nightlyStart{key: key, at: now}
}

// noteNightlyState writes that the marker of the last nightly start could not
// be read or written.
func noteNightlyState(path string, err error) {
	events.emit(scheduleStateFailed, where{}, "NightAgent could not read or write when the nightly run was last started", fields{"file": path, "err": err})
}
