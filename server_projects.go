package main

import (
	"context"
	"errors"
	"net/http"
	"slices"
)

// projectItem is a project as it is stored, with what is computed for each
// answer.
type projectItem struct {
	project
	Status projectStatus `json:"status"`
}

type projectStatus struct {
	Folder string `json:"folder"` // ok, missing, unreadable or unchecked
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
	}
	return "unchecked"
}

// projectsAPI answers GET and POST /api/projects and DELETE
// /api/projects/{id}. It takes the engine lock only to copy the settings,
// because a folder of a project can be on a share that does not answer.
func (e *engine) projectsAPI(w http.ResponseWriter, r *http.Request, parts []string) {
	e.mu.Lock()
	s, pending := e.s, e.pending
	e.mu.Unlock()
	switch {
	case len(parts) == 0 && r.Method == http.MethodGet:
		listProjects(w, r, s)
	case len(parts) == 0 && r.Method == http.MethodPost:
		e.addProject(w, r, s, pending)
	case len(parts) == 1 && r.Method == http.MethodDelete:
		e.removeProject(w, r, s, parts[0])
	default:
		respondError(w, r, newScheduleError(http.StatusNotFound, "not_found", "This project route does not exist."))
	}
}

func listProjects(w http.ResponseWriter, r *http.Request, s *settings) {
	disk, tag, err := readProjects(s)
	if err != nil {
		respondError(w, r, projectsUnreadable(r, s, err))
		return
	}
	w.Header().Set("ETag", tag)
	respond(w, projectsView(r.Context(), s, disk, tag))
}

// projectsUnreadable is the answer for a file that this release cannot read.
// The file stays as it is, and the reason goes to the log.
func projectsUnreadable(r *http.Request, s *settings, err error) *scheduleError {
	failedRequest(r, http.StatusInternalServerError, err)
	return newScheduleError(http.StatusInternalServerError, "projects_unreadable",
		"NightAgent cannot read the projects in "+projectsPath(s)+". Correct or move the file. See the service log.")
}

// projectsView is the list with the state of each folder. The folders are
// looked at together, each for no longer than folderCheckTime. Nothing fills
// machines, managed_root, disk and issue yet.
func projectsView(ctx context.Context, s *settings, disk projectsDisk, tag string) map[string]any {
	paths := make([]string, len(disk.Projects))
	for i, p := range disk.Projects {
		paths[i] = p.Path
	}
	facts := lookAtFolders(ctx, paths)
	items := make([]projectItem, len(disk.Projects))
	for i, p := range disk.Projects {
		items[i] = projectItem{project: p, Status: projectStatus{Folder: projectFolderStatus(facts[p.Path].state)}}
	}
	return map[string]any{"etag": tag, "saved_in": projectsPath(s), "items": items, "machines": []string{}, "managed_root": "", "disk": nil, "issue": nil}
}

// errNotSaved is what a change returns to leave the file as it is without
// refusing the request.
var errNotSaved = errors.New("nothing to save")

// changeProjects reads the file again under projectSaves and saves what
// change returns. A tagged change is refused when the file has another tag
// than the one the request saw. It gives the saved list and its tag.
func (e *engine) changeProjects(r *http.Request, s *settings, tagged bool, change func(projectsDisk) (projectsDisk, error)) (projectsDisk, string, error) {
	previous := ""
	if tagged {
		sent, err := requiredTag(r)
		if err != nil {
			return projectsDisk{}, "", err
		}
		previous = sent
	}
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	disk, tag, err := readProjects(s)
	if err != nil {
		return disk, "", projectsUnreadable(r, s, err)
	}
	if tagged && tag != `"`+previous+`"` {
		return disk, "", newScheduleError(http.StatusPreconditionFailed, "projects_changed", "The projects changed. Read them again and repeat your change.")
	}
	next, err := change(disk)
	if errors.Is(err, errNotSaved) {
		return disk, tag, nil
	}
	if err != nil {
		return disk, "", err
	}
	if err = writeProjects(s, next); err != nil {
		return disk, "", err
	}
	saved, tag, err := readProjects(s)
	if err != nil {
		return disk, "", projectsUnreadable(r, s, err)
	}
	return saved, tag, nil
}

// addProject checks the body and appends the project under projectSaves, so
// an add needs no tag: two at the same time are both kept, and the second of
// two with one ID or one folder is refused. With dry_run nothing is written.
func (e *engine) addProject(w http.ResponseWriter, r *http.Request, s, pending *settings) {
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
	var added projectAdded
	_, tag, err := e.changeProjects(r, s, false, func(disk projectsDisk) (projectsDisk, error) {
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
		return projectsDisk{Version: projectsVersion, Projects: append(slices.Clone(disk.Projects), added.project)}, nil
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	if !in.DryRun {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
	}
	respond(w, added)
}

// removeProject takes the entry out of the list. The folder is not touched.
func (e *engine) removeProject(w http.ResponseWriter, r *http.Request, s *settings, id string) {
	var in struct{}
	if err := readScheduleBody(w, r, &in); err != nil {
		respondError(w, r, err)
		return
	}
	disk, tag, err := e.changeProjects(r, s, true, func(disk projectsDisk) (projectsDisk, error) {
		rest := slices.DeleteFunc(slices.Clone(disk.Projects), func(p project) bool { return p.ID == id })
		if len(rest) == len(disk.Projects) {
			return disk, newScheduleError(http.StatusNotFound, "not_found", "This project does not exist.")
		}
		return projectsDisk{Version: projectsVersion, Projects: rest}, nil
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	respond(w, projectsView(r.Context(), s, disk, tag))
}
