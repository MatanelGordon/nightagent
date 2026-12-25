package main

var mcpConfirmed = define(eventDef{Name: "mcp.confirmed", Level: "info",
	Meaning: "A session confirmed a plan over MCP, and the change was made. The records of the change itself follow it or came just before",
	Fields: []fieldDef{
		field("action", "add, remove, start, rerun, pause, resume or cancel"),
		field("entry?", "The queue entry that was added or removed"),
	}})
