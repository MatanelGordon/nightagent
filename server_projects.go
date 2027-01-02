package main

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"time"
)

// projectItem is a project as it is stored, with what is computed for each
// answer.
type projectItem struct {
	project
	// NoBox hides the box of the project, whose token no answer has: JSON takes
	// the key that is less deep, and this one is always left out.
	NoBox *struct{} `json:"box,omitempty"`
	// NoClock hides the clock in the same way. Status says what it comes to.
	NoClock *struct{} `json:"clock,omitempty"`
	// NoTrash hides what is known of the folder in the trash, as NoClock does.
	NoTrash *struct{}     `json:"trash,omitempty"`
	Status  projectStatus `json:"status"`
}

type projectStatus struct {
	Folder string `json:"folder"`           // ok, missing, unreadable, replaced or unchecked
	Branch string `json:"branch,omitempty"` // of a folder with a .git folder
	// InUse is what uses the project. The answer to an add leaves it out.
	InUse *projectUse `json:"in_use,omitempty"`
	projectCountdown
}

// projectCountdown is what status says of a temporary project, and of one in the
// trash, without a look at the disk. Any other project has none of it.
type projectCountdown struct {
	Bytes        *int64     `json:"bytes,omitempty"` // 0 is a size, so it is there once it was measured
	MeasuredAt   *time.Time `json:"measured_at,omitempty"`
	LastActivity *time.Time `json:"last_activity,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	TrashAt      *time.Time `json:"trash_at,omitempty"` // the earliest time
	Warned       *bool      `json:"warned,omitempty"`
	Held         []string   `json:"held,omitempty"` // full sentences
	TrashedAt    *time.Time `json:"trashed_at,omitempty"`
	DeleteAt     *time.Time `json:"delete_at,omitempty"` // the earliest time at which it is deleted for good
}

// trashCountdown is the countdown of a project in the trash. One that waits for a
// decision is not deleted by itself, and one whose deletion began has no later time.
func (p project) trashCountdown(trashDays int) projectCountdown {
	count := projectCountdown{TrashedAt: &p.Trash.At, Bytes: &p.Trash.Bytes, Held: p.heldInTrashNow()}
	switch {
	case p.State == projectDeleting:
	case p.Trash.Stays:
		count.Held = []string{p.heldSentence(heldNameTaken)}
	default:
		at := p.deleteAt(trashDays)
		count.DeleteAt = &at
	}
	return count
}

// deleteAt is when a project in the trash can be deleted at the earliest. Time in which
// NightAgent was off moves it.
func (p project) deleteAt(trashDays int) time.Time {
	return p.Trash.counted(projectNow(), trashDays).Due
}

// countdown is the countdown of a temporary project at now.
func (p project) countdown(now time.Time, warnDays int) projectCountdown {
	end := p.end(now, warnDays)
	warned := p.standing(end, now, warnDays) != nil
	count := projectCountdown{Warned: &warned}
	if end.ahead {
		count.Held = append(count.Held, p.aheadHeld(end.raw))
	} else {
		trash := p.trashAt(end, now, warnDays)
		count.LastActivity, count.ExpiresAt, count.TrashAt = &end.last, &end.expires, &trash
	}
	if clock := p.Clock; clock != nil {
		if clock.MeasuredAt != nil {
			count.Bytes, count.MeasuredAt = &clock.Bytes, clock.MeasuredAt
		}
		if clock.failed() {
			count.Held = append(count.Held, p.failedHeld())
		}
		if p.ended(now, warnDays) {
			count.Held = append(count.Held, p.storedHeld()...)
		}
	}
	if looked := p.lookedAt(); now.Sub(looked) > 2*clockDay {
		count.Held = append(count.Held, "NightAgent has not looked at this project since "+heldTime(looked)+", so no new warning begins. Look in the service log for an error of the queue or the schedules, correct it, and restart NightAgent.")
	}
	return count
}

// lookedAt is when a sweep last measured the project or tried to, which it does
// once a day. Before the first one it is when the project was made or changed.
func (p project) lookedAt() time.Time {
	switch {
	case p.Clock != nil:
		return p.Clock.TriedAt
	case p.Edited.After(p.Created):
		return p.Edited
	}
	return p.Created
}

// failedHeld says why the last measurement failed, and what to do.
func (p project) failedHeld() string {
	at, box := heldTime(p.Clock.TriedAt), filepath.Dir(p.Path)
	what, then := "NightAgent could not read the whole folder of this project at "+at, "Check that the folder "+box+" is there and that NightAgent may read everything in it."
	switch p.Clock.Why {
	case "time":
		what, then = "The look at the files of this project at "+at+" took too long", "Check that the disk of the folder "+box+" answers, or move files that the project does not need out of it."
	case "replaced":
		what, then = "The folder "+box+" was gone at "+at+", or it was not the one that NightAgent made for this project", "Bring the right folder back."
	}
	return what + ", so no new warning begins. " + then + " NightAgent tries again at least once a day."
}

// storedHeld has a sentence for each word of the last look for what holds the
// project. A word that failedHeld tells already, or that only a later release knows,
// has none.
func (p project) storedHeld() []string {
	told := ""
	if p.Clock.failed() {
		told = cmp.Or(p.Clock.Why, heldUnreadable) // as failedHeld reads it
	}
	var sentences []string
	for _, word := range p.Clock.Held {
		if sentence := p.heldSentence(word); sentence != "" && word != told {
			sentences = append(sentences, sentence)
		}
	}
	return sentences
}

// heldSentence says what held the project at the last look, and what to do, or ""
// for a word that no sweep stores. It is read some time after that look.
func (p project) heldSentence(word string) string {
	box := filepath.Dir(p.Path)
	switch {
	case word == heldNameTaken:
		return "The folder of this project is at " + p.trashPath() + ". It was not the same after its move to the trash, and it could not go back because something else was at " + box + " by then. NightAgent does not delete it by itself. Move away what is at " + box + ", then restore the project."
	case p.State == projectStateTrashed || p.State == projectDeleting:
		return p.trashSentence(word)
	}
	what, then := heldWords(word, box, filepath.Dir(box))
	if what == "" {
		return ""
	}
	return "When NightAgent last looked, " + what + ", so the project stays. " + then
}

// heldWords says what the word means for the folder box in the projects folder, and what
// to do. Both are empty for a word that has a sentence of its own, or none.
func heldWords(word, box, projects string) (what, then string) {
	switch word {
	case heldMark:
		what, then = "it could not be sure that the folder "+projects+" is its own projects folder, or a folder that it must be separate from did not answer", "Activity has the cause that was found first. Check that the disks and shares are mounted and that the setting folders.projects names the right folder. If you moved the folder, move the hidden file "+projectsMark+" with it."
	case heldReplaced:
		what, then = "the folder "+box+" was gone, was not the one that NightAgent made for this project, or was not in the projects folder of the settings", "Bring the right folder back. If you cannot, move the files that you need elsewhere and remove the project."
	case heldUnreadable:
		what, then = "it could not read all that it must know about the folder "+box, "Activity has the error that was found first. Check that NightAgent may read everything in the folder."
	case heldSlow:
		what, then = "the look at the folder "+box+" took too long", "Check that its disk answers, or move files that the project does not need out of it."
	case heldMounted:
		what, then = "another disk or folder was mounted in "+box, "Unmount it if the project is to end."
	case heldGit:
		what, then = "there was a git repository in the folder "+box, "NightAgent cannot check yet whether all work in it was pushed. If you do not need the project any more, save what you need, remove the project and delete the folder yourself."
	case heldInUse:
		what, then = "an unfinished run, a prompt in the Queue or a schedule used this project", "A schedule that is off counts too. Wait until the run ends, and choose another project for the prompts and schedules that name this one."
	case heldUnknown:
		what, then = "it could not tell whether something uses this project", "Activity has the cause that was found first. Check that NightAgent can read the runs, the Queue and every schedule."
	case heldBusy:
		what, then = "a download, a push or a clone worked in the folder of this project", "Wait until it has ended."
	case heldChanged:
		what, then = "the folder "+box+" was not the same after its move to the trash, or it could not be read there, and it went back", "Activity has the cause. If a program still works in the folder, wait until it has ended."
	case heldNotMoved:
		what, then = "the folder "+box+" could not be moved to the trash", "Activity has the error. Check that NightAgent may write in "+projects+", and that "+trashFolder+" in it is a folder on the same disk."
	}
	return what, then
}

func heldTime(at time.Time) string { return at.UTC().Format("2006-01-02 15:04 UTC") }

// aheadHeld says what to do about a last activity that is more than a day ahead.
func (p project) aheadHeld(raw time.Time) string {
	what, then := "This project was changed at ", "Correct the clock of this machine, then save a change of the project."
	switch newest := p.newest(); {
	case newest != nil && roundedUp(*newest).Equal(raw):
		what, then = "A file or folder in this project has the time ", "Correct the clock of this machine or the time of that file. NightAgent looks at the files once a day."
	case roundedUp(p.Created).Equal(raw):
		what, then = "This project was made at ", "Correct the clock of this machine. If it is right, make a new project for the files."
	case p.LastRunAt != nil && roundedUp(*p.LastRunAt).Equal(raw):
		what, then = "A prompt ran in this project at ", "Correct the clock of this machine, then run a prompt in this project."
	}
	return what + heldTime(raw) + ", which is more than a day ahead, so its days are not counted. " + then
}

// projectFolderStatus is the word of status.folder for a state of
// lookAtFolder. A folder that did not answer was not checked.
func projectFolderStatus(state string) string {
	switch state {
	case folderReady, folderReadOnly:
		return "ok"
	case folderMissing:
		return "missing"
	case folderNotFolder, folderDenied:
		return "unreadable"
	case folderReplaced:
		return "replaced"
	}
	return "unchecked"
}

// projectsAPI answers GET and POST /api/projects, GET, PUT and DELETE
// /api/projects/{id}, and the actions under /api/projects/{id}/. It takes the
// engine lock only for short looks at the list in memory, because a folder of
// a project can be on a share that does not answer.
func (e *engine) projectsAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	e.mu.Lock()
	s, pending := e.s, e.pending
	e.mu.Unlock()
	switch {
	case len(parts) == 0 && r.Method == http.MethodGet:
		e.listProjects(w, r)
	case len(parts) == 0 && r.Method == http.MethodPost:
		e.addProject(w, r, s, pending)
	case len(parts) == 1 && r.Method == http.MethodGet:
		e.getProject(w, r, s, parts[0])
	case len(parts) == 1 && r.Method == http.MethodPut:
		e.changeProject(w, r, s, pending, parts[0])
	case len(parts) == 1 && r.Method == http.MethodDelete:
		e.removeProject(w, r, parts[0])
	case len(parts) == 2:
		e.projectActionAPI(w, r, parts[0], parts[1])
	default:
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This project route does not exist."))
	}
}

// projectAddressID refuses an ID in the address that no project can have.
func projectAddressID(id string) error {
	if !sourceIDPattern.MatchString(id) {
		return invalidRequest("Invalid project ID.")
	}
	return nil
}

// listedStates is what ?state= lists. Without it the list has the projects that are
// neither in the trash nor removed. One whose folder is being deleted is in the trash.
func listedStates(r *http.Request) (func(project) bool, error) {
	states, given := r.URL.Query()["state"]
	switch {
	case !given:
		return listedAlways, nil
	case len(states) == 1 && states[0] == projectStateRemoved:
		return func(p project) bool { return p.State == projectStateRemoved }, nil
	case len(states) == 1 && states[0] == projectStateTrashed:
		return func(p project) bool { return p.State == projectStateTrashed || p.State == projectDeleting }, nil
	}
	return nil, invalidRequest("The state is removed or trashed. Leave it out to list the projects in use.")
}

// listedAlways says whether the list has the project without ?state.
func listedAlways(p project) bool {
	return p.State != projectStateTrashed && p.State != projectDeleting && p.State != projectStateRemoved
}

func (e *engine) listProjects(w http.ResponseWriter, r *http.Request) {
	show, err := listedStates(r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	disk, err := e.projectsNow()
	if err != nil {
		respondError(w, r, err)
		return
	}
	w.Header().Set("ETag", projectsTag(disk))
	respond(w, e.projectsView(r.Context(), disk, show))
}

func (e *engine) getProject(w http.ResponseWriter, r *http.Request, s *settings, id string) {
	if err := projectAddressID(id); err != nil {
		respondError(w, r, err)
		return
	}
	disk, err := e.projectsNow()
	if err != nil {
		respondError(w, r, err)
		return
	}
	i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id })
	if i < 0 {
		respondError(w, r, projectNotFound())
		return
	}
	w.Header().Set("ETag", projectTag(disk.Projects[i]))
	respond(w, e.withUse(projectItems(r.Context(), disk.Projects[i:i+1], s))[0])
}

func projectNotFound() *scheduleError {
	return newScheduleError(http.StatusNotFound, "not_found", "This project does not exist.")
}

func warnDaysOf(s *settings) int { return s.integer("projects", "warn_days") }

func trashDaysOf(s *settings) int { return s.integer("projects", "trash_days") }

// projectItems adds the state of the folder to each project, and the countdown to
// a temporary one and to one in the trash, with the days of the settings. The folders are
// looked at together, each for no longer than folderCheckTime, and then the
// branches of those that can be used. The folder of a removed project, or of one in the
// trash, is not looked at.
func projectItems(ctx context.Context, projects []project, s *settings) []projectItem {
	facts := lookAtProjectFolders(ctx, projects)
	folders := []string{}
	for i, p := range projects {
		if projectFolderStatus(facts[i].state) == "ok" {
			folders = append(folders, p.Path)
		}
	}
	branches := lookAtBranches(ctx, folders)
	items := make([]projectItem, len(projects))
	for i, p := range projects {
		status := projectStatus{Folder: projectFolderStatus(facts[i].state)}
		if status.Folder == "ok" {
			status.Branch = branches[p.Path]
		}
		switch {
		case p.isTemporary():
			status.projectCountdown = p.countdown(projectNow(), warnDaysOf(s))
		case (p.State == projectStateTrashed || p.State == projectDeleting) && p.Trash != nil:
			status.projectCountdown = p.trashCountdown(trashDaysOf(s))
		}
		items[i] = projectItem{project: p, Status: status}
	}
	return items
}

// withUse adds to the items what uses them. Without a project it reads nothing.
func (e *engine) withUse(items []projectItem) []projectItem {
	if len(items) == 0 {
		return items
	}
	uses := e.projectUsesNow()
	for i := range items {
		items[i].Status.InUse = uses.of(items[i].ID)
	}
	return items
}

// managedRootShown is where NightAgent would make the folder of a new project, as
// the settings say, or "" when it cannot make one. It does not look at the disk.
func managedRootShown(s *settings) string {
	if throughSSH(s) {
		return ""
	}
	return folderPath(s, "projects")
}

// projectsView is the list answer. Nothing fills machines, disk and issue yet.
func (e *engine) projectsView(ctx context.Context, disk projectsDisk, show func(project) bool) map[string]any {
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	shown := slices.DeleteFunc(slices.Clone(disk.Projects), func(p project) bool { return !show(p) })
	return map[string]any{"items": e.withUse(projectItems(ctx, shown, s)), "machines": []string{}, "managed_root": managedRootShown(s), "disk": nil, "issue": nil}
}

// errNotSaved is what a change returns to leave the file as it is without
// refusing the request.
var errNotSaved = errors.New("nothing to save")

// changeProjects lets one change at a time run. change gets a copy of the
// list and returns the next one, which is saved, and only then is the list in
// memory replaced. A save that fails leaves the list as it was, and the
// fault of failProjects stops every later request until a restart.
func (e *engine) changeProjects(action string, change func(projectsDisk) (projectsDisk, error)) (projectsDisk, error) {
	return e.changeUnused(action, &projectGate{}, change)
}

// changeUnused is changeProjects for a change that can need a project to be unused:
// then change sets gate, and the list is saved only if nothing uses that project.
func (e *engine) changeUnused(action string, gate *projectGate, change func(projectsDisk) (projectsDisk, error)) (projectsDisk, error) {
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	disk, err := e.projectsNow()
	if err != nil {
		return disk, err
	}
	next, err := change(disk)
	if errors.Is(err, errNotSaved) {
		return disk, nil
	}
	if err != nil {
		return disk, err
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	if gate.id != "" {
		refused, err := e.saveUnused(s, *gate, next)
		if refused != nil {
			return disk, refused
		}
		if err != nil {
			e.failProjects(s, err, action) // it takes e.mu, which is free again
			return disk, err
		}
		return next, nil
	}
	if err = writeProjects(s, next); err != nil {
		e.failProjects(s, err, action)
		return disk, err
	}
	e.mu.Lock()
	e.projects = next
	e.mu.Unlock()
	return next, nil
}

// addProject checks the body and appends the project under projectSaves, so
// an add needs no tag: two at the same time are both kept, and the second of
// two with one ID or one folder is refused. With dry_run nothing is written.
func (e *engine) addProject(w http.ResponseWriter, r *http.Request, s, pending *settings) {
	started := time.Now()
	var in projectInput
	if err := readScheduleBody(w, r, &in); err != nil {
		respondError(w, r, err)
		return
	}
	from, err := projectSource(in.From)
	if err != nil {
		respondError(w, r, err)
		return
	}
	wanted, err := projectOf(in)
	if err != nil {
		respondError(w, r, err)
		return
	}
	if wanted.Managed {
		e.addEmptyProject(w, r, s, pending, wanted, in.DryRun)
		return
	}
	var added projectAdded
	_, err = e.changeProjects("add", func(disk projectsDisk) (projectsDisk, error) {
		// The ID comes first, so that no answer about the folder hides that it is taken.
		if err := projectIDTaken(disk.Projects, wanted.ID); err != nil {
			return disk, err
		}
		// The folder can be on a share that does not answer, so the look at it
		// has a time limit, and with it the time that the lock is held.
		checked, err := inFolderTime(r.Context(), "project "+from, func(ctx context.Context) (projectAdded, error) {
			return checkProject(ctx, s, pending, disk.Projects, wanted, from)
		})
		added = checked
		switch {
		case err != nil:
			return disk, err
		case in.DryRun:
			return disk, errNotSaved
		}
		disk.Projects = append(disk.Projects, added.project)
		return disk, nil
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	if !in.DryRun {
		emitProjectCreated(added.project, time.Since(started))
	}
	if added.Status.Folder == "ok" { // Outside the lock, which a slow file must not hold.
		added.Status.Branch = lookAtBranch(r.Context(), added.Path)
	}
	if in.DryRun {
		respond(w, added)
		return
	}
	respondAdded(w, added, http.StatusCreated)
}

// respondAdded answers with a project that was saved, and its tag.
func respondAdded(w http.ResponseWriter, added projectAdded, status int) {
	w.Header().Set("ETag", projectTag(added.project))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	respond(w, added)
}

// projectRemoval is the body of DELETE /api/projects/{id}. Without files the
// folder is kept.
type projectRemoval struct {
	Files *string `json:"files"`
}

// removeProject marks the project removed and keeps its entry, so that its
// ID is never used again. The folder is not touched, also not one in the trash. A
// project that something uses, or can use, stays. With files trash the folder goes to
// the trash instead, from where the project can come back.
func (e *engine) removeProject(w http.ResponseWriter, r *http.Request, id string) {
	if err := projectAddressID(id); err != nil {
		respondError(w, r, err)
		return
	}
	var in projectRemoval
	if err := readScheduleBody(w, r, &in); err != nil {
		respondError(w, r, err)
		return
	}
	files := "keep"
	if in.Files != nil {
		files = *in.Files
	}
	if files != "keep" && files != "trash" {
		respondError(w, r, fieldError("invalid_project", "files", "The files are kept or trashed. Send files keep or trash."))
		return
	}
	sent, err := requiredTag(r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	if files == "trash" {
		e.trashByUser(w, r, id, sent)
		return
	}
	var gone project
	gate := &projectGate{}
	disk, err := e.changeUnused("remove", gate, func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.State != projectStateRemoved })
		switch {
		case i < 0:
			return disk, projectNotFound()
		case projectTag(disk.Projects[i]) != `"`+sent+`"`:
			return disk, projectRevisionChanged()
		case disk.Projects[i].State == projectCreating:
			return disk, newScheduleError(http.StatusConflict, "not_ready", "NightAgent is making the folder of this project. Try again when that has ended.")
		case disk.Projects[i].moving():
			return disk, newScheduleError(http.StatusConflict, "not_ready", "NightAgent is moving the folder of this project to or from the trash. Try again when that has ended.")
		case disk.Projects[i].State == projectDeleting:
			return disk, newScheduleError(http.StatusConflict, "not_ready", "NightAgent is deleting the folder of this project for good. The project leaves the list when that has ended.")
		}
		gone, gate.id = disk.Projects[i], id
		next := slices.Clone(disk.Projects)
		next[i].State = projectStateRemoved
		disk.Projects = next
		return disk, nil
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	events.emit(projectRemoved, where{}, gone.Name+" was removed from the projects", fields{"project": gone.ID, "name": gone.Name, "files_kept": true})
	w.Header().Set("ETag", projectsTag(disk))
	respond(w, e.projectsView(r.Context(), disk, listedAlways))
}

// emitProjectCreateFailed logs a folder that could not be made. p was saved as
// failed.
func emitProjectCreateFailed(p project, stage string, err error) {
	events.emit(projectCreateFailed, where{}, "The folder of "+p.Name+" could not be made, so the project cannot be used",
		fields{"project": p.ID, "kind": p.Origin.Kind, "stage": stage, "err": err})
}

// emitProjectCreated logs an add that was saved. It has no description,
// context or path.
func emitProjectCreated(p project, took time.Duration) {
	data := fields{"project": p.ID, "name": p.Name, "kind": p.Origin.Kind, "managed": p.Managed, "duration_ms": took.Milliseconds()}
	if p.Temporary != nil {
		data["temporary_days"] = p.Temporary.Days
	}
	events.emit(projectCreated, where{}, p.Name+" was added to the projects", data)
}

// emitProjectExpiring logs a warning that began at this time and was saved.
func emitProjectExpiring(p project, at time.Time, warnDays int) {
	end := p.end(at, warnDays)
	events.emit(projectExpiring, where{}, "The days without activity of the temporary project "+p.Name+" end on "+end.expires.Format(time.DateOnly)+". After that and a whole warning its folder goes to the trash. It can be restored from there until its days in the trash are over, and then it is deleted for good",
		fields{"project": p.ID, "expires_at": end.expires, "trash_at": p.trashAt(end, at, warnDays), "bytes": p.Clock.Bytes, "files": p.Clock.Files})
}

// emitProjectMeasureFailed logs a try to measure that failed and was saved.
func emitProjectMeasureFailed(p project, err error) {
	events.emit(projectMeasureFailed, where{}, "The files of the temporary project "+p.Name+" could not be measured, so no new warning begins",
		fields{"project": p.ID, "why": p.Clock.Why, "err": err})
}

// emitProjectHeld logs a reason that keeps a project, and that was saved: its time or its
// days in the trash are over, or the user wanted its folder in the trash.
func emitProjectHeld(p project, hold projectHold) {
	data := fields{"project": p.ID, "why": hold.word}
	if hold.cause != nil {
		data["problem"] = hold.cause.Error()
	}
	what := "The time of the temporary project " + p.Name + " is over, and something keeps it. "
	switch {
	case p.waitsInTrash():
		what = "The days in the trash of the project " + p.Name + " are over, and something keeps its folder there. "
	case p.Trash != nil && p.Trash.Why == trashUser:
		what = "The folder of the project " + p.Name + " was to go to the trash, and something keeps it. "
	}
	events.emit(projectHeldBy, where{}, what+p.heldSentence(hold.word), data)
}
