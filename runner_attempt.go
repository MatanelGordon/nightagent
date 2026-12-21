package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var snapshotPattern = regexp.MustCompile(`^(0)()(.*)$`)

// errStateNotSaved stops an attempt whose session or start commit could not be
// saved in run.json.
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
	if p.Session != "" && !canResume(e.s) {
		note = "This harness command cannot resume a session, so the prompt starts over"
		p.Session = ""
	}
	p.Harness = name
	if p.Output != nil && p.Output.State == "removed" { // a rerun stores its output again
		p.Output = nil
	}
	session := p.Session
	baseline := p.StartCommit
	p.Attempts++
	if p.Started.IsZero() {
		p.Started = now
	}
	p.Next = time.Time{}
	save := func() error { return e.persist(r) }
	if !transition(r, p, change{event: stepStarted, state: "running", note: note, message: startedMessage(p, name, session, note), fields: startedFields(e.s, p, name, session, note), save: save}, now) {
		*p = before // as on disk: no attempt began
		delete(e.workers, j)
		cancel()
		return
	}
	in := attemptInput{session: session, baseline: baseline, chain: p.Chain, digest: p.Digest, options: p.Options, at: now, cancel: stop}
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
	session, baseline, chain, digest string
	options                          overrides
	at                               time.Time
	cancel                           context.CancelCauseFunc
}

// attempt runs the harness once for a step, outside the lock, with the output
// in the step log, and closes that log before the attempt ends.
func (e *engine) attempt(ctx context.Context, j job, s *settings, in attemptInput) (o outcome, end attemptEnd) {
	steps, err := openStepLog(filepath.Join(s.folder("results"), j.run, ".state", j.step+".log"), int64(s.integer("logs", "step_max_mb"))<<20, where{Run: j.run, Step: j.step})
	if err != nil {
		return outcome{err: err}, end
	}
	defer func() {
		steps.close()
		end.cut, end.limitMB = steps.cut, s.integer("logs", "step_max_mb")
	}()
	input, err := archivedPrompt(s, j, in)
	if err != nil {
		return outcome{err: err}, end
	}
	timeout := s.duration("harness", "timeout")
	if in.options.Timeout != "" {
		timeout, _ = time.ParseDuration(in.options.Timeout)
	}
	ctx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	workdir, branch, repo, err := prepareWorktree(ctx, s, j.run, in.chain, in.options)
	end.branch = branch
	if err != nil {
		steps.write(err.Error())
		return outcome{err: err, git: failedGit(err)}, end
	}
	before, err := e.startCommit(ctx, s, j, workdir, repo, in)
	if err != nil {
		return outcome{err: err}, end
	}
	steps.write(fmt.Sprintf("[NightAgent] attempt at %s (resuming: %t)", in.at.Format(time.RFC3339), in.session != ""))
	o = e.runHarness(ctx, s, j, input, in, append(harnessEnv(s, repo), stepEnv(s, j)...), workdir, steps.write)
	if o.err != nil {
		steps.write("[NightAgent] " + o.err.Error())
	}
	if end.repo = repo != "" && before != ""; end.repo {
		end.commits, end.diff = changes(s, j, workdir, before, steps.write)
	}
	return o, end
}

// archivedPrompt reads the prompt of the step from the archive of its run.
func archivedPrompt(s *settings, j job, in attemptInput) (prompt, error) {
	raw, err := os.ReadFile(filepath.Join(s.folder("archive"), j.run, j.step))
	if err == nil && in.digest != "" && digest(raw) != in.digest {
		err = errors.New("the archived prompt changed after this run was created")
	}
	if err != nil {
		return prompt{}, err
	}
	input := parsePrompt(snapshotPattern, "0"+j.step, raw)
	input.Name = j.step
	input.Options = in.options
	return input, nil
}

// harnessEnv is the environment of the harness. In a repository whose pushes
// are off, Git gets a hook that refuses them.
func harnessEnv(s *settings, repo string) []string {
	env := os.Environ()
	if repo == "" || !s.flag("chains", "never_push") {
		return env
	}
	num := 0
	for _, entry := range env {
		if strings.HasPrefix(entry, "GIT_CONFIG_COUNT=") {
			fmt.Sscanf(entry, "GIT_CONFIG_COUNT=%d", &num)
		}
	}
	return append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", num+1), fmt.Sprintf("GIT_CONFIG_KEY_%d=core.hooksPath", num), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", num, filepath.Join(s.folder("worktrees"), ".no-push")))
}

// startCommit is the commit a step began from. The first attempt in a
// repository reads it and saves it with the step. A start commit that cannot
// be saved stops the attempt, as a session does that cannot be saved: persist
// wrote run.state_failed, and the step stays running until a restart.
func (e *engine) startCommit(ctx context.Context, s *settings, j job, workdir, repo string, in attemptInput) (string, error) {
	if repo == "" || in.baseline != "" {
		return in.baseline, nil
	}
	before, err := git(ctx, s, workdir, "rev-parse", "HEAD")
	if err != nil {
		noteDiffFailed(j, err)
		return "", nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	current := e.getRun(j.run)
	current.getStep(j.step).StartCommit = before
	if err := e.persist(current); err != nil {
		in.cancel(errStateNotSaved)
		return "", err
	}
	return before, nil
}

// runHarness runs the harness, and once more with a new session when the saved
// one is gone.
func (e *engine) runHarness(ctx context.Context, s *settings, j job, input prompt, in attemptInput, env []string, workdir string, write func(string)) outcome {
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
		args, err := commandArgs(s, input, session)
		if err != nil {
			return outcome{err: err}
		}
		return execute(ctx, args, workdir, env, write, save)
	}
	o := run(in.session)
	if in.session != "" && isLostSession(s, o) {
		write("[NightAgent] Previous session is unavailable. Starting fresh.")
		events.emit(stepSessionLost, where{Run: j.run, Step: j.step}, outputName(j.step, "")+" lost its saved session and starts over", fields{"harness": harnessName(s), "err": attemptError(o)})
		save("")
		o = run("")
	}
	return o
}

// changes reads the commits and the changed files of a step, and saves its patch.
func changes(s *settings, j job, workdir, before string, write func(string)) (commits, diff string) {
	bounded, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	commits, err := git(bounded, s, workdir, "log", "--format=%h %s", before+"..HEAD")
	if err != nil {
		noteDiffFailed(j, err)
	}
	if diff, err = git(bounded, s, workdir, "diff", "--numstat", before); err != nil || diff == "" {
		if err != nil {
			noteDiffFailed(j, err)
		}
		return commits, diff
	}
	patch, err := git(bounded, s, workdir, "diff", "--no-ext-diff", "--no-color", before)
	if err != nil {
		noteDiffFailed(j, err)
		return commits, diff
	}
	path := filepath.Join(s.folder("results"), j.run, outputName(j.step, ".diff"))
	if err = atomic(path, []byte(patch+"\n"), 0640); err != nil {
		write("[NightAgent] Could not save Git diff: " + err.Error())
		noteDiffFailed(j, savedError(path, err))
	}
	return commits, diff
}

// noteDiffFailed writes that the commits or the diff of a step could not be
// read, by the Git command, or saved.
func noteDiffFailed(j job, err error) {
	command := failedGit(err)
	if command == "" {
		command = "save"
	}
	events.emit(stepDiffFailed, where{Run: j.run, Step: j.step}, fmt.Sprintf("The commits or the diff of %s could not be read or saved; its answer is not affected", outputName(j.step, "")), fields{"command": command, "err": err})
}
