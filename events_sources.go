package main

var (
	sourceCollected = define(eventDef{Name: "source.collected", Level: "info",
		Meaning: "A by-name source was read and its runnable prompts were taken for this start",
		Fields: []fieldDef{
			field("source", "The source ID"), field("taken", "The runnable prompts taken"),
			field("held", "The prompts held by another NightAgent"), field("duration_ms", "Milliseconds spent collecting the source"),
		}})
	sourceSkipped = define(eventDef{Name: "source.skipped", Level: "warn",
		Meaning: "A by-name source was skipped, while the start continued with other sources",
		Hint:    "Check the source status and its waiting prompt, then start another run.",
		Fields: []fieldDef{
			field("source", "The source ID"), field("reason", "unavailable, timeout, invalid_prompt, too_many, or name_clash"),
			field("file?", "The invalid prompt, when one caused the skip"), field("duration_ms", "Milliseconds spent before the source was skipped"),
		}})
)
