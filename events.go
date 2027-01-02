package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The registry of everything NightAgent logs. An event is a value here, and
// events.emit takes nothing else, so the code, the tests and docs/EVENTS.md
// cannot drift apart. A new event follows the rules for later features in the
// specification: an area below, a name in the past tense, one level and one
// meaning, a hint for every warn and error, and never a rename.

// eventAreas are the words before the dot. The retired events of the Git
// support keep their old areas, which no new event may use.
var eventAreas = []string{"service", "server", "request", "login", "settings", "run", "step", "prompt", "source", "queue", "project", "history", "report", "model", "harness", "schedule", "log", "session", "chat", "ui", "mcp", "hook"}

// causeFields name the cause of a repeat. Records of a folding event are only
// summed up when these, and run, step, schedule and err, are the same.
var causeFields = []string{"address", "method", "path", "status", "file", "page"}

type fieldDef struct {
	Name, Meaning string
	Optional      bool // left out when it does not apply
	Cause         bool // part of the key for folding
}

type eventDef struct {
	Name, Level, Meaning string
	Hint                 string            // what to do, for every warn and error
	Hints                map[string]string // or by the value of one field: "cause=cutoff" → text
	Fields               []fieldDef
	Folds, Retired       bool
}

// eventList holds every event in the order of definition.
var eventList []*eventDef

// define adds an event to the registry. A warn or error always has err.
func define(d eventDef) *eventDef {
	if (d.Level == "warn" || d.Level == "error") && !d.has("err") {
		d.Fields = append(d.Fields, field("err", "The full error text, at most 2,000 characters"))
	}
	for i, f := range d.Fields {
		for _, cause := range causeFields {
			d.Fields[i].Cause = d.Fields[i].Cause || f.Name == cause
		}
	}
	eventList = append(eventList, &d)
	return &d
}

// field makes a field of an event. A name that ends in ? is optional.
func field(name, meaning string) fieldDef {
	return fieldDef{Name: strings.TrimSuffix(name, "?"), Meaning: meaning, Optional: strings.HasSuffix(name, "?")}
}

func eventNamed(name string) *eventDef {
	for _, d := range eventList {
		if d.Name == name {
			return d
		}
	}
	return nil
}

func (d *eventDef) has(name string) bool {
	for _, f := range d.Fields {
		if f.Name == name {
			return true
		}
	}
	return false
}

// where says which run, step or schedule a record is about. Empty parts do not apply.
type where struct{ Run, Step, Schedule string }

// fields are the data of a record, by the names of the registry.
type fields map[string]any

// record is one line of the log, as section 6.1 of the specification gives it.
// Repeats, Since and Until are only set on a folded record.
type record struct {
	Time     time.Time `json:"time"`
	Level    string    `json:"level"`
	Event    string    `json:"event"`
	Run      string    `json:"run,omitempty"`
	Step     string    `json:"step,omitempty"`
	Schedule string    `json:"schedule,omitempty"`
	Message  string    `json:"message"`
	Src      string    `json:"src"`
	Data     fields    `json:"data,omitempty"`
	Repeats  int       `json:"repeats,omitempty"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	def      *eventDef
}

// foldKey is the same for records that fold into one: the event, run, step,
// schedule, err and the fields that name the cause.
func (d *eventDef) foldKey(at where, f fields) string {
	key := []string{d.Name, at.Run, at.Step, at.Schedule, fieldText(f["err"])}
	for _, item := range d.Fields {
		if item.Cause {
			key = append(key, item.Name+"="+fieldText(f[item.Name]))
		}
	}
	b, _ := json.Marshal(key)
	return string(b)
}

// fieldText is a value of a field as text. An error is its message.
func fieldText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case error:
		return v.Error()
	}
	return fmt.Sprint(value)
}

// 1. Service

var (
	serviceStarted = define(eventDef{Name: "service.started", Level: "info",
		Meaning: `NightAgent is ready. The message keeps today's words "NightAgent … listening on …"`,
		Fields: []fieldDef{
			field("version", "The release of NightAgent"),
			field("mode", "serve for the service, run-now for a run started in a terminal without the service"),
			field("address", "Where the page and the API listen, with the real port. Empty for run-now"),
			field("previous_stop", "How the last stop went: clean, failed, unclean, or none on the first start"),
			field("runs", "The runs found on the share"),
		}})
	serviceStopped = define(eventDef{Name: "service.stopped", Level: "info",
		Meaning: "NightAgent ended in an orderly way. Last record of a clean stop",
		Fields: []fieldDef{
			field("mode", "serve or run-now"),
			field("reason", "signal: it was asked to stop; finished: run-now ended with its run"),
			field("uptime_s", "Seconds since the start"),
		}})
	serviceFailed = define(eventDef{Name: "service.failed", Level: "error",
		Meaning: "NightAgent could not start, or ended because of an error. Then it is the last record instead of service.stopped. Before the lock is held it goes to the journal only",
		Hint:    "Read the error. Under systemd, NightAgent tries to start again every 5 seconds.",
		Fields:  []fieldDef{field("phase", "start: before the service was ready; running: after")}})
	serverProblem = define(eventDef{Name: "server.problem", Level: "error", Folds: true,
		Meaning: "The web server had an internal error, for example a crash in a request",
		Hint:    "This is a bug in NightAgent. Download this range and report it.",
		Fields:  []fieldDef{field("err", "What the web server wrote, cut")}})
	requestFailed = define(eventDef{Name: "request.failed", Level: "error", Folds: true,
		Meaning: "A request of the browser failed because of NightAgent or the share, not because of its input",
		Hint:    "Check the free space and the permissions of the share.",
		Fields: []fieldDef{
			field("method", "The HTTP method"),
			field("path", "The path of the request, without its query"),
			field("status", "The HTTP status of the answer"),
		}})
	requestHandled = define(eventDef{Name: "request.handled", Level: "debug",
		Meaning: "A request was answered. Not for status polling, log reads, live views and static files",
		Fields: []fieldDef{
			field("method", "The HTTP method"),
			field("path", "The path of the request, without its query"),
			field("status", "The HTTP status of the answer"),
			field("duration_ms", "How long the answer took"),
		}})
	loginRefused = define(eventDef{Name: "login.refused", Level: "warn", Folds: true,
		Meaning: `Someone sent a wrong name or password. err is "wrong name or password"`,
		Hint:    "If this was not you, check who can reach NightAgent.",
		Fields:  []fieldDef{field("address", "The address of the browser, without the port")}})
	settingsChanged = define(eventDef{Name: "settings.changed", Level: "info",
		Meaning: "Settings were saved",
		Fields: []fieldDef{
			field("changes", "Each changed setting as key, from and to. Secret values are [hidden]"),
			field("restart_required", "Whether a changed setting needs a restart"),
		}})
	settingsFileMissing = define(eventDef{Name: "settings.file_missing", Level: "warn",
		Meaning: "The settings file does not exist, so NightAgent started with the defaults and has no prompt sources",
		Hint:    "On a new installation, save the settings once. Otherwise check that the configuration folder is mounted, then restart NightAgent.",
		Fields:  []fieldDef{field("path", "Where the settings file should be")}})
	settingsOutputDir = define(eventDef{Name: "settings.output_dir", Level: "warn",
		Meaning: "NightAgent started, but harness.output_dir could not be checked: a symbolic link cannot be followed, or the disk did not answer. Until it is repaired, a new session that is told this folder fails, and one that goes on waits up to 15 minutes for a disk that does not answer",
		Hint:    "Mount the disk or repair the link that the error names, or change the output folder in Settings › Harness. No restart is needed.",
		Fields:  []fieldDef{field("path", "The output folder")}})
	settingsAssistAsked = define(eventDef{Name: "settings.assist_asked", Level: "info",
		Meaning: "The Settings assistant proposed changes to the form. Nothing was saved. Never the request, the instructions or the answer",
		Fields: []fieldDef{
			field("slot", "The use of the LLM models that was called: settings"),
			field("request_chars", "How many characters the request had"),
			field("changes", "How many changes were proposed"),
			field("rejected", "How many proposals were left out because they were refused, unknown, invalid or no change"),
			field("keys", "The settings of the proposed changes, never their values"),
			field("duration_ms", "How long the model took"),
		}})
	settingsAssistFailed = define(eventDef{Name: "settings.assist_failed", Level: "warn",
		Meaning: "The Settings assistant could not give changes. Never the request, the instructions or the answer",
		Hint:    "Choose a model for Settings assistant in Settings › LLM models and test it there, or check that the model answers in JSON.",
		Fields: []fieldDef{
			field("slot", "The use of the LLM models that was called: settings"),
			field("request_chars", "How many characters the request had"),
			field("kind", "model_error, timeout, bad_answer or too_long"),
			field("status?", "The HTTP status of the model server, if it answered"),
		}})
	settingsURLSecret = define(eventDef{Name: "settings.url_secret", Level: "warn",
		Meaning: "A model URL contains credentials. It still works, but API answers hide the user information",
		Hint:    "Move the credentials to the token field for that model.",
		Fields:  []fieldDef{field("settings", "The URL settings that contain credentials")}})
	settingsKeyRemoved = define(eventDef{Name: "settings.key_removed", Level: "warn",
		Meaning: "A setting or a prompt option of an earlier release, such as chains.repo, was found. It is ignored",
		Hint:    "Remove it from the configuration file, the environment or the prompt. The next save from Settings drops it from the file.",
		Fields: []fieldDef{
			field("key", "The removed setting, such as chains.repo, or the prompt option, such as repo"),
			field("source", "file: the configuration file; environment: an environment variable; prompt: the front matter of a prompt"),
			field("name?", "The environment variable or the prompt that sets it"),
		}})
)

// 2. Runs

var (
	runStarted = define(eventDef{Name: "run.started", Level: "info",
		Meaning: "A run was triggered and its prompts are archived",
		Fields: []fieldDef{
			field("trigger", "What started it: schedule, manual, recurring, immediate for one new prompt, or rerun for prompts run again from Runs"),
			field("steps", "How many prompts it has"),
			field("chains", "How many chains it has"),
			field("joins?", "How many steps wait for more than one parent"),
			field("stop_at?", "When no new attempt starts any more, if a stop time is set"),
			field("cutoff_at?", "When steps that wait for a usage limit give up, if a cutoff is set"),
			field("rerun_of?", "For a rerun, the run/step of each prompt it runs again, at most 20"),
		}})
	runNothingToStart = define(eventDef{Name: "run.nothing_to_start", Level: "info",
		Meaning: "A start came due or was asked for, and nothing was scheduled",
		Fields:  []fieldDef{field("trigger", "schedule or manual"), field("waiting?", "Markdown files still waiting while by-name scheduling is off")}})
	runNotStarted = define(eventDef{Name: "run.not_started", Level: "warn",
		Meaning: "A run was triggered and could not start",
		Hints: map[string]string{
			"reason=run_active":     "Wait for the active run or cancel it, then start again.",
			"reason=hours_closed":   "Nothing to do. The prompts start when the working hours hold again.",
			"reason=invalid_prompt": "Fix the prompt that the error names.",
			"reason=error":          "Read the error. Check the free space and the permissions of the share.",
		},
		Fields: []fieldDef{
			field("trigger", "What started it: schedule, manual, recurring, immediate for one new prompt, or rerun for prompts run again from Runs"),
			field("reason", "run_active: another run is working; hours_closed: the working hours closed while the chain collected its prompts; invalid_prompt: a prompt has a mistake; error: the inbox or the share failed"),
			field("file?", "The prompt with the mistake, for invalid_prompt"),
			field("leftover?", "Folders of the failed start that could not be removed"),
		}})
	runFinished = define(eventDef{Name: "run.finished", Level: "info",
		Meaning: "Every step has ended",
		Fields: []fieldDef{
			field("done", "Steps that finished"),
			field("failed", "Steps that failed"),
			field("skipped", "Steps skipped because a step before them was canceled or skipped, or failed while they require success"),
			field("canceled", "Steps that the operator canceled"),
			field("not_started", "Steps that the stop time kept from starting"),
			field("moved?", "Steps that made no attempt before the working hours closed and went on in the chain; records of earlier releases have none"),
			field("duration_s", "Seconds from the start of the run"),
		}})
	runPaused = define(eventDef{Name: "run.paused", Level: "info",
		Meaning: "The operator paused the run"})
	runResumed = define(eventDef{Name: "run.resumed", Level: "info",
		Meaning: "The operator resumed the run"})
	runRecovered = define(eventDef{Name: "run.recovered", Level: "warn",
		Meaning: "After a restart, work that was going on is queued again",
		Hint:    "Nothing to do. The steps continue their sessions.",
		Fields: []fieldDef{
			field("steps?", "The steps that were running and are queued again"),
			field("reports?", "The steps whose report was being made"),
			field("err", "the service stopped during the run"),
		}})
	runStateFailed = define(eventDef{Name: "run.state_failed", Level: "error", Folds: true,
		Meaning: "The state of a run could not be saved. NightAgent starts no more work until it is restarted",
		Hint:    "Free space on the share, then restart NightAgent.",
		Fields:  []fieldDef{field("file", "The run.json that could not be written")}})
	runOverviewFailed = define(eventDef{Name: "run.overview_failed", Level: "warn", Folds: true,
		Meaning: "The overview page of a run could not be made or written",
		Hint:    "Reports and answers are not affected. Check the share.",
		Fields:  []fieldDef{field("file", "The overview page")}})
)

// 3. Steps

// sourceOfStep is in every record of a step, unless its prompt came from the inbox.
var sourceOfStep = field("source?", "The source the prompt came from. Left out for NightAgent's own inbox")

var (
	stepStarted = define(eventDef{Name: "step.started", Level: "info",
		Meaning: "An attempt at a prompt began",
		Fields: []fieldDef{
			field("chain", "The chain of the step"),
			field("attempt", "The number of this attempt, from 1"),
			field("harness", "The harness that runs it"),
			field("model?", "The model asked for, if one is set"),
			field("resuming", "Whether the attempt continues the saved session"),
			field("note?", "Why a new session was needed"),
			field("project?", "The ID of the project that the prompt names, if it names one"),
			field("output_dir?", "The folder for new files that the attempt begins with. It is missing when there is none, and when the start cannot know it: after a restart of NightAgent, for a new session of a step without a folder of its own"),
			sourceOfStep,
		}})
	stepDone = define(eventDef{Name: "step.done", Level: "info",
		Meaning: "The step finished and its answer is saved",
		Fields: []fieldDef{
			field("duration_s", "Seconds from the start of the first attempt"),
			field("attempts", "How many attempts it took"),
			field("waits", "How often it waited for a usage limit"),
			field("commits?", "Commits on the chain branch, with a repository"),
			field("files_changed?", "Files changed on the chain branch, with a repository"),
			field("answer_bytes", "The size of the saved answer"),
			sourceOfStep,
		}})
	stepWaiting = define(eventDef{Name: "step.waiting", Level: "warn",
		Meaning: "A usage limit was hit. The step waits and tries again",
		Hint:    "Nothing to do. It tries again at the time shown.",
		Fields: []fieldDef{
			field("exit_code?", "The exit code of the harness, if it ended"),
			field("waits", "How often it has waited, this time included"),
			field("retry_at", "When it tries again"),
			sourceOfStep,
		}})
	stepFolderWaiting = define(eventDef{Name: "step.folder_waiting", Level: "warn",
		Meaning: "The step goes on with its session, but its output folder does not answer. It is waiting for the folder and looks again every few seconds",
		Hint:    "Check that the disk or the network share is there. Nothing else to do: the step goes on by itself.",
		Fields: []fieldDef{
			field("dir", "The output folder"),
			field("limit_s", "After how many seconds without an answer the step fails"),
			sourceOfStep,
		}})
	stepFolderAnswered = define(eventDef{Name: "step.folder_answered", Level: "info",
		Meaning: "The output folder that the step waited for answers again, so the step goes on with its session",
		Fields: []fieldDef{
			field("waited_s", "Seconds from the start of the wait, with the time the run was paused"),
			sourceOfStep,
		}})
	stepRetrying = define(eventDef{Name: "step.retrying", Level: "warn",
		Meaning: "An attempt failed and another one follows",
		Hint:    "Nothing to do. It tries again at the time shown.",
		Fields: []fieldDef{
			field("phase", "prepare: before the harness ran; run: the harness itself"),
			field("git?", "The Git command that failed"),
			field("exit_code?", "The exit code of the harness, if it ended"),
			field("failures", "Failed attempts so far"),
			field("max_retries", "How many retries are allowed"),
			field("retry_at", "When it tries again"),
			field("last_lines?", "The last lines of the attempt's output, secrets hidden: at most 8 of 300 characters"),
			sourceOfStep,
		}})
	stepFailed = define(eventDef{Name: "step.failed", Level: "error",
		Meaning: "The step ended with an error and is not tried again",
		Hints: map[string]string{
			"cause=attempt":          "Read the last lines, then look at the failed commands of this step.",
			"cause=stop_time":        "Set a later end under Settings › Working hours, then rerun the step.",
			"cause=cutoff":           "The usage limit did not end before the cutoff. Rerun the step later.",
			"cause=result_not_saved": "Free space on the share, then rerun the step.",
		},
		Fields: []fieldDef{
			field("cause", "attempt: the last attempt failed; stop_time: the stop time came; cutoff: the cutoff came during a usage limit; result_not_saved: the answer could not be saved"),
			field("phase?", "prepare, run or save. Left out when the time ended it"),
			field("git?", "The Git command that failed"),
			field("exit_code?", "The exit code of the harness, if it ended"),
			field("attempts", "How many attempts it had"),
			field("waits", "How often it waited for a usage limit"),
			field("duration_s", "Seconds from the start of the first attempt"),
			field("answer_saved", "Whether an answer was saved"),
			field("last_lines?", "The last lines of the attempt's output, secrets hidden: at most 8 of 300 characters"),
			sourceOfStep,
		}})
	stepSkipped = define(eventDef{Name: "step.skipped", Level: "info",
		Meaning: "A step it waits for was canceled or skipped, or failed while this step requires success",
		Fields: []fieldDef{
			field("chain", "The chain of the step"),
			field("because", "The first step before it that failed, was canceled or was skipped. For a step that a step of an earlier run holds, that step: the message names its run"),
			field("reason?", "parent_failed, parent_canceled or parent_skipped: how the step it waits for ended. Records from before requires_success have none"),
			field("requires_success?", "Whether the step runs only if every step it waits for succeeded. Records from before requires_success have none"),
			sourceOfStep,
		}})
	stepNotStarted = define(eventDef{Name: "step.not_started", Level: "warn",
		Meaning: `The stop time came before the first attempt. err is "stop time reached"`,
		Hint:    "Start earlier, or allow more chains at once.",
		Fields: []fieldDef{
			field("chain", "The chain of the step"),
			field("stop_at", "The stop time of the run"),
			sourceOfStep,
		}})
	stepMoved = define(eventDef{Name: "step.moved", Level: "info",
		Meaning: "The step made no attempt before the working hours closed, so it went on in the chain as a prompt of its own and ended in its run",
		Fields: []fieldDef{
			field("chain", "The chain of the step"),
			field("stop_at", "The stop time of the run"),
			field("entry", "The chain entry it goes on as"),
			sourceOfStep,
		}})
	stepCanceled = define(eventDef{Name: "step.canceled", Level: "info",
		Meaning: "The operator canceled the step",
		Fields:  []fieldDef{field("was", "Its state before"), sourceOfStep}})
	stepAnswerNotSaved = define(eventDef{Name: "step.answer_not_saved", Level: "warn",
		Meaning: "The operator canceled the step and its answer could not be saved. The step stays canceled",
		Hint:    "Read err: free space on the share, or correct what stands in place of the answer file.",
		Fields:  []fieldDef{field("file", "The name of the answer file"), sourceOfStep}})
	stepRequeued = define(eventDef{Name: "step.requeued", Level: "info",
		Meaning: "The operator asked for a retry or a rerun. One record per step that runs again",
		Fields: []fieldDef{
			field("action", "retry or rerun"),
			field("leftover?", "Old files of the step that could not be removed"),
			sourceOfStep,
		}})
	stepInterrupted = define(eventDef{Name: "step.interrupted", Level: "warn",
		Meaning: "NightAgent was stopped while the step ran. It runs again after the start",
		Hint:    "Nothing to do. The step continues after the start.",
		Fields:  []fieldDef{field("attempt", "The attempt that was stopped"), sourceOfStep}})
	stepSessionLost = define(eventDef{Name: "step.session_lost", Level: "warn",
		Meaning: "The saved session is gone, or it worked in another folder than the project has now, so the step starts over",
		Hint:    "Usually nothing to do. What the earlier session had in mind is gone, its files are still there. If the folder of the project was replaced, check that it is the right one: those files are in the old folder.",
		Fields:  []fieldDef{field("harness", "The harness that lost the session, or that gets a new one because the folder is another one"), sourceOfStep}})
	stepDiffFailed = define(eventDef{Name: "step.diff_failed", Level: "warn", Retired: true,
		Meaning: "The commits or the diff could not be read or saved. The answer is not affected",
		Hint:    "Look at the branch with Git.",
		Fields:  []fieldDef{field("command", "The Git command that failed, or save for the patch file")}})
	stepLogFailed = define(eventDef{Name: "step.log_failed", Level: "warn",
		Meaning: "Output lines could not be written. Once per attempt, at its end",
		Hint:    "Check the share. The session on the step page is incomplete.",
		Fields: []fieldDef{
			field("file", "The step log"),
			field("lost_lines", "Lines that could not be written"),
			sourceOfStep,
		}})
	stepLogFull = define(eventDef{Name: "step.log_full", Level: "warn",
		Meaning: `The step's log reached its limit for this attempt. err is "limit of 200 MB reached"`,
		Hint:    "Raise the limit in Settings › Activity if you need the rest.",
		Fields:  []fieldDef{field("limit_mb", "The limit for one attempt, in MB"), sourceOfStep}})
)

// 4. Worktrees and Git. NightAgent no longer runs Git, so these events are retired. Old logs still hold them.

var (
	worktreeCreated = define(eventDef{Name: "worktree.created", Level: "info", Retired: true,
		Meaning: "A chain got its own worktree and branch",
		Fields: []fieldDef{
			field("chain", "The chain"),
			field("repo", "The repository"),
			field("branch", "The new branch"),
			field("path", "The new worktree"),
		}})
	worktreeCleaned = define(eventDef{Name: "worktree.cleaned", Level: "info", Retired: true,
		Meaning: "Old worktrees were removed, one record per clean-up",
		Fields:  []fieldDef{field("removed", "How many worktrees were removed")}})
	worktreeKept = define(eventDef{Name: "worktree.kept", Level: "warn", Retired: true,
		Meaning: "Old worktrees could not be removed, one record per clean-up. err is the first error",
		Hint:    "They usually hold uncommitted changes. Look at them, then remove them with Git.",
		Fields: []fieldDef{
			field("count", "How many worktrees could not be removed"),
			field("kept", "Each of them as path, git and err, at most 20"),
		}})
	gitCommand = define(eventDef{Name: "git.command", Level: "debug", Retired: true,
		Meaning: "A Git command ran",
		Fields: []fieldDef{
			field("command", "The first word of the command, such as worktree"),
			field("duration_ms", "How long it took"),
			field("ok", "Whether it succeeded"),
		}})
)

// 5. Prompts

var (
	promptFilesRefused = define(eventDef{Name: "prompt.files_refused", Level: "warn",
		Meaning: "A prompt's files were refused, so the prompt stayed waiting",
		Hint:    "Remove the link or the extra files, or raise files.max_mb or files.max_count.",
		Fields: []fieldDef{
			field("file", "The prompt whose files were refused"), field("why", "too_large, too_many, too_deep, bad_name, link, special, or unreadable"),
			field("path?", "The path inside the prompt's files"), field("limit?", "The limit that was crossed"), field("source?", "The waiting-file source; absent for folders.inbox"),
		}})
	promptContextUnavailable = define(eventDef{Name: "prompt.context_unavailable", Level: "warn",
		Meaning: "The shared context folder, or the one of a project, is unavailable, so prompts start without it",
		Hint:    "Check folders.context, or the context folder of the project, and its permissions.",
		Fields: []fieldDef{
			field("file", "The configured context folder"),
			field("project?", "The ID of the project whose folder it is; absent for folders.context"),
			field("why?", "Why the folder of a project is not given: missing, not_folder, denied, no_answer, moved, outside, own_folder, or bad_path"),
		},
	})
	promptSaved = define(eventDef{Name: "prompt.saved", Level: "info",
		Meaning: "A prompt was created, changed or renamed in the app",
		Fields: []fieldDef{
			field("file", "The name of the prompt"),
			field("source?", "The waiting-file source; absent for folders.inbox"),
			field("was?", "Its old name, after a rename"),
			field("created", "Whether the prompt is new"),
			field("bytes", "Its size"),
		}})
	promptDeleted = define(eventDef{Name: "prompt.deleted", Level: "info",
		Meaning: "A prompt was deleted in the app; or, with a run, a start removed the original of a prompt whose copy that earlier run had, and did not run it again",
		Fields:  []fieldDef{field("file", "The name of the prompt"), field("source?", "The waiting-file source; absent for folders.inbox")}})
	promptReordered = define(eventDef{Name: "prompt.reordered", Level: "info",
		Meaning: "Two prompts changed places",
		Fields: []fieldDef{
			field("first", "The first prompt, by its name before"),
			field("second", "The second prompt, by its name before"),
			field("source?", "The waiting-file source; absent for folders.inbox"),
		}})
	promptSaveFailed = define(eventDef{Name: "prompt.save_failed", Level: "error",
		Meaning: "A prompt or its files could not be written, renamed or removed",
		Hint:    "Check the permissions and free space of the inbox folder.",
		Fields: []fieldDef{
			field("file", "The name of the prompt"),
			field("action", "save, rename, delete, reorder or files"),
			field("source?", "The waiting-file source; absent for folders.inbox"),
		}})
	promptKept = define(eventDef{Name: "prompt.kept", Level: "warn",
		Meaning: "A taken prompt stayed in its source; a changed prompt runs next time, while another exact object is held and its removal is retried",
		Hint:    "For a changed prompt, check whether the edit should run. For set_aside, look at the file in the folder that err names. For another cause, check source access: a prompt that ran does not run again, and one that did not run goes back to its source and can run. For being_written, do nothing: the next start takes the prompt.",
		Fields: []fieldDef{
			field("file", "The name of the prompt"),
			field("why", "changed: it or its files changed after the run took them; unreadable: it could not be read again; not_removed: it could not be removed; unreachable: its source could not be reached; claim_kept: its claim could not be released; claim_unknown: the connection was lost while it was claimed, so it may still be claimed; set_aside: the next start moved the claimed file of an earlier one to .nightagent/replaced, because it may have changed after its run or a new prompt has its name; being_written: the start did not take it, because it or a prompt of its chain was written to just before, and it changed again or could not be watched and claimed in time; read_refused: the start did not take it, because the server did not let it read this prompt or one of its chain after the claim, so it is in its source again"),
			field("source?", "The waiting-file source; absent for folders.inbox"),
		}})
	promptOutputNoteFailed = define(eventDef{Name: "prompt.output_note_failed", Level: "warn",
		Meaning: "The file of harness.output_note cannot be used, so the built-in output note is used",
		Hint:    "Check the file and its permissions. The built-in text is used until then.",
		Fields:  []fieldDef{field("file", "The path of the file")},
	})
)

// 6. Reports and the model. chat.answered and chat.failed come with the Activity page.

var (
	reportReady = define(eventDef{Name: "report.ready", Level: "info",
		Meaning: "A report was written",
		Fields: []fieldDef{
			field("duration_s", "Seconds the report took"),
			field("calls", "Calls to the model server"),
			field("prompt_tokens?", "Tokens sent, as the server counted them"),
			field("completion_tokens?", "Tokens of the answers, as the server counted them"),
			field("model", "The model used for Report generation"),
			field("estimated_tokens", "Whether lengths were estimated, because the server has no /tokenize"),
		}})
	reportFailed = define(eventDef{Name: "report.failed", Level: "warn", Folds: true,
		Meaning: "A report failed and is tried again later",
		Hint:    "Test the Report generation connection in Settings › LLM models.",
		Fields: []fieldDef{
			field("retry_at", "When it is tried again"),
			field("calls", "Calls to the model server"),
			field("status?", "The HTTP status of the model server, if it answered"),
		}})
	reportIncomplete = define(eventDef{Name: "report.incomplete", Level: "warn",
		Meaning: "A report was written, but not from everything. err says what is missing. Comes together with report.ready",
		Hint:    "Open the answer on the step page. Regenerate the report if the cause is gone.",
		Fields:  []fieldDef{field("missing", "What the report lacks: answer, session, session_cut, session_removed or summary")}})
	reportRequeued = define(eventDef{Name: "report.requeued", Level: "info",
		Meaning: "The operator asked for a new report"})
	modelCalled = define(eventDef{Name: "model.called", Level: "debug",
		Meaning: "One call to the model server",
		Fields: []fieldDef{
			field("endpoint", "The path that was called, such as /v1/chat/completions"),
			field("status?", "The HTTP status, if the server answered"),
			field("duration_ms", "How long the call took"),
			field("prompt_tokens?", "Tokens sent, as the server counted them"),
			field("completion_tokens?", "Tokens of the answer, as the server counted them"),
			field("purpose", "report, chat, settings, mcp or test"),
		}})
	modelTestPassed = define(eventDef{Name: "model.test_passed", Level: "info",
		Meaning: "The connection test of the model worked",
		Fields: []fieldDef{
			field("model", "The model that was tested"),
			field("duration_ms", "How long the test took"),
		}})
	modelTestFailed = define(eventDef{Name: "model.test_failed", Level: "warn",
		Meaning: "The connection test of the model failed",
		Hint:    "Test the connection in Settings › LLM models after checking its URL, token and model ID.",
		Fields: []fieldDef{
			field("model", "The model that was tested"),
			field("status?", "The HTTP status, if the server answered"),
			field("duration_ms", "How long the test took"),
		}})
	harnessTestPassed = define(eventDef{Name: "harness.test_passed", Level: "info",
		Meaning: "The test of the harness worked",
		Fields: []fieldDef{
			field("harness", "The harness"),
			field("duration_ms", "How long the test took"),
		}})
	harnessTestFailed = define(eventDef{Name: "harness.test_failed", Level: "warn",
		Meaning: "The test of the harness failed",
		Hint:    "Run the command as the service account on the VM.",
		Fields: []fieldDef{
			field("harness", "The harness"),
			field("exit_code?", "Its exit code, if it ended"),
			field("last_lines?", "The last lines of its output, secrets hidden: at most 8 of 300 characters"),
			field("duration_ms", "How long the test took"),
		}})
)

// 7. Schedules

var (
	scheduleTriggered = define(eventDef{Name: "schedule.triggered", Level: "info",
		Meaning: "A start comes due: of the chain, inside the working hours, or of a schedule. Written before the run is made, so it has no run. One of run.started, run.nothing_to_start or run.not_started follows. A start of the chain that failed is tried again without this record",
		Fields: []fieldDef{
			field("kind", "nightly for the chain, or recurring"),
			field("due_at", "When it was due: for the first start of the working hours, their opening"),
			field("late_s", "Seconds between the due time and the start"),
			field("revision?", "The version of the schedule"),
		}})
	scheduleWaiting = define(eventDef{Name: "schedule.waiting", Level: "info",
		Meaning: "A schedule came due, but another run is working. It starts after that. One record per date",
		Fields: []fieldDef{
			field("due_at", "When it was due"),
			field("active_run", "The run it waits for"),
		}})
	scheduleMissed = define(eventDef{Name: "schedule.missed", Level: "warn",
		Meaning: `NightAgent was not running in any part of the last working hours, so nothing started in them. What waits starts in the next ones. err is "NightAgent was not running from 17:00 to 07:30"`,
		Hint:    "Use Run now if the work cannot wait for the next working hours. Then look why NightAgent was off: the records before this one say how it stopped.",
		Fields: []fieldDef{
			field("due_at", "When the working hours that were missed opened, the newest ones if several were"),
			field("last_record_at", "The time of the last record before this start"),
		}})
	scheduleSkipped = define(eventDef{Name: "schedule.skipped", Level: "info",
		Meaning: "A date passed while the previous run of the same schedule was still working",
		Fields: []fieldDef{
			field("due_at", "The date that was left out"),
			field("previous_run", "The run that was still working"),
		}})
	scheduleEvaluated = define(eventDef{Name: "schedule.evaluated", Level: "info",
		Meaning: "An eval happened: the script of a schedule ran and gave its next date",
		Fields: []fieldDef{
			field("for", "next_run: its next date; save: a change that is being saved"),
			field("next_at", "The date that the script gave"),
			field("duration_ms", "How long the script ran"),
			field("revision", "The version of the schedule"),
			field("used", "false: the schedule was changed meanwhile, so the date is not used"),
		}})
	scheduleEvalFailed = define(eventDef{Name: "schedule.eval_failed", Level: "error",
		Meaning: "The next date could not be worked out",
		Hints: map[string]string{
			"code=script_timeout":      "The script did not finish in time. Make it simpler, then save it again.",
			"code=script_limit":        "The script used more memory than it may. Make it simpler, then save it again.",
			"code=script_error":        "The script threw an error. Fix it on the Schedules page, then save it again.",
			"code=script_syntax":       "The script has a syntax error. Fix the line that the error names.",
			"code=script_output":       "The last line the script prints must be one date and time with an offset after AFTER, such as 2026-12-18T08:00:00Z.",
			"code=no_occurrence":       "The rule never matches a date. Change it on the Schedules page.",
			"code=runtime_unavailable": "Node.js could not start. Check that the service account can run it (the installer adds one when the host has none), then restart NightAgent.",
			"code=calculation_failed":  "Calculate the schedule again on the Schedules page.",
		},
		Fields: []fieldDef{
			field("for", "next_run: its next date; save: a change that is being saved"),
			field("effect", "blocked: the schedule does not run until it is changed or calculated again; save_refused: the old version stays in use"),
			field("code", "script_timeout, script_limit, script_error, script_syntax, script_output, no_occurrence, runtime_unavailable or calculation_failed"),
			field("type", "The type of the schedule, such as script or cron"),
			field("revision", "The version of the schedule"),
			field("duration_ms?", "How long the script ran, if it ran"),
		}})
	scheduleChanged = define(eventDef{Name: "schedule.changed", Level: "info",
		Meaning: "A new version of a schedule is in use, from the app or the folder, or it is calculated again",
		Fields: []fieldDef{
			field("change", "added, edited, enabled, disabled, removed or recalculated"),
			field("revision", "The version now in use"),
			field("type", "The type of the schedule"),
		}})
	scheduleInvalid = define(eventDef{Name: "schedule.invalid", Level: "warn",
		Meaning: "A schedule in the folder cannot be used",
		Hint:    "Open the schedule and fix what the message names.",
		Fields: []fieldDef{
			field("code", "What is wrong, as the Schedules page names it"),
			field("file?", "The file with the problem"),
		}})
	scheduleSaveFailed = define(eventDef{Name: "schedule.save_failed", Level: "error",
		Meaning: "A schedule could not be saved",
		Hint:    "Check the free space and permissions of the scheduled folder, then load the schedule again."})
	scheduleSaveUnfinished = define(eventDef{Name: "schedule.save_unfinished", Level: "warn",
		Meaning: "An interrupted save could not be finished or cleaned up",
		Hint:    "Keep what you need from the folder it names, then remove that folder.",
		Fields:  []fieldDef{field("folder", "The folder of the interrupted save")}})
	scheduleStateRepaired = define(eventDef{Name: "schedule.state_repaired", Level: "warn",
		Meaning: `After a crash, the saved state of a schedule did not know its last run and was corrected. err is "the state was older than the last run"`,
		Hint:    "Nothing to do. The run is not repeated.",
		Fields:  []fieldDef{field("last_run", "The run that the state did not know")}})
	scheduleStateDamaged = define(eventDef{Name: "schedule.state_damaged", Level: "error",
		Meaning: "The saved state of a schedule cannot be read, so it does not run",
		Hint:    "Restore or remove the file, then restart NightAgent.",
		Fields:  []fieldDef{field("file", "The state file")}})
	scheduleStateFailed = define(eventDef{Name: "schedule.state_failed", Level: "error", Folds: true,
		Meaning: "NightAgent could not read or write when the working hours last started",
		Hint:    "Check the free space and permissions of the results folder. Starts are not affected while NightAgent keeps running.",
		Fields:  []fieldDef{field("file", "The file that remembers the first start of the working hours")}})
	scheduleSuspended = define(eventDef{Name: "schedule.suspended", Level: "error",
		Meaning: "No schedule starts until the folder or its state works again",
		Hint:    "Check that the scheduled folder is mounted and can be read and written. It goes on by itself. If it does not, restart NightAgent.",
		Fields:  []fieldDef{field("reason", "folder: it cannot be read, or another folder is in its place; state: a state cannot be saved; run: a run could not be made")}})
	scheduleResumed = define(eventDef{Name: "schedule.resumed", Level: "info",
		Meaning: "Schedules start again",
		Fields:  []fieldDef{field("suspended_s", "Seconds they were suspended")}})
	scheduleMissing = define(eventDef{Name: "schedule.missing", Level: "error",
		Meaning: "A start found none of the schedules that NightAgent knew, as when a share is not mounted. They are kept and do not run",
		Hint:    "Check that the folder of the schedules is mounted. They go on when it is there. If you removed all schedules yourself, add one, then restart NightAgent.",
		Fields:  []fieldDef{field("schedules", "How many known schedules are missing. 0 when only the mark of an earlier start says so")}})
	scheduleUnavailable = define(eventDef{Name: "schedule.unavailable", Level: "error",
		Meaning: "Schedules are off for this start of the service. The inbox works",
		Hint:    "Read the error, then restart NightAgent."})
)

// 8. The log itself

var (
	logRemoved = define(eventDef{Name: "log.removed", Level: "info",
		Meaning: "Old log files or step logs were removed, one record per round and kind",
		Fields: []fieldDef{
			field("kind", "records: NightAgent's own files; sessions: the output of steps"),
			field("files", "How many files were removed"),
			field("bytes", "Their size together"),
			field("because", `age or size, or "age, size" when a round removed files for both`),
		}})
	logRemoveFailed = define(eventDef{Name: "log.remove_failed", Level: "warn",
		Meaning: "Old files could not be removed, one record per round and kind. err is the first error",
		Hint:    "Check the free space and permissions of the log folder.",
		Fields: []fieldDef{
			field("kind", "records or sessions"),
			field("files", "How many files could not be removed"),
			field("paths", "At most 5 of them"),
		}})
	logWriteFailed = define(eventDef{Name: "log.write_failed", Level: "error",
		Meaning: "The log cannot be written. Only in the journal and on the Activity page",
		Hint:    "Check the free space and permissions of the log folder.",
		Fields:  []fieldDef{field("file", "The log file")}})
	logWriteResumed = define(eventDef{Name: "log.write_resumed", Level: "warn",
		Meaning: "The log can be written again. err is the earlier error. Written at every level, like service.*, because it marks a gap in the files",
		Hint:    "The missing records are in the system journal.",
		Fields: []fieldDef{
			field("missed", "Records that went to the journal only"),
			field("since_at", "When writing began to fail"),
		}})
)
