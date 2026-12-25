package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	hidden          string // the same, with secrets hidden in each whole line before it was cut
	final           bool   // trying again cannot help
	started         bool   // the program ran
	code            int
	err             error
}

// stderrMark begins a line of the step log that the harness wrote on standard error.
const stderrMark = "[stderr] "

// killTogether makes a canceled command end together with every program it
// started. After that, wait limits how long their output is still read.
func killTogether(cmd *exec.Cmd, wait time.Duration) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = wait
}

// launchError says why a program did not start. The system has the same words
// for a missing working folder, a missing program and a script whose
// interpreter is missing, and names the program in each, so they are told
// apart here. Any other error stays as it is.
func launchError(err error, program, dir string) error {
	if info, statErr := os.Stat(dir); dir != "" && (errors.Is(statErr, fs.ErrNotExist) || statErr == nil && !info.IsDir()) {
		what := "does not exist"
		if statErr == nil {
			what = "is not a folder"
		}
		return fmt.Errorf("the folder to work in %s: %s. Create it, or change workdir in the prompt or harness.workdir in the settings", what, dir)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !filepath.IsAbs(program) {
		program = filepath.Join(dir, program)
	}
	if _, statErr := os.Stat(program); errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Errorf("the program of the harness does not exist: %s. Check harness.command in the settings", program)
	}
	return fmt.Errorf("%s is there but cannot start: the program named in its first line, or one that it needs to load, does not exist", program)
}

func execute(ctx context.Context, args []string, dir string, env []string, write func(string), saveSession func(string)) outcome {
	result := outcome{code: -1}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	killTogether(cmd, 2*time.Second)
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
		result.err = launchError(err, cmd.Path, dir)
		return result
	}
	result.started = true
	var mu sync.Mutex
	var scans sync.WaitGroup
	var errorLines, hiddenLines []string
	// Each stream has its own key state: the error output, then the harness's
	// explanation, which it gave on standard output.
	hide := events.scrubber()
	output := harnessOutput{}
	hold := &stdoutHold{mu: &mu, write: write}
	read := func(pipe io.Reader, isError bool) {
		defer scans.Done()
		scanner := bufio.NewScanner(pipe)
		scanner.Buffer(make([]byte, 65536), 32*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			mu.Lock()
			if isError {
				write(stderrMark + line)
				errorLines = appendDiagnostic(errorLines, line)
				hiddenLines = appendDiagnostic(hiddenLines, hide.line(line))
				hold.key(hide.inKey)
			} else {
				hold.out(line)
				output.add(line)
				if output.session != result.session {
					result.session = output.session
					saveSession(output.session)
				}
			}
			mu.Unlock()
		}
		err := scanner.Err()
		mu.Lock()
		if isError {
			hold.stderrEnded()
		}
		if err != nil {
			result.err = err
		}
		mu.Unlock()
		if err != nil {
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
	explanation := output.explanation(ctx.Err() != nil)
	result.diagnostics = strings.Join(appendDiagnostic(errorLines, explanation), "\n")
	explained := hide.fresh()
	for _, line := range strings.Split(explanation, "\n") {
		hiddenLines = appendDiagnostic(hiddenLines, explained.line(line))
	}
	result.hidden = strings.Join(hiddenLines, "\n")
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
