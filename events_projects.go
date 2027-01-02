package main

// The events of the projects. A description, a context or a path is never
// logged by created, changed or removed.
var (
	projectCreated = define(eventDef{Name: "project.created", Level: "info",
		Meaning: "A project was added and saved",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("name", "The name of the project"), field("kind", "Where its folder came from: folder, empty or clone"),
			field("managed", "Whether NightAgent made the folder"), field("temporary_days?", "After how many days a temporary project is deleted"),
			field("duration_ms", "How long the add took"),
		}})
	projectChanged = define(eventDef{Name: "project.changed", Level: "info",
		Meaning: "A project was changed and saved. The fields name what changed, without the values; only the message has the name of the project",
		Fields: []fieldDef{
			field("project", "The ID of the project"),
			field("changes", "The properties that changed: name, path, description, context, decisions, defaults, one_at_a_time or temporary"),
		}})
	projectRemoved = define(eventDef{Name: "project.removed", Level: "info",
		Meaning: "A project was removed from the list. Its ID is not used again",
		Fields:  []fieldDef{field("project", "The ID of the project"), field("name", "The name of the project"), field("files_kept", "Whether its folder was left as it is")}})
	projectUnavailable = define(eventDef{Name: "project.unavailable", Level: "warn",
		Meaning: "A prompt names a project that cannot be used, so its attempt ended before the harness started and is not tried again. It never works in another folder",
		Hint:    "Bring the folder back or change the project, then press Retry.",
		Fields: []fieldDef{
			field("project", "The ID of the project"),
			field("why", "list_unreadable, unknown, removed, trashed, not_ready, machine (its folder is on another machine), ssh (the harness runs on another machine through nightagent-ssh), no_answer, missing, not_folder, denied, moved (the path leads to another folder now), own_folder (NightAgent uses the folder itself) or outside (the workdir leads out of the project)"),
			field("path?", "The folder of the project, or the workdir in it"),
		}})
	projectSaveFailed = define(eventDef{Name: "project.save_failed", Level: "error",
		Meaning: "A change of the projects could not be saved, so no project changes until NightAgent is restarted",
		Hint:    "Check the free space and permissions of the results folder, then restart NightAgent.",
		Fields:  []fieldDef{field("file", "The projects.json file"), field("action", "add, change, remove, or run when the time of the last run of a project was to be saved")}})
	projectStateFailed = define(eventDef{Name: "project.state_failed", Level: "error",
		Meaning: "The saved projects could not be loaded or were invalid, so no project changes",
		Hint:    "Fix the file and restart. Until then no project changes and nothing is deleted.",
		Fields:  []fieldDef{field("file", "The projects.json file")}})
)
