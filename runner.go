package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

var snapshotPattern = regexp.MustCompile(`^(0)()(.*)$`)

// A program says why it failed at the end of its error output.
const (
	diagnosticLines    = 10
	diagnosticLineSize = 16384
)

// Frames of a stack trace would push out the message above them.
var stackFrame = regexp.MustCompile(`^\s+at `)

type outcome struct {
	answer, session string
	reason          string // the harness's own explanation of its failure
	diagnostics     string // that explanation and the end of the error output
	final           bool   // trying again cannot help
	started         bool   // the program ran
	git             string // the Git command that failed, such as worktree
	code            int
	err             error
}

func execute(ctx context.Context, args []string, dir string, env []string, write func(string), saveSession func(string)) outcome {
	result := outcome{code: -1}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		result.err = err
		return result
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stdout.Close()
		result.err = err
		return result
	}
	if err = cmd.Start(); err != nil {
		stdout.Close()
		stderr.Close()
		result.err = err
		return result
	}
	result.started = true
	var mu sync.Mutex
	var scans sync.WaitGroup
	var errorLines []string
	output := harnessOutput{}
	read := func(pipe io.Reader, isError bool) {
		defer scans.Done()
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 65536), 32*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			mu.Lock()
			if isError {
				write("[stderr] " + line)
				errorLines = appendDiagnostic(errorLines, line)
			} else {
				write(line)
				output.add(line)
				if output.session != result.session {
					result.session = output.session
					saveSession(output.session)
				}
			}
			mu.Unlock()
		}
		if err := scanner.Err(); err != nil {
			mu.Lock()
			result.err = err
			mu.Unlock()
			cmd.Cancel()
		}
	}
	scans.Add(2)
	go read(stdout, false)
	go read(stderr, true)
	// A child retaining a pipe must not prevent cancellation from completing.
	reading := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			stdout.Close()
			stderr.Close()
		case <-reading:
		}
	}()
	scans.Wait()
	close(reading)
	exit := cmd.Wait()
	result.code = cmd.ProcessState.ExitCode()
	result.diagnostics = strings.Join(appendDiagnostic(errorLines, output.explanation(ctx.Err() != nil)), "\n")
	answer, problem := output.finish()
	result.answer = answer
	result.reason = output.reason()
	result.final = output.final
	switch {
	case ctx.Err() != nil:
		result.err = ctx.Err()
	case result.err != nil:
		// The output could not be read, which also stopped the process.
	case output.failure == "" && exit != nil:
		result.err = exit
	default:
		result.err = problem
	}
	return result
}

// The last lines of a failed attempt that a record keeps.
const (
	lastLineCount = 8
	lastLineSize  = 300
)

// lastLines are the end of the diagnostics of an attempt for a record: secrets
// hidden in each whole line first, then cut to 8 lines of 300 characters,
// without the frames of a stack trace.
func lastLines(diagnostics string, s *scrubber) []string {
	var kept []string
	for _, line := range strings.Split(diagnostics, "\n") {
		line = s.line(line)
		if strings.TrimSpace(line) != "" && !stackFrame.MatchString(line) {
			kept = append(kept, cutText(line, lastLineSize))
		}
	}
	return kept[max(0, len(kept)-lastLineCount):]
}

// appendDiagnostic returns the last lines including this one.
func appendDiagnostic(lines []string, line string) []string {
	if strings.TrimSpace(line) == "" || stackFrame.MatchString(line) {
		return lines
	}
	kept := slices.Clone(lines[max(0, len(lines)-diagnosticLines+1):])
	return append(kept, strings.Clone(line[:min(len(line), diagnosticLineSize)]))
}

func isBudget(s *settings, o outcome) bool {
	if o.err == nil || o.final {
		return false
	}
	if slices.Contains(s.values["budget"]["exit_codes"].([]int), o.code) {
		return true
	}
	// What NightAgent itself reports, such as a Git error, is never a limit. A
	// harness that gives its reason is believed over older lines of its log.
	text := o.reason
	if text == "" {
		text = o.diagnostics
	}
	return matchesAny(text, s.list("budget", "patterns"))
}

// isLostSession also applies the built-in pattern, because a configuration from
// an earlier release holds one that knows only Claude Code's message.
func isLostSession(s *settings, o outcome) bool {
	builtIn := defaults()["budget"]["lost_session_pattern"].(string)
	return o.err != nil && matchesAny(o.diagnostics, []string{s.str("budget", "lost_session_pattern"), builtIn})
}

func matchesAny(text string, patterns []string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		return regexp.MustCompile(pattern).MatchString(text)
	})
}
func retryDelay(base time.Duration, failures int) time.Duration {
	return base * time.Duration(1<<min(max(failures-1, 0), 6))
}

func (e *engine) launch(r *run, p *step, now time.Time) {
	j := job{r.ID, p.Name}
	ctx, cancel := context.WithCancel(context.Background())
	e.workers[j] = cancel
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
	session := p.Session
	baseline := p.StartCommit
	p.Attempts++
	if p.Started.IsZero() {
		p.Started = now
	}
	p.Next = time.Time{}
	transition(r, p, change{state: "running", note: note}, now)
	if e.persist(r) != nil {
		delete(e.workers, j)
		cancel()
		return
	}
	s := e.s
	options := p.Options
	chain := p.Chain
	expected := p.Digest
	e.tasks.Add(1)
	go func() {
		defer e.tasks.Done()
		defer cancel()
		state := filepath.Join(s.folder("results"), j.run, ".state")
		f, err := os.OpenFile(filepath.Join(state, j.step+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			e.complete(j, s, outcome{err: err}, "", "", "")
			return
		}
		defer f.Close()
		write := func(line string) { fmt.Fprintln(f, line) }
		save := func(id string) {
			e.mu.Lock()
			defer e.mu.Unlock()
			r := e.getRun(j.run)
			p := r.getStep(j.step)
			p.Session = id
			if e.persist(r) != nil {
				cancel()
			}
		}
		raw, err := os.ReadFile(filepath.Join(s.folder("archive"), j.run, j.step))
		if err == nil && expected != "" && digest(raw) != expected {
			err = errors.New("the archived prompt changed after this run was created")
		}
		if err != nil {
			e.complete(j, s, outcome{err: err}, "", "", "")
			return
		}
		input := parsePrompt(snapshotPattern, "0"+j.step, raw)
		input.Name = j.step
		input.Options = options
		timeout := s.duration("harness", "timeout")
		if options.Timeout != "" {
			timeout, _ = time.ParseDuration(options.Timeout)
		}
		attempt, stop := context.WithTimeout(ctx, timeout)
		defer stop()
		workdir, branch, repo, err := prepareWorktree(attempt, s, j.run, chain, options)
		if err != nil {
			write(err.Error())
			e.complete(j, s, outcome{err: err, git: failedGit(err)}, branch, "", "")
			return
		}
		env := os.Environ()
		if repo != "" && s.flag("chains", "never_push") {
			num := 0
			for _, entry := range env {
				if strings.HasPrefix(entry, "GIT_CONFIG_COUNT=") {
					fmt.Sscanf(entry, "GIT_CONFIG_COUNT=%d", &num)
				}
			}
			env = append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", num+1), fmt.Sprintf("GIT_CONFIG_KEY_%d=core.hooksPath", num), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", num, filepath.Join(s.folder("worktrees"), ".no-push")))
		}
		before := baseline
		if repo != "" && before == "" {
			before, _ = git(attempt, s, workdir, "rev-parse", "HEAD")
			if before != "" {
				e.mu.Lock()
				current := e.getRun(j.run)
				current.getStep(j.step).StartCommit = before
				err = e.persist(current)
				e.mu.Unlock()
				if err != nil {
					e.complete(j, s, outcome{err: err}, branch, "", "")
					return
				}
			}
		}
		write(fmt.Sprintf("[NightAgent] attempt at %s (resuming: %t)", now.Format(time.RFC3339), session != ""))
		args, err := commandArgs(s, input, session)
		var o outcome
		if err != nil {
			o.err = err
		} else {
			o = execute(attempt, args, workdir, env, write, save)
		}
		if session != "" && isLostSession(s, o) {
			write("[NightAgent] Previous session is unavailable. Starting fresh.")
			save("")
			args, err = commandArgs(s, input, "")
			if err != nil {
				o = outcome{err: err}
			} else {
				o = execute(attempt, args, workdir, env, write, save)
			}
		}
		if o.err != nil {
			write("[NightAgent] " + o.err.Error())
		}
		commits, diff := "", ""
		if repo != "" && before != "" {
			bounded, done := context.WithTimeout(context.Background(), 5*time.Second)
			defer done()
			commits, _ = git(bounded, s, workdir, "log", "--format=%h %s", before+"..HEAD")
			diff, _ = git(bounded, s, workdir, "diff", "--numstat", before)
			if diff != "" {
				patch, patchErr := git(bounded, s, workdir, "diff", "--no-ext-diff", "--no-color", before)
				if patchErr == nil && patch != "" {
					path := filepath.Join(s.folder("results"), j.run, outputName(j.step, ".diff"))
					if patchErr = atomic(path, []byte(patch+"\n"), 0640); patchErr != nil {
						write("[NightAgent] Could not save Git diff: " + patchErr.Error())
					}
				}
			}
		}
		e.complete(j, s, o, branch, commits, diff)
	}()
}

func (e *engine) complete(j job, s *settings, o outcome, branch, commits, diff string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.workers, j)
	r := e.getRun(j.run)
	p := r.getStep(j.step)
	now := time.Now()
	if branch != "" {
		p.Branch = branch
	}
	if commits != "" {
		p.Commits = strings.TrimSpace(commits)
	}
	if diff != "" {
		p.Diff = diff
	}
	if p.Status == "canceled" {
		e.queueReport(p)
	} else if errors.Is(o.err, context.Canceled) {
		transition(r, p, change{state: "queued", note: "Interrupted by service shutdown"}, now)
	} else if isBudget(s, o) {
		p.Waits++
		p.Next = now.Add(time.Duration(s.decimal("budget", "retry_minutes") * float64(time.Minute)))
		transition(r, p, change{state: "waiting_for_budget", note: "Provider limit reached"}, now)
	} else if o.err != nil {
		p.Failures++
		maxRetries := s.integer("budget", "max_retries")
		if p.Options.MaxRetries != nil {
			maxRetries = *p.Options.MaxRetries
		}
		if p.Failures <= maxRetries && !o.final {
			p.Next = now.Add(retryDelay(s.duration("budget", "backoff"), p.Failures))
			transition(r, p, change{state: "retrying", note: o.err.Error()}, now)
		} else {
			transition(r, p, change{state: "failed", note: o.err.Error()}, now)
			e.queueReport(p)
		}
	} else {
		transition(r, p, change{state: "done"}, now)
		e.queueReport(p)
	}
	if terminal(p.Status) && o.answer != "" {
		path := filepath.Join(s.folder("results"), j.run, outputName(j.step, ".md"))
		if err := atomic(path, []byte(o.answer), 0640); err != nil {
			transition(r, p, change{state: "failed", note: "Write raw result: " + err.Error()}, now)
			e.queueReport(p)
		} else {
			p.Page = htmlPage(o.answer) != ""
		}
	}
	e.persist(r)
	e.updateIndex(r)
	e.notify()
}

// gitError is a Git command that failed, named by its first word.
type gitError struct {
	command string
	err     error
}

func (e *gitError) Error() string { return e.err.Error() }
func (e *gitError) Unwrap() error { return e.err }

// failedGit names the Git command behind an error, or is empty.
func failedGit(err error) string {
	var failure *gitError
	if errors.As(err, &failure) {
		return failure.command
	}
	return ""
}

func git(ctx context.Context, s *settings, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, s.str("chains", "git_command"), append([]string{"-C", dir}, args...)...)
	b, err := command.CombinedOutput()
	if err != nil {
		return "", &gitError{args[0], fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(b)))}
	}
	return strings.TrimSpace(string(b)), nil
}

type worktreeInfo struct{ Repo, Path, Branch string }

func prepareWorktree(ctx context.Context, s *settings, id, chain string, o overrides) (string, string, string, error) {
	repo := o.Repo
	if repo == "" {
		repo = s.str("chains", "repo")
	}
	if repo == "" {
		dir := o.Workdir
		if dir == "" {
			dir = s.str("harness", "workdir")
		}
		return s.path(dir), "", "", nil
	}
	repo = s.path(repo)
	if !safeName(chain) {
		return "", "", "", fmt.Errorf("chain is not a safe worktree name")
	}
	root := filepath.Join(s.folder("worktrees"), id)
	if err := os.MkdirAll(root, 0750); err != nil {
		return "", "", "", err
	}
	dir := filepath.Join(root, chain)
	branch := strings.NewReplacer("{date}", id, "{run_id}", id, "{chain}", chain).Replace(s.str("chains", "branch_pattern"))
	if s.flag("chains", "never_push") {
		hooks := filepath.Join(s.folder("worktrees"), ".no-push")
		if err := os.MkdirAll(hooks, 0750); err != nil {
			return "", "", "", err
		}
		if err := atomic(filepath.Join(hooks, "pre-push"), []byte("#!/bin/sh\necho 'NightAgent: pushes disabled' >&2\nexit 1\n"), 0750); err != nil {
			return "", "", "", err
		}
	}
	metadata := filepath.Join(root, "."+chain+".json")
	b, _ := json.Marshal(worktreeInfo{repo, dir, branch})
	if existing, err := os.ReadFile(metadata); err == nil && string(existing) != string(b) {
		return "", "", "", errors.New("worktree configuration changed for this chain")
	}
	if err := atomic(metadata, b, 0600); err != nil {
		return "", "", "", err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if _, err = git(ctx, s, repo, "worktree", "add", "-b", branch, dir, s.str("chains", "base_branch")); err != nil {
			return "", branch, repo, err
		}
	} else if err != nil {
		return "", branch, repo, err
	}
	workdir := dir
	if o.Workdir != "" {
		if filepath.IsAbs(o.Workdir) {
			return "", branch, repo, errors.New("repo workdir must be relative to the worktree")
		}
		workdir = filepath.Join(dir, o.Workdir)
		rel, err := filepath.Rel(dir, workdir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
			return "", branch, repo, errors.New("workdir escapes worktree")
		}
	}
	return workdir, branch, repo, nil
}

func (e *engine) cleanup(now time.Time) {
	days := e.s.integer("chains", "cleanup_days")
	if days == 0 {
		return
	}
	for _, r := range e.runs {
		if r.Finished.IsZero() || r.Finished.After(now.AddDate(0, 0, -days)) {
			continue
		}
		root := filepath.Join(e.s.folder("worktrees"), r.ID)
		files, _ := filepath.Glob(filepath.Join(root, ".*.json"))
		for _, file := range files {
			b, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			var info worktreeInfo
			if json.Unmarshal(b, &info) != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, err = git(ctx, e.s, info.Repo, "worktree", "remove", info.Path)
			cancel()
			if err == nil {
				os.Remove(file)
			}
		}
		os.Remove(root)
	}
}
