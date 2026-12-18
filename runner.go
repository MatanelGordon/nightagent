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

type outcome struct {
	answer, diagnostics, session string
	code                         int
	err                          error
}
type streamRecord struct {
	Type    string `json:"type"`
	Session string `json:"session_id"`
	Result  string `json:"result"`
	Subtype string `json:"subtype"`
	Error   bool   `json:"is_error"`
	Message struct {
		Content []struct {
			Type string
			Text string
		}
	} `json:"message"`
}

func commandArgs(s *settings, p prompt, session string) ([]string, error) {
	read := func(key string) (string, error) {
		b, err := os.ReadFile(s.path(s.str("claude", key)))
		return strings.TrimSpace(string(b)), err
	}
	args := s.list("claude", "command")
	note := ""
	if strings.Contains(strings.Join(args, " "), "{night_note}") {
		var err error
		note, err = read("night_note")
		if err != nil {
			return nil, err
		}
	}
	body := p.Body
	if session != "" {
		var err error
		body, err = read("continue_prompt")
		if err != nil {
			return nil, err
		}
	}
	model := p.Options.Model
	if model == "" {
		model = s.str("claude", "model")
	}
	return fillCommand(s, body, note, model, p.Options.ExtraArgs, session), nil
}

// fillCommand expands claude.command with claude.extra_args, an optional
// model, step arguments and, for a saved session, claude.resume_args, then
// substitutes the {prompt}, {night_note} and {session_id} placeholders.
func fillCommand(s *settings, body, note, model string, extra []string, session string) []string {
	replace := strings.NewReplacer("{prompt}", body, "{night_note}", note, "{session_id}", session)
	args := slices.Clone(s.list("claude", "command"))
	args = append(args, s.list("claude", "extra_args")...)
	if model != "" {
		args = append(args, "--model", model)
	}
	args = append(args, extra...)
	if session != "" {
		args = append(args, s.list("claude", "resume_args")...)
	}
	for i, arg := range args {
		args[i] = replace.Replace(arg)
	}
	return args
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
	var mu sync.Mutex
	var scans sync.WaitGroup
	diagnostics := strings.Builder{}
	appendDiagnostic := func(line string) {
		if diagnostics.Len() < 131072 {
			diagnostics.WriteString(line)
			diagnostics.WriteByte('\n')
		}
	}
	read := func(pipe io.Reader, isError bool) {
		defer scans.Done()
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 65536), 32*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			mu.Lock()
			if isError {
				write("[stderr] " + line)
				appendDiagnostic(line)
			} else {
				write(line)
				var msg streamRecord
				if json.Unmarshal([]byte(line), &msg) == nil {
					if msg.Session != "" && msg.Session != result.session {
						result.session = msg.Session
						saveSession(msg.Session)
					}
					if msg.Type == "result" {
						result.answer = msg.Result
						appendDiagnostic(msg.Subtype)
						if msg.Error || strings.HasPrefix(msg.Subtype, "error") {
							result.err = fmt.Errorf("Claude result: %s", msg.Subtype)
						}
					}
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
	if err = cmd.Wait(); err != nil {
		result.err = err
	}
	if ctx.Err() != nil {
		result.err = ctx.Err()
	}
	result.code = cmd.ProcessState.ExitCode()
	result.diagnostics = diagnostics.String()
	if result.err == nil && result.answer == "" {
		result.err = errors.New("Claude did not emit a final result")
	}
	return result
}
func isBudget(s *settings, o outcome) bool {
	if o.err == nil {
		return false
	}
	if slices.Contains(s.values["budget"]["exit_codes"].([]int), o.code) {
		return true
	}
	text := o.answer + "\n" + o.diagnostics + "\n" + o.err.Error()
	for _, pattern := range s.list("budget", "patterns") {
		if regexp.MustCompile(pattern).MatchString(text) {
			return true
		}
	}
	return false
}
func retryDelay(base time.Duration, failures int) time.Duration {
	return base * time.Duration(1<<min(max(failures-1, 0), 6))
}

func (e *engine) launch(r *run, p *step, now time.Time) {
	j := job{r.ID, p.Name}
	ctx, cancel := context.WithCancel(context.Background())
	e.workers[j] = cancel
	session := p.Session
	baseline := p.StartCommit
	p.Attempts++
	if p.Started.IsZero() {
		p.Started = now
	}
	p.Next = time.Time{}
	transition(p, "running", "", now)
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
		timeout := s.duration("claude", "timeout")
		if options.Timeout != "" {
			timeout, _ = time.ParseDuration(options.Timeout)
		}
		attempt, stop := context.WithTimeout(ctx, timeout)
		defer stop()
		workdir, branch, repo, err := prepareWorktree(attempt, s, j.run, chain, options)
		if err != nil {
			write(err.Error())
			e.complete(j, s, outcome{err: err}, branch, "", "")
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
		if session != "" && o.err != nil && regexp.MustCompile(s.str("budget", "lost_session_pattern")).MatchString(o.answer+"\n"+o.diagnostics+"\n"+o.err.Error()) {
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
		transition(p, "queued", "Interrupted by service shutdown", now)
	} else if isBudget(s, o) {
		p.Waits++
		p.Next = now.Add(time.Duration(s.decimal("budget", "retry_minutes") * float64(time.Minute)))
		transition(p, "waiting_for_budget", "Provider limit reached", now)
	} else if o.err != nil {
		p.Failures++
		maxRetries := s.integer("budget", "max_retries")
		if p.Options.MaxRetries != nil {
			maxRetries = *p.Options.MaxRetries
		}
		if p.Failures <= maxRetries {
			p.Next = now.Add(retryDelay(s.duration("budget", "backoff"), p.Failures))
			transition(p, "retrying", o.err.Error(), now)
		} else {
			transition(p, "failed", o.err.Error(), now)
			e.queueReport(p)
		}
	} else {
		transition(p, "done", "", now)
		e.queueReport(p)
	}
	if terminal(p.Status) && o.answer != "" {
		path := filepath.Join(s.folder("results"), j.run, outputName(j.step, ".md"))
		if err := atomic(path, []byte(o.answer), 0640); err != nil {
			transition(p, "failed", "Write raw result: "+err.Error(), now)
			e.queueReport(p)
		}
	}
	e.persist(r)
	e.updateIndex(r)
	e.notify()
}

func git(ctx context.Context, s *settings, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, s.str("chains", "git_command"), append([]string{"-C", dir}, args...)...)
	b, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(string(b)))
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
			dir = s.str("claude", "workdir")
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
