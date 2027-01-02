package main

// The events of the projects. A description, a context or a path is never
// logged by created, changed or removed, and a token by none.
var (
	projectCreated = define(eventDef{Name: "project.created", Level: "info",
		Meaning: "A project was added and saved",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("name", "The name of the project"), field("kind", "Where its folder came from: folder, empty or clone"),
			field("managed", "Whether NightAgent made the folder"), field("temporary_days?", "How many days without activity a temporary project has"),
			field("duration_ms", "How long the add took"),
		}})
	projectCreateFailed = define(eventDef{Name: "project.create_failed", Level: "warn",
		Meaning: "NightAgent could not make the folder of a new project, or stopped before it was finished. The project is in the list as failed, and no prompt can use it",
		Hint:    "Read err and correct the projects folder. Then press Try again, or remove the project.",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("kind", "Where its folder was to come from: empty"),
			field("stage", "Where it failed: root (the projects folder cannot be used), no_answer (the disk did not answer in time), staging, token, work, context, rename or sync (the parts of the folder, in this order), check (the finished folder is not the right one) or start (NightAgent stopped during the create, and the next start could not finish it)"),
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
	projectExpiring = define(eventDef{Name: "project.expiring", Level: "info",
		Meaning: "A warning of a temporary project began, because nobody worked in it for a while. It is written once for each warning. After the end and a whole warning the folder goes to the trash. It can be restored from there until its days in the trash are over, and then it is deleted for good",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("expires_at", "When its days without activity end"),
			field("trash_at", "The earliest time at which its folder goes to the trash"),
			field("bytes", "The size of the files in its folders"), field("files", "How many files they have"),
		}})
	projectMeasureFailed = define(eventDef{Name: "project.measure_failed", Level: "warn",
		Meaning: "The files of a temporary project could not be measured, so no new warning begins and the last size stays. It is written once for each try, which comes once a day. When the time of the project is over the service looks each hour, and project.held has the reason",
		Hint:    "Read why. time: check that the disk answers, or move files out of the project. replaced: bring back the folder that NightAgent made. unreadable: read err and correct the permissions or the disk.",
		Fields: []fieldDef{
			field("project", "The ID of the project"),
			field("why", "time (it took more than 60 seconds, or an earlier look at the folder still hangs), replaced (the folder is gone, or is not the one that NightAgent made for the project) or unreadable (anything else, see err)"),
		}})
	projectHeldBy = define(eventDef{Name: "project.held", Level: "info",
		Meaning: "The time of a temporary project is over, a whole warning has passed, and something keeps the project. The service looks once an hour. It writes one event for each reason when it finds it, and another one when the reason went away and came back, or when the time of the project is over anew. Without a reason the folder goes to the trash. It is also written when the service ends a move that the user began and the folder could not go, and when the days in the trash are over and something keeps the folder there. Without a reason that folder is deleted for good",
		Fields: []fieldDef{
			field("project", "The ID of the project"),
			field("why", "mark (the projects folder cannot be used, or its mark is not the one of the list), replaced (the folder is gone, is not the one that NightAgent made for the project, or is not in the projects folder of the settings), unreadable (something in the folder, or the list of mounted disks, could not be read), time (the look at the folder took more than 60 seconds, or an earlier one still hangs), mounted (another disk or folder is mounted in the folder), git (there is a git repository in it, which NightAgent does not check yet), in_use (an unfinished run, a prompt of the chain or a schedule uses it, also a schedule that is off), unknown (NightAgent cannot know whether something uses it), busy (a download, a push or a clone works in it), changed (the folder was not the same after its move to the trash, so it went back), not_moved (the folder could not be moved), name_taken (the folder was not the same after its move, and it stays in the trash because something else has its old name), touched (something in the folder changed while it was in the trash, so it is not deleted by itself), or not_managed, not_temporary or machine (the list of projects does not say any more that NightAgent made the folder in the trash on this machine and may delete it)"),
			field("problem?", "What could not be read or was not as it must be: for mark, replaced, unreadable, time, unknown, changed, not_moved and name_taken"),
		}})
	projectTrashed = define(eventDef{Name: "project.trashed", Level: "info",
		Meaning: "The folder of a project was moved to the folder .trash in the projects folder, and checked there again. No prompt can use the project until it is restored. After its days in the trash the folder is deleted for good",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("bytes", "The size of its files"), field("files", "How many files it has"),
			field("why", "expired (the time of a temporary project was over) or user (the user moved it there)"),
			field("delete_at", "The earliest time at which it is deleted for good. Time in which NightAgent was off moves it"),
		}})
	projectRestored = define(eventDef{Name: "project.restored", Level: "info",
		Meaning: "The folder of a project came back from the trash. The days of a temporary project start again",
		Fields:  []fieldDef{field("project", "The ID of the project")}})
	projectFilesDeleted = define(eventDef{Name: "project.deleted", Level: "info",
		Meaning: "The folder of a project was deleted for good after its days in the trash. The project is removed from the list, and its history, answers and reports stay",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("name", "The name of the project"),
			field("bytes", "The size that its files had"), field("files", "How many files it had"),
			field("why", "grace_over (the days in the trash were over)"), field("last_activity", "When somebody or something last worked in the project"),
		}})
	projectKept = define(eventDef{Name: "project.kept", Level: "info",
		Meaning: "A temporary project became one that stays",
		Fields:  []fieldDef{field("project", "The ID of the project"), field("was_expiring", "Whether a warning stood")}})
	projectDeleteFailed = define(eventDef{Name: "project.delete_failed", Level: "warn",
		Meaning: "The folder of a project could not be moved to the trash, or a move to or from the trash, or the deletion from the trash, began and could not be ended. After a deletion began a part of the files may be gone. The message says whether the service tries again within the hour: it does not for a move that the user asked for and that did not begin. A reason that stops a deletion is written once",
		Hint:    "Check the permissions of the projects folder and of the folder in path, and read err.",
		Fields: []fieldDef{
			field("project", "The ID of the project"), field("path", "The folder of the project outside the trash, or its folder in the trash for a deletion"),
			field("stage", "Where it stopped: move (the folder did not go), root (the projects folder cannot be used), look (it is not known where the folder is, or whether it is still the same), back (the folder could not go back), delete (something in the folder could not be deleted), sync (the disk did not confirm the move or the deletion) or save (the list of projects could not be saved)"),
		}})
	projectUnavailable = define(eventDef{Name: "project.unavailable", Level: "warn",
		Meaning: "A prompt names a project that cannot be used, so its attempt ended before the harness started and is not tried again. It never works in another folder",
		Hint:    "Bring the folder back or change the project, then press Retry.",
		Fields: []fieldDef{
			field("project", "The ID of the project"),
			field("why", "list_unreadable, unknown, removed, trashed, not_ready, machine (its folder is on another machine), ssh (the harness runs on another machine through nightagent-ssh), no_answer, missing, not_folder, denied (NightAgent may not open the folder, or could not check that it is the one that it made), moved (the path leads to another folder now), own_folder (NightAgent uses the folder itself), replaced (the folder is not the one that NightAgent made for the project) or outside (the workdir leads out of the project)"),
			field("path?", "The folder of the project, or the workdir in it"),
		}})
	projectSaveFailed = define(eventDef{Name: "project.save_failed", Level: "error",
		Meaning: "A change of the projects could not be saved, so no project changes until NightAgent is restarted",
		Hint:    "Check the free space and permissions of the results folder, then restart NightAgent.",
		Fields:  []fieldDef{field("file", "The projects.json file"), field("action", "add, change, remove, retry, trash, restore, keep, delete, start when a start finished what the last stop cut short, sweep when the hourly look at the temporary projects and the trash was to be saved, or run when the time of the last run of a project was to be saved")}})
	projectStateFailed = define(eventDef{Name: "project.state_failed", Level: "error",
		Meaning: "The saved projects could not be loaded or were invalid, so no project changes",
		Hint:    "Fix the file and restart. Until then no project changes and nothing is deleted.",
		Fields:  []fieldDef{field("file", "The projects.json file")}})
)
