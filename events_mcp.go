package main

var (
	mcpConfirmed = define(eventDef{Name: "mcp.confirmed", Level: "info",
		Meaning: "A session confirmed a plan over MCP, and the change was made. The records of the change itself follow it or came just before",
		Fields: []fieldDef{
			field("action", "add, remove, start, rerun, pause, resume or cancel"),
			field("entry?", "The queue entry that was added or removed"),
		}})
	mcpAsked = define(eventDef{Name: "mcp.asked", Level: "info",
		Meaning: "The MCP assistant answered a session or prepared a plan for it. It changed nothing. Never the request or the answer",
		Fields: []fieldDef{
			field("request_chars", "How many characters the request had"),
			field("calls", "How many calls of the model it took"),
			field("actions", "What the model did, such as look run or plan add"),
			field("outcome", "answer or plan"),
			field("duration_ms", "How long it took"),
		}})
	mcpAskFailed = define(eventDef{Name: "mcp.ask_failed", Level: "warn",
		Meaning: "The MCP assistant could not answer a session. Never the request or the answer",
		Hint:    "Test the model of the use MCP assistant in Settings › LLM models, or choose another. Without one, sessions use the other tools.",
		Fields: []fieldDef{
			field("request_chars", "How many characters the request had"),
			field("calls", "How many calls of the model it took"),
			field("actions", "What the model did, such as look run or bad reply"),
			field("kind", "model_error, timeout, bad_answer, gave_up or internal_error"),
			field("status?", "The HTTP status of the model server, if it answered with an error"),
			field("duration_ms", "How long it took"),
		}})
)
