package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	defaultScriptTimeout = 5 * time.Second
	scriptMemoryMB       = 64
	scriptOutputBytes    = 64 << 10
	maxQueuedPreviews    = 32
)

var (
	scriptTimeout        = defaultScriptTimeout
	scriptTimeoutStarted = func(context.CancelFunc) {}
)

// Node reports an error as "/path/next.js:2", the source line and "TypeError: text".
// An error with a stack line such as "next.js:2:7", or with no line at all, comes
// from a script that was already running.
var (
	scriptErrorLine  = regexp.MustCompile(`next\.js:(\d+)`)
	scriptErrorText  = regexp.MustCompile(`(?m)^([A-Z][A-Za-z]*Error)\b.*`)
	scriptErrorStack = regexp.MustCompile(`(?m)^ +at .*next\.js:\d+:\d+`)
)

// scriptRunner limits how many scripts run at once. Live schedules and previews
// have separate slots, so a preview can never delay a real calculation.
type scriptRunner struct {
	live, preview, queued chan struct{}
}

func newScriptRunner() *scriptRunner {
	return &scriptRunner{live: make(chan struct{}, 1), preview: make(chan struct{}, 1), queued: make(chan struct{}, maxQueuedPreviews)}
}

// next runs the script once. The last line that it prints is the date.
func (r *scriptRunner) next(ctx context.Context, slot chan struct{}, source []byte, timezone string, after time.Time) (time.Time, error) {
	reference := after.UTC().Truncate(time.Millisecond)
	output, err := r.run(ctx, slot, source, []string{"AFTER=" + reference.Format("2006-01-02T15:04:05.000Z07:00"), "TZ=" + timezone})
	if err != nil {
		return time.Time{}, err
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	next, err := parseInstant(strings.TrimSpace(lines[len(lines)-1]))
	if err != nil {
		return time.Time{}, scriptError("script_output", "The last line that the script prints must be a date and time with an offset, such as 2026-12-18T08:00:00Z.")
	}
	if next.Before(reference.Add(time.Second)) || next.After(reference.AddDate(0, 0, maxScheduleDays)) {
		return time.Time{}, scriptError("script_output", fmt.Sprintf("The date must be at least one second and at most %d days after AFTER.", maxScheduleDays))
	}
	return next, nil
}

// nextFor returns the first occurrence of d after an instant. Only a script waits
// for slot.
func (r *scriptRunner) nextFor(ctx context.Context, slot chan struct{}, d definition, after time.Time) (time.Time, error) {
	if d.Settings.Schedule.Type == "script" {
		return r.next(ctx, slot, d.Files.Script, d.Settings.Timezone, after)
	}
	rule, issue := newTimeRule(d.Settings.Schedule, d.Settings.Timezone)
	if issue != nil {
		return time.Time{}, issue
	}
	return rule.next(after)
}

// firstDate proves that an enabled schedule can produce a date before it is
// saved. It returns zero when the save keeps the timing of current.
func (r *scriptRunner) firstDate(ctx context.Context, d, current definition, scriptsEnabled bool, now time.Time) (time.Time, error) {
	isScript := d.Settings.Schedule.Type == "script"
	if !d.Settings.Enabled {
		if isScript {
			return time.Time{}, r.check(ctx, d.Files.Script)
		}
		return time.Time{}, nil
	}
	if isScript && !scriptsEnabled {
		return time.Time{}, errScriptsDisabled()
	}
	if current.Issue == nil && current.Settings.Enabled && current.timing() == d.timing() {
		return time.Time{}, nil
	}
	return r.nextFor(ctx, r.live, d, now)
}

// check reports syntax errors without running the script. A host without Node
// cannot run it either, so there a draft is saved as it is.
func (r *scriptRunner) check(ctx context.Context, source []byte) error {
	if _, err := hostNode(); err != nil {
		return nil
	}
	_, err := r.run(ctx, r.preview, source, nil, "--check")
	return err
}

// acquire waits for a slot. Only so many previews may wait for theirs.
func (r *scriptRunner) acquire(ctx context.Context, slot chan struct{}) (func(), error) {
	if slot == r.preview {
		select {
		case r.queued <- struct{}{}:
			defer func() { <-r.queued }()
		default:
			busy := newScheduleError(http.StatusTooManyRequests, "preview_busy", "Too many script previews are running. Try again in a moment.")
			busy.Retryable = true
			return nil, busy
		}
	}
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// run starts Node on a copy of the script in a folder of its own. The script gets
// the given variables and none of the service's, which hold passwords and tokens.
func (r *scriptRunner) run(ctx context.Context, slot chan struct{}, source []byte, env []string, flags ...string) (string, error) {
	release, err := r.acquire(ctx, slot)
	if err != nil {
		return "", err
	}
	defer release()
	node, err := hostNode()
	if err != nil {
		return "", runtimeUnavailable(err)
	}
	dir, err := os.MkdirTemp("", "nightagent-script-*")
	if err != nil {
		return "", runtimeUnavailable(err)
	}
	defer os.RemoveAll(dir)
	// Without a package.json here, Node would follow one in the shared folder above.
	for name, content := range map[string][]byte{scheduleScriptFile: source, "package.json": []byte("{}")} {
		if err = os.WriteFile(filepath.Join(dir, name), content, 0600); err != nil {
			return "", runtimeUnavailable(err)
		}
	}
	limited, cancel := context.WithTimeout(ctx, scriptTimeout)
	defer cancel()
	scriptTimeoutStarted(cancel)
	cmd := exec.CommandContext(limited, node, append(flags, fmt.Sprintf("--max-old-space-size=%d", scriptMemoryMB), scheduleScriptFile)...)
	cmd.Dir, cmd.Env = dir, append(env, "PATH="+os.Getenv("PATH"), "HOME="+os.Getenv("HOME"))
	killTogether(cmd, time.Second)
	output, problem := scriptOutput{stop: cancel}, scriptOutput{stop: cancel}
	cmd.Stdout, cmd.Stderr = &output, &problem
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case output.full || problem.full:
		return "", scriptError("script_output", fmt.Sprintf("The script printed more than %d KiB.", scriptOutputBytes>>10))
	case limited.Err() != nil:
		return "", scriptError("script_timeout", fmt.Sprintf("The script did not finish within %s.", scriptTimeout))
	case errors.As(err, &exit):
		return "", describeFailure(problem.text.String())
	// A program that the script left behind can hold the output open. The script itself is done.
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return "", runtimeUnavailable(err)
	}
	return output.text.String(), nil
}

// scriptOutput keeps what a script prints, and stops one that prints too much.
type scriptOutput struct {
	text bytes.Buffer
	full bool
	stop func()
}

func (o *scriptOutput) Write(part []byte) (int, error) {
	if o.text.Len()+len(part) > scriptOutputBytes {
		o.full = true
		o.stop()
		return 0, errors.New("too much output")
	}
	return o.text.Write(part)
}

// hostNode finds the Node that the installer put next to NightAgent, which it does
// when the host has no working one, or else the Node of the host.
func hostNode() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return findNode(filepath.Dir(executable))
}

func findNode(beside string) (string, error) {
	for _, name := range []string{filepath.Join(beside, "nightagent-node"), "node"} {
		if node, err := exec.LookPath(name); err == nil {
			return node, nil
		}
	}
	return "", errors.New("there is no node on the PATH of NightAgent. Install Node.js 24, or run the NightAgent installer again")
}

func scriptError(code, message string) *scheduleError {
	return fieldError(code, "script", message)
}

func runtimeUnavailable(err error) *scheduleError {
	issue := newScheduleError(http.StatusServiceUnavailable, "runtime_unavailable", "Node.js could not start: "+err.Error()+".")
	issue.Retryable = true
	return issue
}

// describeFailure names the error and its line. It leaves out the text of an
// error that the script threw, because issues appear in lists and logs.
func describeFailure(problem string) *scheduleError {
	where := "."
	line := scriptErrorLine.FindStringSubmatch(problem)
	if line != nil {
		where = " on line " + line[1] + "."
	}
	thrown := scriptErrorText.FindStringSubmatch(problem)
	switch {
	case strings.Contains(problem, "heap out of memory"):
		return scriptError("script_limit", fmt.Sprintf("The script used more than %d MiB of memory.", scriptMemoryMB))
	case thrown == nil:
		return scriptError("script_error", "The script failed"+where)
	case thrown[1] == "SyntaxError" && line != nil && !scriptErrorStack.MatchString(problem):
		return scriptError("script_syntax", thrown[0]+where)
	}
	return scriptError("script_error", "The script threw a "+thrown[1]+where)
}
