package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// The short form of a step's session (specification 7.2, events.md section 9):
// each line of a step log becomes rows of one event, one line of text and a few
// fields. The digest goes through a session in order and remembers the open
// tool calls, so a failed result names its command, and it feeds every line of
// the harness to a harnessOutput as execute does, so a failed session gives the
// reason that the step itself got. The shapes it knows are the table
// logDigestShapes; a line it does not know becomes session.other.

const (
	logDigestMessage  = 300  // characters of the text of a row
	logDigestFields   = 600  // characters of its fields together
	logDigestInput    = 300  // of a command
	logDigestOutput   = 300  // of the end of a result
	logDigestSlack    = 4096 // read beyond a cut so that a secret across it is hidden
	logDigestLonePart = 1000 // parts from here are the calls of results whose call was not seen
)

// logDigestPart is one row of a session line.
type logDigestPart struct {
	part    int // the part of the ref: its place in the line, or logDigestLonePart and more for a call row made for a lone result
	event   *eventDef
	message string
	data    fields
	full    string // the whole text of the row, not hidden yet, for view=text
	line    bool   // full is the line of JSON itself, whose texts are hidden after they are decoded
}

// logDigestCall is a tool call that the digest has seen, and where its line begins.
type logDigestCall struct {
	tool, input string
	at          int64
}

// logDigest makes the rows of one step log, line by line.
type logDigest struct {
	attempt int
	model   string
	calls   map[string]logDigestCall
	results map[string]int64 // calls whose result gave a row, and where the line of the result begins
	output  harnessOutput    // of the harness in this attempt, as execute has it
	scrub   *scrubber        // of this step log
	at      int64            // where the line being digested begins, as the reader of a range says
	window  bool             // it began inside the log behind a row: a call before it gave its row there
}

func logDigestOpen(attempt int, scrub *scrubber) *logDigest {
	return &logDigest{attempt: attempt, calls: map[string]logDigestCall{}, results: map[string]int64{}, scrub: scrub}
}

// logDigestLine is what the digest reads from a line of JSON of any harness.
type logDigestLine struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	Model     string          `json:"model"`
	Message   json.RawMessage `json:"message"`
	Result    json.RawMessage `json:"result"`
	IsError   bool            `json:"is_error"`
	Turns     *int            `json:"num_turns"`
	Duration  *int64          `json:"duration_ms"`
	Cost      *float64        `json:"total_cost_usd"`
	Usage     json.RawMessage `json:"usage"`
	RateLimit *struct {
		Status string `json:"status"`
	} `json:"rate_limit_info"`
	Item       json.RawMessage `json:"item"`
	Error      json.RawMessage `json:"error"`
	Data       json.RawMessage `json:"data"`
	ExitCode   *int            `json:"exitCode"`
	ToolCallID string          `json:"toolCallId"`
	ToolName   string          `json:"toolName"`
	PiError    bool            `json:"isError"`
	PiDuration *int64          `json:"durationMs"`
	Ephemeral  bool            `json:"ephemeral"` // Copilot: passing state, such as the output as it streams

	raw  []byte // the line
	next []byte // the start of the next line, or nil when there is none yet
}

// logDigestShapes are the lines that the digest knows, by their type. Lines of
// several harnesses with the same type are told apart by their keys.
var logDigestShapes = map[string]func(d *logDigest, l *logDigestLine) []logDigestPart{
	// Claude Code
	"system":           (*logDigest).claudeSystem,
	"assistant":        (*logDigest).claudeAssistant,
	"user":             (*logDigest).claudeUser,
	"result":           (*logDigest).turnResult,
	"rate_limit_event": (*logDigest).claudeRateLimit,
	// Codex
	"thread.started": (*logDigest).codexThread,
	"item.started":   (*logDigest).codexStarted,
	"item.completed": (*logDigest).codexCompleted,
	"turn.completed": (*logDigest).codexTurn,
	"turn.failed":    (*logDigest).codexTurn,
	"error":          (*logDigest).codexError,
	// Copilot
	"session.start":               (*logDigest).copilotStart,
	"session.resume":              (*logDigest).copilotStart,
	"assistant.message":           (*logDigest).copilotMessage,
	"tool.execution_start":        (*logDigest).copilotToolStart,
	"tool.execution_complete":     (*logDigest).copilotToolDone,
	"session.error":               (*logDigest).copilotError,
	"session.compaction_complete": (*logDigest).compacted, // not in a sample: the name of Copilot's event list
	"tool.shell_output":           logDigestNothing,       // the output again, as it streams
	// Pi
	"session":               (*logDigest).piSession,
	"message_end":           (*logDigest).logDigestPiMessage,
	"tool_execution_end":    (*logDigest).piToolDone,
	"agent_end":             (*logDigest).piEnd,
	"auto_compaction_end":   (*logDigest).compacted, // not in a sample: the name of Pi's event list
	"message_start":         logDigestNothing,       // repeated in message_end
	"message_update":        logDigestNothing,       // the text letter by letter
	"turn_end":              logDigestNothing,       // repeats the message and its results
	"tool_execution_start":  logDigestNothing,       // repeats the call of message_end
	"tool_execution_update": logDigestNothing,       // the output as it streams
}

func logDigestNothing(*logDigest, *logDigestLine) []logDigestPart { return nil }

var (
	logDigestAttempt = regexp.MustCompile(`^attempt at (\S+) \(resuming: (true|false)\)`)
	logDigestLost    = "Previous session is unavailable. Starting fresh."
)

// line makes the rows of one line of the step log. next is the start of the
// line after it, or nil when there is none yet.
func (d *logDigest) line(text, next []byte) []logDigestPart {
	if rest, ok := bytes.CutPrefix(text, []byte("[NightAgent] ")); ok {
		return d.nightAgent(string(rest))
	}
	if rest, ok := bytes.CutPrefix(text, []byte(stderrMark)); ok {
		message, full := d.stderr(string(text), string(rest))
		return []logDigestPart{d.part(0, sessionStderr, message, nil, full)}
	}
	line := string(text)
	d.output.add(line)
	if l, ok := logDigestRead(text); ok {
		l.next = next
		d.keepKeyState(line)
		shape, known := logDigestShapes[l.Type]
		switch {
		case !known && l.Ephemeral:
			return nil
		case !known:
			return []logDigestPart{d.other(l)}
		}
		return shape(d, l)
	}
	message, full := d.plain(line)
	return []logDigestPart{d.part(0, sessionOutputLine, message, nil, full)}
}

// logDigestRead reads a line of JSON with a type.
func logDigestRead(text []byte) (*logDigestLine, bool) {
	if len(text) == 0 || text[0] != '{' {
		return nil, false
	}
	l := &logDigestLine{raw: text}
	if json.Unmarshal(text, l) != nil || l.Type == "" {
		return nil, false
	}
	return l, true
}

// nightAgent is a line that NightAgent itself wrote into the step log.
func (d *logDigest) nightAgent(text string) []logDigestPart {
	if match := logDigestAttempt.FindStringSubmatch(text); match != nil {
		d.attempt++
		d.output = harnessOutput{}
		how := "with a new session"
		if match[2] == "true" {
			how = "continuing the session"
		}
		return []logDigestPart{d.part(0, sessionAttempt, fmt.Sprintf("Attempt %d began, %s", d.attempt, how), nil, "")}
	}
	if text == logDigestLost {
		d.output = harnessOutput{}
	}
	message, full := d.plain(text)
	return []logDigestPart{d.part(0, sessionNote, message, nil, full)}
}

// plain is the text of a line that is not JSON, hidden by the scrubber of the
// step log, which remembers a private key over several lines.
func (d *logDigest) plain(text string) (string, string) {
	if d.scrub.inKey || strings.Contains(text, "PRIVATE KEY") {
		return logDigestOneLine(d.scrub.line(text), logDigestMessage), text
	}
	return d.windowed(text), text
}

// stderr is plain for a line of standard error. The scrubber gets it with its
// mark, so that a key printed there keeps its own state and a line of standard
// output between its lines cannot end it.
func (d *logDigest) stderr(marked, text string) (string, string) {
	if d.scrub.keyOpen(errorLine) || strings.Contains(text, "PRIVATE KEY") {
		return logDigestOneLine(strings.TrimPrefix(d.scrub.line(marked), stderrMark), logDigestMessage), text
	}
	return d.windowed(text), text
}

// windowed hides and cuts a line in which no private key is open, a window at
// a time, so that a line of megabytes is not hidden whole.
func (d *logDigest) windowed(text string) string {
	hide := func(window string) string { return d.scrub.fresh().line(window) }
	return logDigestOneLine(logDigestHideStart(hide, text, logDigestMessage), logDigestMessage)
}

// keepKeyState lets the scrubber of the step log see a line of JSON that could
// begin a private key, which hides the plain lines after it.
func (d *logDigest) keepKeyState(line string) {
	if d.scrub.inKey || strings.Contains(line, "PRIVATE KEY") {
		d.scrub.line(line)
	}
}

// part makes a row with the attempt and fields hidden, cut and together below
// logDigestFields characters.
func (d *logDigest) part(number int, event *eventDef, message string, data fields, full string) logDigestPart {
	f := fields{"attempt": d.attempt}
	for key, value := range data {
		if value != nil && value != "" {
			f[key] = value
		}
	}
	logDigestFit(f)
	if full == "" {
		full = message
	}
	return logDigestPart{part: number, event: event, message: cutText(message, logDigestMessage), data: f, full: full}
}

// text is a text as one line of a row: secrets hidden, then cut. firstLine is
// the same for the first line of a text.
func (d *logDigest) text(text string) string {
	return logDigestOneLine(logDigestHideHead(d.scrub, text, logDigestMessage), logDigestMessage)
}

func (d *logDigest) firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return d.text(line)
}

// other is a line that the digest does not know: its type and subtype.
func (d *logDigest) other(l *logDigestLine) logDigestPart {
	return d.linePart(0, sessionOther, d.text(l.Type+" "+l.Subtype), l)
}

// linePart is a row whose full text is its line of JSON.
func (d *logDigest) linePart(number int, event *eventDef, message string, l *logDigestLine) logDigestPart {
	part := d.part(number, event, message, nil, string(l.raw))
	part.line = true
	return part
}

func (d *logDigest) compacted(l *logDigestLine) []logDigestPart {
	return []logDigestPart{d.part(0, sessionCompacted, "The harness shortened its context", nil, "")}
}

func (d *logDigest) started(how, model string) []logDigestPart {
	if model != "" {
		d.model = model
		return []logDigestPart{d.part(0, sessionStarted, "Session "+how+" with "+d.text(model), fields{"model": d.text(model)}, "")}
	}
	return []logDigestPart{d.part(0, sessionStarted, "Session "+how, nil, "")}
}

// called is the row of a tool call, which the digest remembers for its result.
func (d *logDigest) called(number int, id, tool, input string) logDigestPart {
	shown := d.text(input)
	if id != "" {
		d.calls[id] = logDigestCall{tool: tool, input: shown, at: d.at} // all that its result row shows of it, hidden and cut already
	}
	return d.part(number, sessionToolCalled, d.text(tool)+": "+shown, fields{"call": d.text(id), "tool": d.text(tool), "input": logDigestHead(shown, logDigestInput)}, input)
}

// logDigestResult is a result of a tool as a harness gives it.
type logDigestResult struct {
	id, tool, output string
	input            string // the command, when the result names it too
	failed           bool
	exit             *int
	duration         *int64
}

// toolDone is the row of a tool's result, after the call row of a result whose
// call was not seen. number is its place in the line. A digest that began
// inside the log behind a row gives no call row: one read of the log gave the
// call its row where the call is.
func (d *logDigest) toolDone(number int, r logDigestResult) []logDigestPart {
	var parts []logDigestPart
	call, seen := d.calls[r.id]
	if !seen || r.id == "" {
		if call.tool = r.tool; call.tool == "" {
			call.tool = "tool"
		}
		call.input = r.input
		shown := "(the call is not in the part of the log that was read)"
		if r.input != "" {
			shown = d.text(r.input)
		}
		if !d.window {
			parts = append(parts, d.part(logDigestLonePart+number, sessionToolCalled, d.text(call.tool)+": "+shown, fields{"call": d.text(r.id), "tool": d.text(call.tool), "input": logDigestHead(d.text(r.input), logDigestInput)}, r.input))
		}
	}
	if r.tool == "" {
		r.tool = call.tool
	}
	if r.id != "" {
		d.results[r.id] = d.at
	}
	f := fields{"call": d.text(r.id), "tool": d.text(r.tool), "output": logDigestHideTail(d.scrub, strings.TrimSpace(r.output), logDigestOutput), "duration_ms": logDigestInt(r.duration)}
	if r.exit != nil {
		f["exit_code"] = *r.exit
	}
	if !r.failed {
		first := d.firstLine(r.output)
		if first == "" {
			first = "(no output)"
		}
		return append(parts, d.part(number, sessionToolResult, d.text(r.tool)+": "+first, f, r.output))
	}
	f["input"] = logDigestHead(d.text(call.input), logDigestInput)
	message := d.text(r.tool) + " failed"
	if r.exit != nil {
		message += fmt.Sprintf(" (exit %d)", *r.exit)
	}
	if call.input != "" {
		message += ": " + d.text(call.input)
	}
	return append(parts, d.part(number, sessionToolFailed, logDigestOneLine(message, logDigestMessage), f, r.output))
}

// ended is session.finished, or session.failed with the reason of the attempt
// as execute gives it: the harness's own reason, else the exit status of a
// harness that failed without one, else what finish says. exit is the exit
// code when the line has one.
func (d *logDigest) ended(failed bool, exit *int, f fields) []logDigestPart {
	if model, _ := f["model"].(string); model == "" && d.model != "" {
		f["model"] = d.text(d.model)
	}
	if !failed {
		return []logDigestPart{d.part(0, sessionFinished, logDigestFinished(f), f, "")}
	}
	reason := d.output.reason()
	if reason == "" && d.output.failure == "" && exit != nil && *exit != 0 {
		reason = fmt.Sprintf("exit status %d", *exit)
	}
	if reason == "" {
		if _, err := d.output.finish(); err != nil {
			reason = err.Error()
		}
	}
	if exit != nil {
		f["exit_code"] = *exit
	}
	return []logDigestPart{d.part(0, sessionFailed, d.text("Failed: "+reason), f, reason)}
}

// logDigestFinished is "Finished after 3 turns, 12.5 s" with what is known.
func logDigestFinished(f fields) string {
	var parts []string
	if turns, ok := f["turns"].(int); ok && turns == 1 {
		parts = append(parts, "1 turn")
	} else if ok {
		parts = append(parts, fmt.Sprintf("%d turns", turns))
	}
	if ms, ok := f["duration_ms"].(int64); ok {
		parts = append(parts, logDigestDuration(ms))
	}
	if len(parts) == 0 {
		return "Finished"
	}
	return "Finished after " + strings.Join(parts, ", ")
}

// logDigestDuration is a duration for a person: 466 ms, 12.5 s, 3 min 4 s.
func logDigestDuration(ms int64) string {
	switch at := time.Duration(ms) * time.Millisecond; {
	case at < time.Second:
		return fmt.Sprintf("%d ms", ms)
	case at < time.Minute:
		return fmt.Sprintf("%.1f s", at.Seconds())
	default:
		return fmt.Sprintf("%d min %d s", int(at.Minutes()), int(at.Seconds())%60)
	}
}
