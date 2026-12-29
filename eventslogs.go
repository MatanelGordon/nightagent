package main

// Events of the Activity page. The session.* events name the rows that the reader
// makes from the lines of a step's session (events.md, section 9). They are
// never written to the application log, so they have no err and no hint, and
// they are kept apart from the registry of events.go: GET api/logs/events gives
// both, for the filter menu, the SQL completion and the model.

// sessionEvents holds the session.* events in the order of definition.
var sessionEvents []*eventDef

// defineSession adds an event of a session row. Every row has attempt; the other
// fields are there as far as the line has them.
func defineSession(d eventDef, more ...fieldDef) *eventDef {
	d.Fields = append([]fieldDef{field("attempt", "The attempt of the step, counted by the lines [NightAgent] attempt at")}, more...)
	sessionEvents = append(sessionEvents, &d)
	return &d
}

// The fields of session rows, as far as a line has them.
var (
	sessionCall       = field("call?", "The call id of the tool, which joins a call to its result")
	sessionTool       = field("tool?", "The name of the tool, such as Bash")
	sessionInput      = field("input?", "The command, file or first argument of the call, cut")
	sessionOutput     = field("output?", "The end of the result of the tool, cut")
	sessionExitCode   = field("exit_code?", "The exit code of a command")
	sessionDuration   = field("duration_ms?", "How long it took")
	sessionTurns      = field("turns?", "The turns of the session")
	sessionPrompt     = field("prompt_tokens?", "Tokens that the harness sent")
	sessionCompletion = field("completion_tokens?", "Tokens that the model wrote")
	sessionCost       = field("cost_usd?", "What the harness says the session cost, in US dollars")
	sessionModel      = field("model?", "The model of the session")
)

var (
	sessionAttempt = defineSession(eventDef{Name: "session.attempt", Level: "info",
		Meaning: "NightAgent began an attempt"})
	sessionNote = defineSession(eventDef{Name: "session.note", Level: "info",
		Meaning: "Another line of NightAgent in the step log"})
	sessionStarted = defineSession(eventDef{Name: "session.started", Level: "info",
		Meaning: "The harness opened or continued a session"}, sessionModel)
	sessionSaid = defineSession(eventDef{Name: "session.said", Level: "info",
		Meaning: "Text of the agent"})
	sessionToolCalled = defineSession(eventDef{Name: "session.tool_called", Level: "info",
		Meaning: "The agent used a tool"}, sessionCall, sessionTool, sessionInput)
	sessionToolFailed = defineSession(eventDef{Name: "session.tool_failed", Level: "warn",
		Meaning: "A tool gave an error. The message names the command it belongs to"}, sessionCall, sessionTool, sessionInput, sessionOutput, sessionExitCode, sessionDuration)
	sessionToolResult = defineSession(eventDef{Name: "session.tool_result", Level: "debug",
		Meaning: "A tool gave a result"}, sessionCall, sessionTool, sessionOutput, sessionExitCode, sessionDuration)
	sessionThought = defineSession(eventDef{Name: "session.thought", Level: "debug",
		Meaning: "Reasoning text of the model"})
	sessionCompacted = defineSession(eventDef{Name: "session.compacted", Level: "info",
		Meaning: "The harness shortened its context"})
	sessionProblem = defineSession(eventDef{Name: "session.problem", Level: "warn",
		Meaning: "The harness reported a problem and went on"})
	sessionFinished = defineSession(eventDef{Name: "session.finished", Level: "info",
		Meaning: "The harness ended its turn"}, sessionTurns, sessionDuration, sessionPrompt, sessionCompletion, sessionCost, sessionModel)
	sessionFailed = defineSession(eventDef{Name: "session.failed", Level: "error",
		Meaning: "The harness ended its turn with an error. The reason is the one NightAgent itself gave the attempt"}, sessionExitCode, sessionTurns, sessionDuration, sessionPrompt, sessionCompletion, sessionCost, sessionModel)
	sessionStderr = defineSession(eventDef{Name: "session.stderr", Level: "warn",
		Meaning: "A line on standard error"})
	sessionOutputLine = defineSession(eventDef{Name: "session.output", Level: "info",
		Meaning: "Plain text of a harness that writes no JSON"})
	sessionOther = defineSession(eventDef{Name: "session.other", Level: "debug",
		Meaning: "Any other line. The message gives its type and subtype"})
)

// The chat of the Activity page writes these two (events.md, section 6). They are
// in the registry with the events of events.go, so the tests, the filter menu
// and the model know them. A record never holds the question itself.
var (
	chatAnswered = define(eventDef{Name: "chat.answered", Level: "info",
		Meaning: "A question about the logs was answered. Never the question itself",
		Fields: []fieldDef{
			field("calls", "Calls to the model server for the question, the answer included"),
			field("prompt_tokens", "Tokens sent for the question, as the server counted them or as estimated"),
			field("completion_tokens", "Tokens of the replies, as the server counted them or as estimated"),
			field("duration_ms", "How long the calls of the question took together"),
		}})
	chatFailed = define(eventDef{Name: "chat.failed", Level: "warn",
		Meaning: "A model call of the chat failed",
		Hint:    "Test the Activity inquiry connection in Settings › LLM models.",
		Fields: []fieldDef{
			field("status?", "The HTTP status of the model server, if it answered"),
			field("kind", "The kind of the call: action, notes or answer"),
		}})
)
