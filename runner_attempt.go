package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
)

var snapshotPattern = regexp.MustCompile(`^(0)()(.*)$`)

// errStateNotSaved stops an attempt whose session could not be saved in run.json.
var errStateNotSaved = errors.New("the state of the run could not be saved")

func (e *engine) launch(r *run, p *step, now time.Time) {
	j := job{r.ID, p.Name}
	ctx, stop := context.WithCancelCause(context.Background())
	cancel := func() { stop(nil) }
	e.workers[j] = cancel
	before := *p
	before.Events = slices.Clone(p.Events)
	name, note := harnessName(e.s), ""
	if p.Session != "" && p.Harness != "" && p.Harness != name {
		note = fmt.Sprintf("Harness changed from %s to %s, so a new session starts", p.Harness, name)
		p.Session = ""
	}
	if p.Session != "" && e.projectMoved(p) {
		note = projectMovedNote
		p.Session = ""
	}
	if p.Session != "" && !canResume(e.s) {
		note = "This harness command cannot resume a session, so the prompt starts over"
		p.Session = ""
	}
	p.Harness = name
	if p.Output != nil && p.Output.State == "removed" { // a rerun stores its output again
		p.Output = nil
	}
	if p.Session == "" {
		p.Told = nil // it belongs to the session
	}
	session := p.Session
	p.Attempts++
	if before.Attempts == 0 {
		p.FailedParents = savedParents(r.ID, e.failedParents(stepParents(r, p)))
	}
	if p.Started.IsZero() {
		p.Started = now
	}
	p.Next = time.Time{}
	defaults := e.pinnedDefaults(p)
	model := p.Options.withDefaults(defaults).Model
	save := func() error { return e.persist(r) }
	if !transition(r, p, change{event: stepStarted, state: "running", note: note, message: startedMessage(p, name, session, note), fields: startedFields(e.s, p, model, name, session, note), save: save}, now) {
		*p = before // as on disk: no attempt began
		delete(e.workers, j)
		cancel()
		return
	}
	var parents []stepRef
	lanes := map[string]string{}
	for _, step := range r.Steps {
		lanes[step.Name] = step.Chain
	}
	for i, step := range r.Steps {
		if step != p {
			continue
		}
		for _, parent := range runParents(r)[i] {
			parents = append(parents, stepRef{r.ID, r.Steps[parent].Name})
		}
		break
	}
	for _, ref := range p.AfterSteps {
		parents = append(parents, ref)
		if earlier := e.getRun(ref.Run); earlier != nil && earlier.getStep(ref.Step) != nil {
			lanes[ref.Step] = earlier.getStep(ref.Step).Chain
		}
	}
	in := attemptInput{session: session, branch: stepBranch(e.s, r, p), digest: p.Digest, source: p.Source, options: p.Options, defaults: defaults, files: p.Files, parents: parents, failed: e.failedParents(parents), lanes: lanes, at: now, cancel: stop, told: p.toldOutputDir(e.s), choice: p.ProjectChoice}
	s := e.s
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		defer cancel()
		o, end := e.attempt(ctx, j, s, in)
		end.unsaved = errors.Is(context.Cause(ctx), errStateNotSaved)
		e.complete(j, s, o, end)
	}()
}

// attemptInput is what an attempt takes from its step under the lock.
type attemptInput struct {
	session, branch, digest, source string
	options                         overrides // of the prompt, without the defaults
	// defaults are those of the project: as the list had them at the launch, and
	// then as attemptWorkdir found them, which sets project too.
	defaults projectDefaults
	project  project
	files    *filesManifest
	parents  []stepRef // the steps it waits for, in its run and in earlier ones
	lanes    map[string]string
	at       time.Time
	cancel   context.CancelCauseFunc
	// failed are those of parents that failed (parent_note.go).
	failed []parentEnd
	// told is the output folder that the saved session was told, or nil.
	told *toldOutput
	// choice is the project chosen beside the text, or nil.
	choice *projectChoice
}

var makeJoinNote = joinNote

// attempt runs the harness once for a step, outside the lock, with the output
// in the step log, and closes that log before the attempt ends.
func (e *engine) attempt(ctx context.Context, j job, s *settings, in attemptInput) (o outcome, end attemptEnd) {
	end.defaults = in.defaults
	steps, err := openStepLog(filepath.Join(s.folder("results"), j.run, ".state", j.step+".log"), int64(s.integer("logs", "step_max_mb"))<<20, where{Run: j.run, Step: j.step})
	if err != nil {
		return outcome{err: err}, end
	}
	steps.source = in.source
	defer func() {
		steps.close()
		end.cut, end.limitMB = steps.cut, s.integer("logs", "step_max_mb")
	}()
	input, err := archivedPrompt(s, j, in)
	if err != nil {
		return outcome{err: err}, end
	}
	if input.Issue != "" { // it may name a project that cannot be read
		return outcome{err: errors.New("the prompt was not started, because its archived text cannot be used: " + input.Issue), final: true}, end
	}
	input.WorkFolder, err = e.attemptWorkdir(ctx, s, j, &in, input.Options)
	end.defaults = in.defaults
	if err != nil {
		return outcome{err: err, final: ctx.Err() == nil}, end
	}
	input.Options = input.Options.withDefaults(in.defaults)
	defer e.projectRan(input.Options)
	if input.FilesPath, err = availablePromptFiles(s, j, in.files); err != nil {
		return outcome{err: err}, end
	}
	if input.FilesPath != "" {
		defer func() { _ = removeAttemptFiles(input.FilesPath) }()
	}
	input.ContextPath = availableContext(s)
	var notGiven *projectProblem
	if input.Project, notGiven, err = toldProject(ctx, s, in.project); err != nil {
		return outcome{err: err}, end
	}
	// A session that goes on waits for a folder that does not answer. No retry
	// otherwise: a person has to look at a refused folder first. The step keeps
	// its session and its folder then. An attempt that was canceled meanwhile
	// ends as any canceled one.
	place := attemptOutputPlace(s, input, in.session, in.told)
	err = checkedOutputDir(ctx, s, place)
	var silent *outputSilent
	if place.resumed && errors.As(err, &silent) {
		err = e.waitForFolder(ctx, s, j, in, place)
	}
	if err != nil {
		return outcome{err: err, final: ctx.Err() == nil}, end
	}
	if in.session == "" {
		if input.Preamble, err = newSessionPreamble(s, j, input, in); err != nil {
			return outcome{err: err}, end
		}
		if err := e.recordOutputDir(s, j, input, in); err != nil {
			return outcome{err: err}, end
		}
	}
	timeout := s.duration("harness", "timeout")
	if input.Options.Timeout != "" {
		timeout, _ = time.ParseDuration(input.Options.Timeout)
	}
	ctx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	steps.write(fmt.Sprintf("[NightAgent] attempt at %s (resuming: %t)", in.at.Format(time.RFC3339), in.session != ""))
	noteContextNotGiven(j, in.project.ID, notGiven, steps.write)
	o = e.runHarness(ctx, s, j, input, in, steps.write)
	if o.err != nil {
		steps.write("[NightAgent] " + o.err.Error())
	}
	return o, end
}

// availablePromptFiles gives the harness its own copy of the files of a step
// whose run copied them, never the archived folder: a harness may edit the
// folders it is given. The copy is made again before each attempt, at the same
// path so that a resumed session finds it, and must match the recorded
// manifest byte for byte; otherwise the attempt fails before the harness
// starts. The attempt removes it when it ends.
func availablePromptFiles(s *settings, j job, manifest *filesManifest) (string, error) {
	if manifest == nil {
		return "", nil
	}
	work, err := filepath.Abs(filepath.Join(s.folder("results"), j.run, ".state", "files", j.step))
	if err == nil {
		err = removeAttemptFiles(work)
	}
	if err == nil {
		err = os.MkdirAll(filepath.Dir(work), 0750)
	}
	var archived string
	if err == nil {
		archived, err = archivedFilesDir(s, j.run, j.step)
	}
	var copied *filesManifest
	if err == nil {
		// The copy can hold no more than the manifest says, whatever the limits are now.
		copied, err = filesWalk(archived, work, filesLimits{MaxCount: manifest.Count, MaxBytes: manifest.Bytes})
	}
	if err == nil && !sameFilesManifest(copied, manifest) {
		err = errors.Join(errors.New("the files do not match their manifest"), removeAttemptFiles(work))
	}
	if err != nil {
		return "", fmt.Errorf("the archived files of this step cannot be used: %w", err)
	}
	return work, nil
}

// removeAttemptFiles removes the copy an attempt had, also when the harness
// made folders in it read-only. Links are removed, never followed.
func removeAttemptFiles(path string) error {
	if os.RemoveAll(path) == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(name, 0750)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// joinPreamble is the join note of a new session of a join, and "" for any
// other step. A resumed session already has it.
func joinPreamble(s *settings, j job, in attemptInput) (string, error) {
	if len(in.parents) < 2 {
		return "", nil
	}
	return makeJoinNote(s, in.parents, in.lanes)
}

// stepWorkdir is the folder the harness works in without a project: the workdir
// of the prompt, or harness.workdir. A relative path starts at the folder of the
// configuration file.
func stepWorkdir(s *settings, o overrides) string {
	if o.Workdir != "" {
		return s.path(o.Workdir)
	}
	return s.path(s.str("harness", "workdir"))
}

// archivedPrompt reads the prompt of the step from the archive of its run.
func archivedPrompt(s *settings, j job, in attemptInput) (prompt, error) {
	raw, _, err := historyCopy(s, j.run, j.step, 0)
	if err == nil && in.digest != "" && digest(raw) != in.digest {
		err = errors.New("the archived prompt changed after this run was created")
	}
	if err != nil {
		return prompt{}, err
	}
	input := parsePrompt(snapshotPattern, "0"+j.step, raw)
	input.Name = j.step
	archived := input.Options // run.json does not hold these two keys
	input.Options = in.options
	input.Options.OutputDir, input.Options.Project = archived.OutputDir, archived.Project
	input.Branch, input.InRun = in.branch, true
	return input.withProject(in.choice), nil
}

// runHarness runs the harness, and once more with a new session when the saved
// one is gone.
func (e *engine) runHarness(ctx context.Context, s *settings, j job, input prompt, in attemptInput, write func(string)) outcome {
	save := func(id string) {
		e.mu.Lock()
		defer e.mu.Unlock()
		r := e.getRun(j.run)
		r.getStep(j.step).Session = id
		if e.persist(r) != nil {
			in.cancel(errStateNotSaved)
		}
	}
	run := func(session string) outcome {
		args, err := commandArgs(s, withOutputDir(s, input), session)
		if err != nil {
			return outcome{err: err}
		}
		return execute(ctx, args, input.WorkFolder, harnessEnv(s, j, input), write, save)
	}
	o := run(in.session)
	if in.session != "" && isLostSession(s, o) {
		write("[NightAgent] Previous session is unavailable. Starting fresh.")
		events.emit(stepSessionLost, where{Run: j.run, Step: j.step}, outputName(j.step, "")+" lost its saved session and starts over", withSource(fields{"harness": harnessName(s), "err": attemptError(o)}, in.source))
		save("")
		in.session, in.told = "", nil
		// The lost session can have taken hours, so the project is looked up again.
		var err error
		if input.WorkFolder, err = e.attemptWorkdir(ctx, s, j, &in, input.Options); err != nil {
			return outcome{err: err, final: ctx.Err() == nil}
		}
		// The options stay those that the attempt began with.
		var notGiven *projectProblem
		if input.Project, notGiven, err = toldProject(ctx, s, in.project); err != nil {
			return outcome{err: err}
		}
		noteContextNotGiven(j, in.project.ID, notGiven, write)
		if err = checkedOutputDir(ctx, s, attemptOutputPlace(s, input, "", nil)); err != nil {
			return outcome{err: err, final: ctx.Err() == nil}
		}
		// The fresh session of a join must be given its parents' answers too.
		if input.Preamble, err = newSessionPreamble(s, j, input, in); err != nil {
			return outcome{err: err}
		}
		if err := e.recordOutputDir(s, j, input, in); err != nil {
			return outcome{err: err}
		}
		o = run("")
	}
	return o
}
