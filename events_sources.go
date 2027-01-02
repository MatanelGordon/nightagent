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
	sourcePublishFailed = define(eventDef{Name: "source.publish_failed", Level: "warn", Folds: true,
		Meaning: "A step's outputs could not be copied to its source and are queued for another try",
		Hint:    "Check the source's output access and free space; NightAgent retries, and gives up after 100 failed tries or 4 days of trying.",
		Fields: []fieldDef{
			{Name: "source", Meaning: "The source ID", Cause: true}, field("retry_at", "When the next copy is due"),
			field("tries", "Failed copy attempts"), field("duration_ms", "Milliseconds spent copying outputs"),
		}})
	sourcePublishGaveUp = define(eventDef{Name: "source.gave_up", Level: "error", Folds: true,
		Meaning: "A step's outputs could not be copied to its source after too many tries or too long, and NightAgent stopped trying",
		Hint:    "Fix the source's output access, space or network, then switch the source on if it is off and use Copy now on the step; a changed connection of the source or a restart also tries again.",
		Fields: []fieldDef{
			{Name: "source", Meaning: "The source ID", Cause: true}, field("tries", "Failed copy attempts"),
			field("first_failed_at", "The first of these failures, moved on by the time in which nothing was tried"), field("duration_ms", "Milliseconds spent on the last try"),
		}})
	sourcePublished = define(eventDef{Name: "source.published", Level: "debug",
		Meaning: "A step's outputs were copied to its source",
		Fields: []fieldDef{
			field("source", "The source ID"), field("files", "Regular files copied"),
			field("duration_ms", "Milliseconds spent copying outputs"),
		}})
)
