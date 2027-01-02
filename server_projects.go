package main

import (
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
	NoClock *struct{}     `json:"clock,omitempty"`
	Status  projectStatus `json:"status"`
}

type projectStatus struct {
	Folder string `json:"folder"`           // ok, missing, unreadable, replaced or unchecked
	Branch string `json:"branch,omitempty"` // of a folder with a .git folder
	// InUse is what uses the project. The answer to an add leaves it out.
	InUse *projectUse `json:"in_use,omitempty"`
	projectCountdown
}

// projectCountdown is what status says of a temporary project, without a look at
// the disk. Any other project has none of it.
type projectCountdown struct {
	Bytes        *int64     `json:"bytes,omitempty"` // 0 is a size, so it is there once it was measured
	MeasuredAt   *time.Time `json:"measured_at,omitempty"`
	LastActivity *time.Time `json:"last_activity,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	TrashAt      *time.Time `json:"trash_at,omitempty"` // the earliest time
	Warned       *bool      `json:"warned,omitempty"`
	Held         []string   `json:"held,omitempty"` // full sentences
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
			count.Held = append(count.Held, "NightAgent could not read the whole folder of this project at "+heldTime(clock.TriedAt)+", so no new warning begins. Check that the folder "+filepath.Dir(p.Path)+" is there and that NightAgent may read everything in it. It tries again once a day.")
		}
	}
	return count
}

func heldTime(at time.Time) string { return at.Format("2006-01-02 15:04 UTC") }

// aheadHeld says what to do about a last activity that is more than a day ahead.
func (p project) aheadHeld(raw time.Time) string {
	what, then := "This project was changed or used at ", "Correct the clock of this machine, then save a change of the project."
	switch newest := p.newest(); {
	case newest != nil && roundedUp(*newest).Equal(raw):
		what, then = "A file or folder in this project has the time ", "Correct the clock of this machine or the time of that file. NightAgent looks at the files once a day."
	case roundedUp(p.Created).Equal(raw):
		what, then = "This project was made at ", "Correct the clock of this machine. If it is right, make a new project for the files."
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

// warnDaysKey is the key of projects.warn_days in the context of a request, so
// that every answer with an item can count the days.
type warnDaysKey struct{}

// projectsAPI answers GET and POST /api/projects, GET, PUT and DELETE
// /api/projects/{id}, and the actions under /api/projects/{id}/. It takes the
// engine lock only for short looks at the list in memory, because a folder of
// a project can be on a share that does not answer.
func (e *engine) projectsAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	e.mu.Lock()
	s, pending := e.s, e.pending
	r = r.WithContext(context.WithValue(r.Context(), warnDaysKey{}, s.integer("projects", "warn_days")))
	e.mu.Unlock()
	switch {
	case len(parts) == 0 && r.Method == http.MethodGet:
		e.listProjects(w, r)
	case len(parts) == 0 && r.Method == http.MethodPost:
		e.addProject(w, r, s, pending)
	case len(parts) == 1 && r.Method == http.MethodGet:
		e.getProject(w, r, parts[0])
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

// listedStates is what ?state= lists. Without it the list has the projects
// that are neither trashed nor removed.
func listedStates(r *http.Request) (func(project) bool, error) {
	states, given := r.URL.Query()["state"]
	switch {
	case !given:
		return func(p project) bool { return p.State != projectStateTrashed && p.State != projectStateRemoved }, nil
	case len(states) == 1 && (states[0] == projectStateRemoved || states[0] == projectStateTrashed):
		return func(p project) bool { return p.State == states[0] }, nil
	}
	return nil, invalidRequest("The state is removed or trashed. Leave it out to list the projects in use.")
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

func (e *engine) getProject(w http.ResponseWriter, r *http.Request, id string) {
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
	respond(w, e.withUse(projectItems(r.Context(), disk.Projects[i:i+1]))[0])
}

func projectNotFound() *scheduleError {
	return newScheduleError(http.StatusNotFound, "not_found", "This project does not exist.")
}

// projectItems adds the state of the folder to each project, and the countdown to
// a temporary one. The folders are looked at together, each for no longer than
// folderCheckTime, and then the branches of those that can be used. The folder of a
// removed project is not looked at.
func projectItems(ctx context.Context, projects []project) []projectItem {
	facts := lookAtProjectFolders(ctx, projects)
	folders := []string{}
	for i, p := range projects {
		if projectFolderStatus(facts[i].state) == "ok" {
			folders = append(folders, p.Path)
		}
	}
	branches := lookAtBranches(ctx, folders)
	warnDays, counts := ctx.Value(warnDaysKey{}).(int)
	items := make([]projectItem, len(projects))
	for i, p := range projects {
		status := projectStatus{Folder: projectFolderStatus(facts[i].state)}
		if status.Folder == "ok" {
			status.Branch = branches[p.Path]
		}
		if counts && p.isTemporary() {
			status.projectCountdown = p.countdown(projectNow(), warnDays)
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
	root := managedRootShown(e.s)
	e.mu.Unlock()
	shown := slices.DeleteFunc(slices.Clone(disk.Projects), func(p project) bool { return !show(p) })
	return map[string]any{"items": e.withUse(projectItems(ctx, shown)), "machines": []string{}, "managed_root": root, "disk": nil, "issue": nil}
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
// ID is never used again. The folder is not touched. A project that something
// uses, or can use, stays.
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
		respondError(w, r, fieldError("invalid_project", "files", "The files are kept or trashed. Send files keep."))
		return
	}
	sent, err := requiredTag(r)
	if err != nil {
		respondError(w, r, err)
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
		case files == "trash" && disk.Projects[i].Managed:
			return disk, fieldError("invalid_project", "files", "This release cannot move a folder to the trash yet. Send files keep.")
		case files == "trash":
			return disk, newScheduleError(http.StatusConflict, "not_managed", "NightAgent did not make this folder, so it does not move it to the trash. Send files keep.").at("files")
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
	respond(w, e.projectsView(r.Context(), disk, func(p project) bool { return p.State != projectStateTrashed && p.State != projectStateRemoved }))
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
	events.emit(projectExpiring, where{}, "The days without activity of the temporary project "+p.Name+" end on "+end.expires.Format(time.DateOnly)+". This release only warns: it moves and deletes nothing",
		fields{"project": p.ID, "expires_at": end.expires, "trash_at": p.trashAt(end, at, warnDays), "bytes": p.Clock.Bytes, "files": p.Clock.Files})
}
