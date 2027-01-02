package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"syscall"
	"time"
)

type event struct {
	At     time.Time `json:"at"`
	Status string    `json:"status"`
	Note   string    `json:"note,omitempty"`
}
type step struct {
	Name        string    `json:"name"`
	Chain       string    `json:"chain"`
	Slug        string    `json:"slug"`
	Status      string    `json:"status"`
	Session     string    `json:"session,omitempty"`
	OutputDir   string    `json:"output_dir,omitempty"`
	Harness     string    `json:"harness,omitempty"`
	Attempts    int       `json:"attempts"`
	Failures    int       `json:"failures"`
	Waits       int       `json:"waits"`
	Started     time.Time `json:"started"`
	Finished    time.Time `json:"finished"`
	Next        time.Time `json:"next"`
	Events      []event   `json:"events"`
	Branch      string    `json:"branch,omitempty"`
	Commits     string    `json:"commits,omitempty"`
	StartCommit string    `json:"start_commit,omitempty"`
	Diff        string    `json:"diff,omitempty"`
	Report      string    `json:"report,omitempty"`
	ReportNext  time.Time `json:"report_next"`
	ReportAt    time.Time `json:"report_at"`      // when the report was last written
	Page        bool      `json:"page,omitempty"` // the answer holds an HTML page
	Options     overrides `json:"options"`
	// Digest pins the archived prompt of a recurring run or of a rerun.
	Digest string `json:"digest,omitempty"`
	// Told is the output folder that the saved session was told. With OutputID it
	// is the folder of this step alone, for every session of it (output_own.go).
	Told     *toldOutput `json:"told_output,omitempty"`
	OutputID string      `json:"output_id,omitempty"`
	// OutputFiles says how many files that folder had after the last attempt.
	OutputFiles *outputFiles `json:"output_files,omitempty"`
	// Output says that the step log was cut at its limit or removed by age.
	Output *outputState `json:"output,omitempty"`
	// Source is the source ID the prompt came from; "" for folders.inbox,
	// recurring runs and runs from before sources.
	Source string `json:"source,omitempty"`
	// SourceDigest is the digest of the text of a prompt from Source that this step
	// has, which can be one that was edited in the chain. A file of its name that is
	// found claimed after a crash ran only when it has this text. It pins nothing:
	// Digest does that.
	SourceDigest string `json:"source_digest,omitempty"`
	// File is the prompt's name in its source; "" means the same as Name.
	File string `json:"file,omitempty"`
	// RerunOf is the step that History ran again as this one.
	RerunOf *rerunOf `json:"rerun_of,omitempty"`
	// After names the steps this one waits for. Runs from earlier releases have none.
	After []string `json:"after,omitempty"`
	// Entry is the queue entry this step consumed.
	Entry string `json:"entry,omitempty"`
	// AfterSteps are the steps of earlier runs it waited for in the chain, and
	// Number is the number it had on its line there.
	AfterSteps []stepRef `json:"after_steps,omitempty"`
	Number     int       `json:"number,omitempty"`
	// Line is the line of an earlier run that it carries on, which names its
	// {branch} (lines.go). Without one its own line does.
	Line *runLine `json:"line,omitempty"`
	// Files is the manifest of the archived folder that travels with this step.
	Files *filesManifest `json:"files,omitempty"`
	// Publish is the state of copying this step's outputs back to its source.
	Publish *publishState `json:"publish,omitempty"`
	// Detached keeps a queued prompt local after its source is removed.
	Detached bool `json:"detached,omitempty"`
	// OriginalLeft says that this step ran a copy from the chain and that the start
	// left its original in the source, where it must not run again. It is the place
	// of the original (originalPlace), and is cleared when the original is gone.
	OriginalLeft string `json:"original_left,omitempty"`
	// RequiresSuccess says that it runs only if every step it waits for
	// succeeded. A run from before this key has none, which reads as true.
	RequiresSuccess *bool `json:"requires_success,omitempty"`
	// FailedParents are the steps it waited for that had failed when its first
	// session started (parent_saved.go).
	FailedParents []failedParent `json:"failed_parents,omitempty"`
	// Project is the project that the prompt names, and the folder of it that the
	// saved session worked in (projects_pin.go). A change replaces the pointer.
	Project *stepProject `json:"project,omitempty"`
	// ProjectChoice is the project chosen beside the text (projects_choice.go).
	ProjectChoice *projectChoice `json:"project_choice,omitempty"`
	// optionsOfText says that Options are as the text of the prompt gives them.
	// run.json lacks two of them, so a step that was read from it does not say it.
	optionsOfText bool
}

// rerunOf names the step of an earlier run whose archived prompt a step runs
// again. Edited says the operator changed the text first.
type rerunOf struct {
	Run    string `json:"run"`
	Step   string `json:"step"`
	Edited bool   `json:"edited,omitempty"`
}

// sourceFile is the prompt's name in its source: File, or Name when File is "".
func (p *step) sourceFile() string {
	if p.File != "" {
		return p.File
	}
	return p.Name
}

type run struct {
	ID       string    `json:"id"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished"`
	Stop     time.Time `json:"stop"`
	Cutoff   time.Time `json:"cutoff"`
	Paused   bool      `json:"paused"`
	Steps    []*step   `json:"steps"`
	// Origin is set on runs started by a recurring prompt.
	Origin *origin `json:"origin,omitempty"`
	// Trigger is what started the run: schedule, manual, recurring, immediate or rerun.
	// Runs from before this release have none.
	Trigger string `json:"trigger,omitempty"`
	// Archive is set once history.keep_days removed the run's prompt copies.
	Archive *outputState `json:"archive,omitempty"`
	// Token identifies the source claims made for this start.
	Token string `json:"token,omitempty"`
}
type job struct{ run, step string }
type engine struct {
	// risk is the last answer of dataAtRisk, so a status read does not ask a
	// slow disk each time.
	risk struct {
		sync.Mutex
		at    time.Time
		path  string
		value bool
	}

	// folderSaves lets one save at a time check and change the folders. It is
	// taken before mu, which is not held while a folder is looked at.
	folderSaves sync.Mutex

	// projectSaves lets one request or attempt at a time change projects.json. It
	// is taken before mu, which is not held while a folder of a project is looked
	// at, nor while the file is written. Only a change that needs the project to be
	// unused (saveUnused), or that moves its folder (saveEntry), writes it under mu.
	// The order of the locks is projectMoves, projectSaves, recurring.files, mu.
	projectSaves sync.Mutex
	// projectMoves lets one move of a project folder to or from the trash run at a
	// time, from its begin to its end (projects_trash.go). It is taken before
	// projectSaves, and held while the disk is looked at.
	projectMoves sync.Mutex
	// projects is projects.json as it was read and saved, and projectsFault is
	// why it cannot be used until a restart; both under mu.
	projects      projectsDisk
	projectsFault error
	// projectTexts has the project that the text of a waiting step or prompt names,
	// or "", so that a poll does not read the text again (projects_use.go); under mu.
	projectTexts map[string]string
	// busy counts the downloads, pushes and clones that work on the folder of a
	// project, by its ID (projectWorks); under mu.
	busy map[string]int

	mu      sync.Mutex
	s       *settings
	pending *settings
	model   func(*settings) *reportModel
	runs    []*run
	workers map[job]context.CancelFunc
	// folderWaits are the steps at work that wait for their output folder
	// (runner_folder_wait.go). It is never saved.
	folderWaits map[job]bool
	reports     map[job]bool
	lock        *os.File
	wake        chan struct{}
	done        chan struct{}
	stop        chan struct{}
	tasks       sync.WaitGroup
	fault       error
	// queue and queueFault are protected by mu. A queue fault prevents starts
	// while the service and its history remain available.
	queue      *queueState
	queueFault error
	// queueStaging counts the queue changes that are staging prompts outside
	// the lock; under mu.
	queueStaging int
	// draftMu excludes waiting edits during the final check and removal of
	// queue copies. Acquire it before mu, never while holding mu.
	draftMu sync.RWMutex
	// enqueueMu orders the check and write of enqueuePrompt. Callers never hold
	// mu; enqueuePrompt takes enqueueMu before its short commit under mu.
	enqueueMu sync.Mutex
	// sources is an immutable snapshot. sourceStates is protected by mu.
	sources      syncatomic.Pointer[sourceSet]
	sourceStates map[string]sourceState
	// sourceTests has a lock of its own.
	sourceTests sourceTestPasses
	// startToken is copied into the first run.json written for a collected start.
	startToken string
	// stuckCollections has the connections of sources whose collection was given
	// up and has not ended yet. It has a lock of its own.
	stuckCollections sync.Map
	// recurring is nil unless this process schedules recurring prompts.
	recurring *recurring
	// For the records of the start and the stop: serve or run-now, when the log
	// was opened, and how the stop before went.
	mode     string
	opened   time.Time
	previous lastRecord
	looping  bool // the loop runs, guarded by mu
	ending   sync.Once
	// What is remembered between two ticks about starting the chain.
	chain chainState
	// The last working hours that passed without NightAgent, until a run takes
	// the chain.
	missed *missedNight
	// The last removal of old step logs, and the settings it used.
	removedAt  time.Time
	removedFor *settings
	// When the last sweep of the temporary projects began, and whether it still
	// runs (projects_clock.go); under mu.
	sweptAt  time.Time
	sweeping bool
	mcp      *mcpServer
	hooks    *hookRunner
}

// openEngine is newEngine with its loop started at once, as the tests use it.
func openEngine(s *settings) (*engine, error) {
	e, err := newEngine(s)
	if err != nil {
		return nil, err
	}
	e.startLoop()
	return e, nil
}

// newEngine locks the results folder, opens the log and recovers the runs, in
// this order, without dispatching. If the recovery fails it closes the log with
// service.failed before it gives the lock back.
func newEngine(s *settings) (*engine, error) {
	if err := s.dirs(); err != nil {
		return nil, err
	}
	lock, err := lockFile(filepath.Join(s.folder("results"), ".nightagent.lock"))
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, fmt.Errorf("results directory is already owned by another NightAgent process: %w", err)
	}
	if err != nil {
		return nil, err
	}
	e := &engine{s: s, pending: s, model: newReportModel, lock: lock, workers: map[job]context.CancelFunc{}, folderWaits: map[job]bool{}, reports: map[job]bool{}, sourceStates: map[string]sourceState{}, wake: make(chan struct{}, 1), done: make(chan struct{}), stop: make(chan struct{}), mode: "run-now", opened: time.Now(), mcp: newMCPServer(), hooks: newHookRunner()}
	if err = e.reopenSources(s); err != nil {
		lock.Close()
		return nil, err
	}
	e.previous = events.open(s)
	e.prepareContext()
	e.sweepPromptFileLeftovers(e.opened, true)
	if err = e.recover(); err != nil {
		events.close(serviceFailed, "NightAgent could not start: "+err.Error(), fields{"phase": "start", "err": err})
		lock.Close()
		return nil, err
	}
	e.bringHistory()
	_ = e.loadQueue()
	e.loadProjects()
	e.queueImportOnce(e.opened)
	e.dropHeldNight()
	e.noteMissedHours(e.previous.At, e.opened)
	return e, nil
}

// startLoop begins to dispatch. The service does it only once its port is open.
func (e *engine) startLoop() {
	e.mu.Lock()
	e.looping = true
	e.mu.Unlock()
	go e.loop()
	cursor := events.feed.cursor()
	e.tasks.Go(func() { e.followHooks(cursor) })
}

// lockFile takes an exclusive advisory lock, held until the file is closed.
func lockFile(path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

func (e *engine) recover() error {
	entries, err := os.ReadDir(e.s.folder("results"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !safeName(entry.Name()) {
			continue
		}
		b, err := os.ReadFile(e.statePath(entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var r run
		if err = json.Unmarshal(b, &r); err != nil {
			return fmt.Errorf("load %s: %w", entry.Name(), err)
		}
		if r.ID != entry.Name() {
			return fmt.Errorf("invalid run ID in %s", entry.Name())
		}
		var steps, reports []string
		publishes := 0
		for _, p := range r.Steps {
			if !safeName(p.Name) { // A step name becomes a path, as in the API.
				return fmt.Errorf("invalid step name %q in %s", p.Name, entry.Name())
			}
			if p.Status == "running" {
				transition(&r, p, change{state: "queued", note: "Recovered after service restart"}, time.Now())
				steps = append(steps, p.Name)
			}
			if p.Report == "generating" {
				p.Report = "queued"
				reports = append(reports, p.Name)
			}
			if p.Publish != nil {
				if _, exists := e.currentSources().byID[p.Source]; !exists && (p.Publish.State == "queued" || p.Publish.State == "publishing" || p.Publish.State == "failed") {
					p.Publish.State = "skipped"
					p.Publish.Next = time.Time{}
					p.Publish.Error = errSourceGone.Error()
					publishes++
				} else if p.Publish.State == "publishing" {
					// The service ended without a stop: how long it was off is not
					// known, so the first failure is dropped. The try counts, so
					// the next failure can end the row. Nothing is ended here: a copy
					// that crashes the service every time is tried at every start.
					p.Publish.State = "queued"
					p.Publish.Next = time.Now()
					p.Publish.First = time.Time{}
					p.Publish.Tries++
					publishes++
				} else if p.Publish.State == "failed" {
					// One more try after a restart, for a password put right in the
					// environment. Tries and First stay, so one more failure ends it again.
					p.Publish.State = "queued"
					p.Publish.Next = time.Now()
					publishes++
				}
			}
			if terminal(p.Status) {
				p.Page = e.answerHasPage(&r, p)
			}
		}
		e.runs = append(e.runs, &r)
		if len(steps)+len(reports)+publishes > 0 { // Writing every old run again would slow down each start.
			if len(steps)+len(reports) > 0 {
				noteRecovered(&r, steps, reports)
			}
			if err = e.persist(&r); err != nil {
				return err
			}
		}
		// An overview from an earlier release lacks the links to Claude's pages and raw output.
		if _, err = os.Stat(e.indexPath(&r)); err == nil {
			e.updateIndex(&r)
		}
	}
	slices.SortFunc(e.runs, func(a, b *run) int { return b.Started.Compare(a.Started) })
	return nil
}

// answerHasPage says whether the answer of a finished step holds a page. An
// answer that cannot be read leaves that link out of the overview, and says so
// with the answer as the file (events.md, section 10).
func (e *engine) answerHasPage(r *run, p *step) bool {
	page, err := resultHasPage(e.s, r.ID, p.Name)
	if err != nil {
		answer := filepath.Join(e.s.folder("results"), r.ID, outputName(p.Name, ".md"))
		events.emit(runOverviewFailed, where{Run: r.ID, Step: p.Name}, fmt.Sprintf("The answer of %s could not be read, so run %s shows no link to its page", stepTitle(p), r.ID), fields{"file": answer, "err": err})
	}
	return page
}

// noteRecovered writes one run.recovered for the work of a run that a stop
// interrupted: the steps that ran and the reports that were being made.
func noteRecovered(r *run, steps, reports []string) {
	recovered := fields{"err": "the service stopped during the run"}
	if len(steps) > 0 {
		recovered["steps"] = steps
	}
	if len(reports) > 0 {
		recovered["reports"] = reports
	}
	events.emit(runRecovered, where{Run: r.ID}, fmt.Sprintf("Run %s was interrupted by a stop, and %d steps and %d reports are queued again", r.ID, len(steps), len(reports)), recovered)
}

func (e *engine) close() { e.shutdown("finished", nil) }
func (e *engine) statePath(id string) string {
	return filepath.Join(e.s.folder("results"), id, ".state", "run.json")
}
func (e *engine) persist(r *run) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err == nil {
		err = atomic(e.statePath(r.ID), b, 0600)
	}
	if err != nil {
		e.fault = err
		events.emit(runStateFailed, where{Run: r.ID}, fmt.Sprintf("The state of run %s could not be saved, so NightAgent starts no more work until it is restarted", r.ID), fields{"file": e.statePath(r.ID), "err": savedError(e.statePath(r.ID), err)})
	}
	return err
}

// savedError names the file that atomic could not write instead of its
// temporary file, so that the same failure has the same text and its records fold.
func savedError(path string, err error) error {
	var link *os.LinkError
	var file *os.PathError
	switch {
	case errors.As(err, &link):
		return fmt.Errorf("save %s: %w", path, link.Err)
	case errors.As(err, &file) && strings.HasPrefix(filepath.Base(file.Path), ".nightagent-"):
		return fmt.Errorf("save %s: %s: %w", path, file.Op, file.Err)
	}
	return err
}

func (e *engine) notify() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}
func (e *engine) loop() {
	defer close(e.done)
	ticks := time.NewTicker(250 * time.Millisecond)
	defer ticks.Stop()
	for {
		select {
		case <-e.stop:
			return
		case <-ticks.C:
		case <-e.wake:
		}
		e.mu.Lock()
		now := time.Now()
		e.dispatch(now)
		// Old step logs and prompt copies go at the start, once an hour and after a save of the settings.
		removing := e.s != e.removedFor || now.Sub(e.removedAt) >= time.Hour
		if removing {
			e.removedFor, e.removedAt = e.s, now
		}
		sweeping := e.sweepDue(now)
		e.mu.Unlock()
		if sweeping { // beside the loop, which a slow folder must not stop
			e.tasks.Go(func() {
				defer e.sweepEnded()
				e.sweepProjects(now)
			})
		}
		if removing {
			e.removeStepLogs(now)
			e.removeOldPrompts(now)
			e.queueSweep()
			e.sweepPromptFileLeftovers(now, false)
		}
	}
}

// sweepPromptFileLeftovers removes only transaction names owned by prompt
// files, and gives a folder set aside for removal back to a prompt that still
// waits (settleFilesAside). At startup none can be active; hourly, a new one
// gets an hour.
func (e *engine) sweepPromptFileLeftovers(now time.Time, startup bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	inbox := ""
	if src, ok := e.sourceNamed(defaultSourceID); ok {
		inbox, _ = folderInbox(src.Config(), e.s)
	}
	archive := e.s.folder("archive")
	for _, root := range []string{inbox, archive} {
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			allowed := root == inbox && (strings.HasPrefix(name, filesRemovingPrefix) || strings.HasPrefix(name, filesRemovedPrefix) || strings.HasPrefix(name, ".nightagent-upload-")) ||
				root == archive && strings.HasPrefix(name, ".files-staging-")
			if !allowed {
				continue
			}
			info, infoErr := entry.Info()
			if infoErr != nil || !startup && !info.ModTime().Before(now.Add(-time.Hour)) {
				continue
			}
			path := filepath.Join(root, name)
			if root == inbox && info.IsDir() && settleFilesAside(inbox, path) {
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				_ = os.Remove(path)
			} else {
				_ = os.RemoveAll(path)
			}
		}
	}
}
