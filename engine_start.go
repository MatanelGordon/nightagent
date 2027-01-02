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
// at a time. A run that was started directly during another one waits behind it,
// and the chain starts nothing while there is an owner.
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
// A run of a schedule is not one, and neither is a run started directly. Only a
// run from an earlier release can still wait for the slot.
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
	Reason   string   // run_active, hours_closed, nothing, invalid_prompt or error
	File     string   // the prompt with the mistake, for invalid_prompt
	Leftover []string // folders of the failed start that could not be removed
	Waiting  int      // waiting Markdown files, when by-name scheduling is off
	Busy     bool     // for run_active: no run is active, and a moment later the start can work
	Written  bool     // the run could not be saved well, but its run.json exists
	Stays    bool     // for invalid_prompt: every source answered, and the chain holds only prompts that stay in it
	Err      error
}

func (e *startError) Error() string { return e.Err.Error() }
func (e *startError) Unwrap() error { return e.Err }

// trigger starts the inbox by hand. Any unfinished run blocks it.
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

// triggerOnce is trigger without its record. It is the one way to start the
// inbox: the chain (dispatchChain), POST runs and run-now call it. regardless
// starts also while a prompt is being added.
func (e *engine) triggerOnce(by string, now time.Time, regardless bool, agree func([]prompt) error) (*run, error) {
	if e.slotOwner() != nil {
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
	} else if failed.Reason == "hours_closed" {
		message = "The chain did not start, because the working hours closed while it collected the prompts. The prompts stay and start when the hours hold again."
	}
	events.emit(runNotStarted, where{}, message, refused)
}

func (e *engine) snapshotInbox(now time.Time, by string) (*run, error) {
	return e.startInbox(now, by, false, false, false, nil)
}

// beingScheduled refuses a start that would take a prompt by its name while the
// queue is copying it, since it would then run twice.
const beingScheduled = "a prompt is being scheduled right now"

// collectingFor says how long a start has been collecting its prompts. Tests replace it.
var collectingFor = time.Since

func (e *engine) startInbox(now time.Time, by string, releaseLock, recheckSlot, regardless bool, agree func([]prompt) error) (*run, error) {
	if e.fault != nil { // Collecting would settle claims against runs that the restart may know better.
		return nil, &startError{Reason: "error", Err: e.fault}
	}
	if e.queueStaging != 0 && !regardless && e.byNameSources() { // Before any source is asked.
		return nil, busyError(beingScheduled)
	}
	began := time.Now()
	_, inHours := e.s.hoursAt(now)
	byHours := by == "schedule" && !regardless && inHours
	collected, err := e.collectStart(by, releaseLock, e.takesKept(by, now))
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
		if e.slotOwner() != nil {
			e.finishStart(collected, false, releaseLock)
			return nil, &startError{Reason: "run_active", Err: errors.New("a run became active while prompts were being collected")}
		}
	}
	// The settings can change while the lock is released for the collection, and
	// the hours can end by the clock. A start of the chain that the working hours
	// made due is theirs no more when they closed meanwhile: its prompts stay
	// where they are. now stays the time of the run.
	if byHours {
		if _, still := e.s.hoursAt(now.Add(collectingFor(began))); !still {
			e.finishStart(collected, false, releaseLock)
			return nil, &startError{Reason: "hours_closed", Err: errors.New("the working hours closed while prompts were being collected")}
		}
	}
	var named []prompt
	for _, item := range collected.items {
		if item != nil && item.reason == "" {
			named = append(named, item.prompts...)
		}
	}
	r, err := e.snapshotCollected(now, by, named, collected, agree)
	var failed *startError
	if errors.As(err, &failed) && failed.Written {
		e.abandonStart(collected)
		return nil, err
	}
	left := e.finishStart(collected, err == nil, releaseLock)
	if err == nil {
		noteRemovedOriginals(collected, left)
		e.clearRemovedOriginals(collected, left)
		noteSourceLeft(r.ID, left)
	}
	return r, err
}

func noteSourceLeft(id string, sources map[string][]sourceLeft) {
	for source, entries := range sources {
		for _, entry := range entries {
			message := fmt.Sprintf("%s stayed in its source and will not run again; removal will be retried", entry.Name)
			switch entry.Why {
			case "changed":
				message = fmt.Sprintf("%s or its files changed after the run took them, so what is in the source now stays there", entry.Name)
			case "claim_kept", "claim_unknown": // It can be a prompt that is not in the run.
				message = fmt.Sprintf("%s may still be claimed in its source; the next start of this NightAgent ends the claim, and a prompt that did not run goes back and can run again", entry.Name)
			case "set_aside": // It is of an earlier start, not of this run.
				message = fmt.Sprintf("%s of an earlier start was set aside in its source, because it may have changed after its run or a new prompt has its name; it never runs by itself", entry.Name)
			case "being_written": // It was not taken, so it is not in the run.
				message = fmt.Sprintf("%s or a prompt of its chain was written to just before the start, so it stayed in its source; the next start takes it", entry.Name)
			case "read_refused": // It was not taken either.
				message = fmt.Sprintf("%s or a prompt of its chain could not be read when the start claimed it, so it was not taken and is in its source again; the next start tries again", entry.Name)
			}
			data := fields{"file": entry.Name, "why": entry.Why, "err": entry.Err}
			if source != defaultSourceID {
				data["source"] = source
			}
			events.emit(promptKept, where{Run: id}, message, data)
		}
	}
}

func (e *engine) snapshotCollected(now time.Time, by string, named []prompt, collected *collectedStart, agree func([]prompt) error) (*run, error) {
	if e.queueFault != nil {
		return nil, &startError{Reason: "error", Err: fmt.Errorf("queue state %s is unavailable: %w", queuePath(e.s), e.queueFault)}
	}
	queued, err := e.queuePrompts()
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	// A prompt with a mistake stays in the chain with those that wait for it.
	// The others start.
	queued, stays := withoutInvalid(queued, heldByLinks(e.queue, e.stepLinks(e.queue)))
	runnable := mergeSourcePrompts(queued, named)
	runnable, err = orderPrompts(runnable)
	if err != nil {
		return nil, &startError{Reason: "error", Err: err}
	}
	if len(runnable) == 0 {
		for _, entry := range e.queue.Entries {
			if issue := stays[entry.ID]; issue != "" {
				e.keepInChain(stays)
				return nil, &startError{Reason: "invalid_prompt", File: entry.Name, Stays: collected.firstSkipped == nil, Err: fmt.Errorf("%s: %s", entry.Name, issue)}
			}
		}
		if collected.firstSkipped != nil {
			return nil, collected.firstSkipped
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
	e.markOriginals(runnable, collected)
	r, err := e.createRunWithToken(now, runnable, nil, nil, by, collected.token)
	if err != nil {
		return nil, err
	}
	e.missed = nil
	var ids []string
	for _, p := range runnable {
		if p.Entry != "" {
			ids = append(ids, p.Entry)
		}
	}
	if folders, takeErr := e.queueTake(ids, r.ID); takeErr == nil {
		for _, folder := range folders {
			_ = removeFolder(folder)
		}
	}
	e.keepInChain(stays)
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
// The caller holds e.mu.
func (e *engine) writeRunWithToken(id string, now time.Time, items []prompt, source *origin, audit map[string][]byte, by, token string) (*run, error) {
	stop, cutoff := e.runDeadlines(now, by, source != nil)
	r := &run{ID: id, Origin: source, Trigger: by, Token: token, Started: now, Stop: stop, Cutoff: cutoff}
	if err := recordHistoryFolder(e.s); err != nil {
		return nil, err
	}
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
		s := &step{Name: p.Name, Chain: p.Chain, Slug: p.Slug, Options: p.Options, Source: p.Source, File: p.File, RerunOf: p.RerunOf, After: slices.Clone(p.After), AfterSteps: slices.Clone(p.AfterSteps), Number: p.Number, Line: p.Line, Entry: p.Entry, Files: p.Files, RequiresSuccess: boolRef(p.RequiresSuccess), Detached: e.queueEntryDetached(p.Entry) || e.historyPromptDetached(p), OriginalLeft: p.OriginalLeft, Project: e.pinAtStart(p.Options), ProjectChoice: p.ProjectChoice, optionsOfText: true, Status: "queued", Events: []event{{At: now, Status: "queued"}}}
		if source != nil || p.RerunOf != nil {
			s.Digest = digest(p.Raw)
		}
		// A run with a token has prompts of a source. The default inbox is one too,
		// and has no name in the step.
		if token != "" || p.OriginalLeft != "" || canonicalWaitingSource(p.Source) != "" {
			s.SourceDigest = digest(p.Raw)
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
