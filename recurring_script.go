package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"time"

	"github.com/dop251/goja"
)

const (
	// scriptCommand starts the hidden child mode that evaluates next.js.
	scriptCommand     = "schedule-script"
	scriptTimeout     = 2 * time.Second
	scriptMemoryBytes = 64 << 20
	scriptOutputBytes = 1 << 10
	scriptLimitExit   = 3
	maxQueuedPreviews = 32
)

var scriptErrorName = regexp.MustCompile(`^[A-Z][A-Za-z]*Error$`)

// scriptRequest goes to the child on stdin. CheckOnly parses without running.
type scriptRequest struct {
	Source    string `json:"source"`
	After     string `json:"after"`
	Timezone  string `json:"timezone"`
	CheckOnly bool   `json:"check_only"`
}

type scriptResponse struct {
	Output string         `json:"output"`
	Issue  *scheduleError `json:"issue,omitempty"`
}

// scriptRunner limits how many children run at once. Live schedules and previews
// have separate slots, so a preview can never delay a real calculation.
type scriptRunner struct {
	executable            string
	live, preview, queued chan struct{}
}

func newScriptRunner() (*scriptRunner, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return &scriptRunner{executable: executable, live: make(chan struct{}, 1), preview: make(chan struct{}, 1), queued: make(chan struct{}, maxQueuedPreviews)}, nil
}

// next evaluates the script once and validates the date it prints.
func (r *scriptRunner) next(ctx context.Context, slot chan struct{}, source []byte, timezone string, after time.Time) (time.Time, error) {
	reference := after.UTC().Truncate(time.Millisecond)
	output, err := r.run(ctx, slot, scriptRequest{Source: string(source), After: reference.Format("2006-01-02T15:04:05.000Z07:00"), Timezone: timezone})
	if err != nil {
		return time.Time{}, err
	}
	next, err := parseInstant(strings.TrimSuffix(output, "\n"))
	if err != nil {
		return time.Time{}, scriptError("script_output", "Print exactly one date and time with an offset, such as 2026-12-18T08:00:00Z.")
	}
	if next.Before(reference.Add(time.Second)) || next.After(reference.AddDate(0, 0, maxScheduleDays)) {
		return time.Time{}, scriptError("script_output", fmt.Sprintf("The date must be at least one second and at most %d days after input.after.", maxScheduleDays))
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

// check reports syntax errors without running the script.
func (r *scriptRunner) check(ctx context.Context, source []byte) error {
	_, err := r.run(ctx, r.preview, scriptRequest{Source: string(source), CheckOnly: true})
	return err
}

// run evaluates one request in a child process with no environment, no inherited
// files and an empty working directory.
func (r *scriptRunner) run(ctx context.Context, slot chan struct{}, request scriptRequest) (string, error) {
	if slot == r.preview {
		select {
		case r.queued <- struct{}{}:
			defer func() { <-r.queued }()
		default:
			busy := newScheduleError(http.StatusTooManyRequests, "preview_busy", "Too many script previews are running. Try again in a moment.")
			busy.Retryable = true
			return "", busy
		}
	}
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	input, err := json.Marshal(request)
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "nightagent-script-*")
	if err != nil {
		return "", runtimeUnavailable(err)
	}
	defer os.RemoveAll(dir)
	limited, cancel := context.WithTimeout(ctx, scriptTimeout)
	defer cancel()
	cmd := exec.CommandContext(limited, r.executable, scriptCommand)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.WaitDelay = dir, []string{"TZ=UTC"}, bytes.NewReader(input), time.Second
	output, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return "", ctx.Err()
	case limited.Err() != nil:
		return "", scriptError("script_timeout", fmt.Sprintf("The script did not finish within %s.", scriptTimeout))
	case errors.As(err, &exit):
		return "", scriptError("script_limit", fmt.Sprintf("The script exceeded its resource limits (%d MiB of memory).", scriptMemoryBytes>>20))
	case err != nil:
		return "", runtimeUnavailable(err)
	}
	var response scriptResponse
	if err = json.Unmarshal(output, &response); err != nil {
		return "", runtimeUnavailable(err)
	}
	if response.Issue != nil {
		response.Issue.Status = http.StatusUnprocessableEntity
		return "", response.Issue
	}
	return response.Output, nil
}

func scriptError(code, message string) *scheduleError {
	return fieldError(code, "script", message)
}

func runtimeUnavailable(err error) *scheduleError {
	issue := newScheduleError(http.StatusServiceUnavailable, "runtime_unavailable", "The script runtime could not start: "+err.Error())
	issue.Retryable = true
	return issue
}

// runScriptChild is the whole life of the child process. It only talks to its
// parent: the script sees the input object and print, and nothing else.
func runScriptChild(in io.Reader, out io.Writer) error {
	debug.SetMemoryLimit(scriptMemoryBytes)
	debug.SetMaxStack(scriptMemoryBytes / 4)
	go enforceScriptMemory()
	// The parent kills a slow child. This also ends one whose parent is gone.
	time.AfterFunc(2*scriptTimeout, func() { os.Exit(scriptLimitExit) })
	var request scriptRequest
	if err := json.NewDecoder(in).Decode(&request); err != nil {
		return err
	}
	output, issue := evaluateScript(request)
	if scriptMemoryExceeded() { // The script may have finished between two samples.
		os.Exit(scriptLimitExit)
	}
	return json.NewEncoder(out).Encode(scriptResponse{Output: output, Issue: issue})
}

func enforceScriptMemory() {
	for !scriptMemoryExceeded() {
		time.Sleep(2 * time.Millisecond)
	}
	os.Exit(scriptLimitExit)
}

func scriptMemoryExceeded() bool {
	sample := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(sample)
	return sample[0].Value.Uint64()-sample[1].Value.Uint64() > scriptMemoryBytes
}

func evaluateScript(request scriptRequest) (string, *scheduleError) {
	program, err := goja.Compile(scheduleScriptFile, request.Source, false)
	if err != nil {
		return "", describeSyntaxError(err)
	}
	if request.CheckOnly {
		return "", nil
	}
	after, err := parseInstant(request.After)
	if err != nil {
		return "", scriptError("script_output", "The reference time is invalid.")
	}
	vm := goja.New()
	// The same input must always give the same date.
	vm.SetTimeSource(func() time.Time { return after })
	vm.SetRandSource(func() float64 { return 0 })
	input := vm.NewObject()
	var printed strings.Builder
	err = errors.Join(
		input.DefineDataProperty("after", vm.ToValue(request.After), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE),
		input.DefineDataProperty("timezone", vm.ToValue(request.Timezone), goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE),
		vm.GlobalObject().DefineDataProperty("input", input, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE),
		vm.Set("print", func(call goja.FunctionCall) goja.Value {
			text, ok := call.Argument(0).Export().(string)
			if !ok || len(call.Arguments) != 1 {
				panic(vm.NewTypeError("print takes one string"))
			}
			if printed.Len()+len(text) >= scriptOutputBytes {
				panic(vm.NewTypeError("too much output"))
			}
			printed.WriteString(strings.TrimSuffix(text, "\n") + "\n")
			return goja.Undefined()
		}),
	)
	if err != nil {
		return "", scriptError("script_error", "The script input could not be prepared.")
	}
	if _, err = vm.RunProgram(program); err != nil {
		return "", describeException(err)
	}
	return printed.String(), nil
}

func describeSyntaxError(err error) *scheduleError {
	var syntax *goja.CompilerSyntaxError
	if !errors.As(err, &syntax) {
		return scriptError("script_syntax", "The script has a syntax error.")
	}
	if syntax.File == nil { // Parser messages already start with the position.
		return scriptError("script_syntax", "Syntax error: "+strings.TrimPrefix(syntax.Message, scheduleScriptFile+": "))
	}
	position := syntax.File.Position(syntax.Offset)
	return scriptError("script_syntax", fmt.Sprintf("Syntax error: Line %d:%d %s", position.Line, position.Column, syntax.Message))
}

// describeException names the error and its line but never repeats the thrown
// text, because issues appear in lists and logs.
func describeException(err error) *scheduleError {
	message := "The script threw an error"
	var exception *goja.Exception
	if errors.As(err, &exception) {
		if object, ok := exception.Value().(*goja.Object); ok {
			if name := object.Get("name"); name != nil && scriptErrorName.MatchString(name.String()) {
				message = "The script threw a " + name.String()
			}
		}
		for _, frame := range exception.Stack() {
			if line := frame.Position().Line; line > 0 {
				message += fmt.Sprintf(" on line %d", line)
				break
			}
		}
	}
	return scriptError("script_error", message+".")
}
