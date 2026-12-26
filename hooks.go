package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// Hooks tell the outside of an event: a command on this computer or a POST to an
// address. One worker follows the feed, and each hook gets an event once. There
// is no second try; the log says how each delivery went. Events about hooks are
// not in the feed, so a hook cannot call itself.

const (
	hookEachMinute = 30
	hookOutputMost = 4 << 10
)

// hookOutcome is how one delivery went.
type hookOutcome struct {
	At     time.Time `json:"at"`
	Event  string    `json:"event"`
	Test   bool      `json:"test,omitempty"`
	OK     bool      `json:"ok"`
	Kind   string    `json:"kind,omitempty"` // of a failure
	Text   string    `json:"text"`
	Took   int64     `json:"duration_ms"`
	status int       // of a webhook
	output string    // the end of what a command printed, for a test only
}

type hookRunner struct {
	stopWithin time.Duration // for what is still to be told when the service stops
	mu         sync.Mutex
	last       map[string]hookOutcome
	recent     map[string][]time.Time // the deliveries of the last minute
	full       map[string]bool        // it was said that the hook is over its limit
	client     *http.Client
}

func newHookRunner() *hookRunner {
	return &hookRunner{
		stopWithin: 5 * time.Second,
		last:       map[string]hookOutcome{}, recent: map[string][]time.Time{}, full: map[string]bool{},
		client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (h *hookRunner) lastOf(id string) *hookOutcome {
	h.mu.Lock()
	defer h.mu.Unlock()
	if outcome, ok := h.last[id]; ok {
		return &outcome
	}
	return nil
}

// followHooks delivers events from the cursor on, until the service stops.
func (e *engine) followHooks(cursor string) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := e.stop
	go func() { // A slow hook must not hold the stop up, whatever is still to be told.
		select {
		case <-stop:
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(e.hooks.stopWithin):
			cancel()
		case <-ctx.Done():
		}
	}()
	for {
		changed := events.feed.changes()
		cursor = e.tellHooks(ctx, cursor)
		select {
		case <-changed:
		case <-stop:
			e.tellHooks(ctx, cursor)
			return
		}
	}
}

// tellHooks delivers what came after the cursor, one event after the other and
// each to all of its hooks at once.
func (e *engine) tellHooks(ctx context.Context, cursor string) string {
	for {
		page, err := events.feed.since(cursor, feedFilter{}, 64)
		if err != nil { // The cursor is the feed's own.
			return events.feed.cursor()
		}
		cursor = page.cursor
		if page.gap {
			e.noteHookGap()
		}
		for _, event := range page.events {
			if ctx.Err() != nil {
				return cursor
			}
			e.mu.Lock()
			s := e.s
			e.mu.Unlock()
			var group sync.WaitGroup
			for _, hook := range s.hooks() {
				if hook.Off || !hook.filter().keeps(event) || !e.hooks.room(hook, event) {
					continue
				}
				group.Go(func() { e.hooks.deliver(ctx, s, hook, event, false) })
			}
			group.Wait()
		}
		if len(page.events) == 0 {
			return cursor
		}
	}
}

// noteHookGap says that events were lost, because more came than the feed holds
// while the hooks were busy.
func (e *engine) noteHookGap() {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	for _, hook := range s.hooks() {
		if !hook.Off {
			e.hooks.note(hook, feedEvent{Event: feedRunChanged}, hookOutcome{Kind: "too_many", Text: "More events came at once than NightAgent keeps, so the hook may not have been told of some"})
		}
	}
}

// room keeps a hook to its limit. Only the first event over it is logged.
func (h *hookRunner) room(hook hookConfig, event feedEvent) bool {
	h.mu.Lock()
	now := time.Now()
	recent := slices.DeleteFunc(h.recent[hook.ID], func(at time.Time) bool { return now.Sub(at) >= time.Minute })
	free := len(recent) < hookEachMinute
	told := h.full[hook.ID]
	if free {
		recent = append(recent, now)
	}
	h.recent[hook.ID], h.full[hook.ID] = recent, !free
	h.mu.Unlock()
	if !free && !told {
		h.note(hook, event, hookOutcome{Kind: "rate_limit", Text: fmt.Sprintf("More than %d events came in a minute, so the hook is not told of the rest", hookEachMinute)})
	}
	return free
}

// hookBody is what a hook is told: the event as sessions get it, and a sentence.
func hookBody(hook hookConfig, event feedEvent, test bool) map[string]any {
	body := feedView(event)
	body["hook"], body["message"] = hook.ID, feedSentence(event)
	if test {
		body["test"], body["message"] = true, "This is a test. "+feedSentence(event)
	}
	return body
}

func (h *hookRunner) deliver(ctx context.Context, s *settings, hook hookConfig, event feedEvent, test bool) hookOutcome {
	ctx, cancel := context.WithTimeout(ctx, hook.limit())
	defer cancel()
	began := time.Now()
	body := hookBody(hook, event, test)
	var outcome hookOutcome
	switch {
	case hook.URL != "":
		outcome = h.post(ctx, hook, body)
	case !s.flag("mcp", "hook_commands"):
		outcome = hookOutcome{Kind: "commands_off", Text: "Commands of hooks are switched off. Set mcp.hook_commands in the configuration file or the environment"}
	default:
		outcome = runHook(ctx, hook, body)
	}
	if ctx.Err() != nil && !outcome.OK {
		outcome.Kind, outcome.Text = "timeout", fmt.Sprintf("The %s took longer than %s", hook.kind(), hook.limit())
	}
	outcome.Test, outcome.Took = test, time.Since(began).Milliseconds()
	return h.note(hook, event, outcome)
}

// note keeps the outcome for the page and writes it to the log.
func (h *hookRunner) note(hook hookConfig, event feedEvent, outcome hookOutcome) hookOutcome {
	outcome.At, outcome.Event = time.Now(), event.Event
	h.mu.Lock()
	h.last[hook.ID] = outcome
	h.mu.Unlock()
	data := fields{"hook": hook.ID, "type": hook.kind(), "for": event.Event, "duration_ms": outcome.Took}
	if outcome.status != 0 {
		data["status"] = outcome.status
	}
	at := where{Run: event.Run, Step: event.Step}
	if outcome.Test {
		at, data["test"] = where{}, true
	}
	if outcome.OK {
		events.emit(hookDelivered, at, "Hook "+hook.ID+" was told of "+event.Event, data)
		return outcome
	}
	data["kind"], data["err"] = outcome.Kind, outcome.Text
	events.emit(hookFailed, at, "Hook "+hook.ID+" was not told of "+event.Event+": "+outcome.Text, data)
	return outcome
}

// post sends the event to an address. Its answer counts by the status alone.
// No outcome names the address, because many services put a secret into it.
func (h *hookRunner) post(ctx context.Context, hook hookConfig, body map[string]any) hookOutcome {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(encodeJSON(body, false)))
	if err != nil {
		return hookOutcome{Kind: "unreachable", Text: "The address cannot be used"}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "NightAgent/"+version)
	response, err := h.client.Do(request)
	if err != nil {
		text := "The address could not be reached"
		var name *net.DNSError
		if errors.As(err, &name) {
			text = "The host of the address was not found"
		}
		return hookOutcome{Kind: "unreachable", Text: text}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10)) // so that the connection can be used again
	_ = response.Body.Close()
	outcome := hookOutcome{status: response.StatusCode, OK: response.StatusCode >= 200 && response.StatusCode < 300, Text: fmt.Sprintf("The address answered %d", response.StatusCode)}
	if !outcome.OK {
		outcome.Kind = "http_status"
	}
	return outcome
}

// runHook starts a command with the event in its arguments, its environment and
// on standard input. It gets none of the service's own variables, which hold
// passwords and tokens.
func runHook(ctx context.Context, hook hookConfig, body map[string]any) hookOutcome {
	text := func(name string) string { value, _ := body[name].(string); return value }
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=" + os.Getenv("LANG")}
	var pairs []string
	for _, name := range []string{"event", "run", "step", "status", "message"} {
		pairs = append(pairs, "{"+name+"}", text(name))
		env = append(env, "NIGHTAGENT_"+strings.ToUpper(name)+"="+text(name))
	}
	fill := strings.NewReplacer(pairs...)
	args := make([]string, len(hook.Command))
	for i, arg := range hook.Command {
		args[i] = fill.Replace(arg)
		if strings.HasPrefix(args[i], "-") && !strings.HasPrefix(arg, "-") { // A name must not become an option.
			return hookOutcome{Kind: "bad_argument", Text: "A name that begins with - would be an option of the command. Put text before the placeholder"}
		}
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env, cmd.Stdin = env, bytes.NewReader(encodeJSON(body, false))
	killTogether(cmd, time.Second)
	output := &hookOutput{}
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	outcome := hookOutcome{output: events.scrubber().text(strings.TrimSpace(output.String()))}
	var exit *exec.ExitError
	switch {
	case err == nil || errors.Is(err, exec.ErrWaitDelay): // A program it left behind can hold the output open.
		outcome.OK, outcome.Text = true, "The command ended well"
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		outcome.Kind, outcome.Text = "exit_status", fmt.Sprintf("The command ended with exit status %d", exit.ExitCode())
	case errors.As(err, &exit):
		outcome.Kind, outcome.Text = "exit_status", "The command was stopped by a signal"
	default:
		outcome.Kind, outcome.Text = "not_started", "The command could not be started. Is the program there and may it be run?"
	}
	return outcome
}

// hookOutput keeps the end of what a command prints.
type hookOutput struct {
	mu   sync.Mutex
	text []byte
}

func (o *hookOutput) Write(part []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.text = append(o.text, part...)
	if over := len(o.text) - hookOutputMost; over > 0 {
		o.text = append([]byte(nil), o.text[over:]...)
	}
	return len(part), nil
}

func (o *hookOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.ToValidUTF8(string(o.text), "")
}

// hookSample is the event of a test: the first that the hook waits for.
func hookSample(hook hookConfig) feedEvent {
	sample := feedEvent{At: time.Now(), Event: hook.Events[0], Run: "example-run", Step: "example.md", Status: "done"}
	switch sample.Event {
	case "step_done":
		sample.Event = "step_finished"
	case "step_failed":
		sample.Event, sample.Status = "step_finished", "failed"
	case "limit_hit":
		sample.Status = "waiting"
	case "report_ready":
		sample.Status = "ready"
	case "run_started":
		sample.Step, sample.Status = "", "started"
	case "run_finished":
		sample.Step, sample.Status, sample.Counts = "", "finished", map[string]int{"done": 1}
	case "start_failed":
		sample.Run, sample.Step, sample.Status = "", "", "error"
	}
	return sample
}
