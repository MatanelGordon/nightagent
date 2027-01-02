package main

var (
	mcpConfirmed = define(eventDef{Name: "mcp.confirmed", Level: "info",
		Meaning: "A session confirmed a plan over MCP, and the change was made. The records of the change itself follow it or came just before",
		Fields: []fieldDef{
			field("action", "add, remove, start, rerun, pause, resume or cancel"),
			field("entry?", "The entry of the chain that was added or removed"),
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
	hookDelivered = define(eventDef{Name: "hook.delivered", Level: "info",
		Meaning: "A hook of Settings › Connect an AI was told of an event: its command ended well, or its address answered with a 2xx status",
		Fields: []fieldDef{
			field("hook", "The ID of the hook"),
			field("type", "command or webhook"),
			field("for", "The event, by its MCP name such as step_finished"),
			field("test?", "true for a test from the page"),
			field("status?", "The HTTP status of the address"),
			field("duration_ms", "How long it took"),
		}})
	hookFailed = define(eventDef{Name: "hook.failed", Level: "warn",
		Meaning: "A hook could not be told of an event. There is no second try. Never the command or the address",
		Hint:    "Use Test on Settings › Connect an AI. A command needs its full path and mcp.hook_commands.",
		Fields: []fieldDef{
			field("hook", "The ID of the hook"),
			field("type", "command or webhook"),
			field("for", "The event, by its MCP name such as step_finished"),
			field("test?", "true for a test from the page"),
			field("kind", "timeout, unreachable, http_status, exit_status, not_started, commands_off, bad_argument, rate_limit or too_many"),
			field("status?", "The HTTP status of the address"),
			field("duration_ms", "How long it took"),
		}})
)
