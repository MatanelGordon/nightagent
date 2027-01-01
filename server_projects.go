package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	projectsMax      = 50 // one list stays under the gate of folderChecks
	projectNameRunes = 80
)

// projectInput is the body of POST /api/projects.
type projectInput struct {
	ID   string       `json:"id"`
	Name string       `json:"name"`
	From *projectFrom `json:"from"`
}

// projectFrom says where the folder of a new project comes from. In this
// release only a folder that is there already can be a project.
type projectFrom struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	URL  string `json:"url"`
}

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

// changeProjects reads the file again under projectSaves, refuses another tag
// than the one the request saw, and saves what change returns. It gives the
// saved list and its tag.
func (e *engine) changeProjects(r *http.Request, s *settings, change func(projectsDisk) (projectsDisk, error)) (projectsDisk, string, error) {
	previous, err := requiredTag(r)
	if err != nil {
		return projectsDisk{}, "", err
	}
	e.projectSaves.Lock()
	defer e.projectSaves.Unlock()
	disk, tag, err := readProjects(s)
	if err != nil {
		return disk, "", projectsUnreadable(r, s, err)
	}
	if tag != `"`+previous+`"` {
		return disk, "", newScheduleError(http.StatusPreconditionFailed, "projects_changed", "The projects changed. Read them again and repeat your change.")
	}
	next, err := change(disk)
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

func (e *engine) addProject(w http.ResponseWriter, r *http.Request, s, pending *settings) {
	var in projectInput
	if err := readScheduleBody(w, r, &in); err != nil {
		respondError(w, r, err)
		return
	}
	var added project
	_, tag, err := e.changeProjects(r, s, func(disk projectsDisk) (projectsDisk, error) {
		// Here and not before, so that the tag and the file are asked first,
		// as for every other rule of the body.
		from, err := projectSource(in.From)
		if err != nil {
			return disk, err
		}
		added, err = inFolderTime(r.Context(), "project "+from, func(ctx context.Context) (project, error) {
			return checkProject(ctx, pending, disk.Projects, in, from)
		})
		return projectsDisk{Version: projectsVersion, Projects: append(slices.Clone(disk.Projects), added)}, err
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	// checkProject has just seen the folder, and refuses one it cannot open.
	respond(w, projectItem{project: added, Status: projectStatus{Folder: projectFolderStatus(lookAtFolders(r.Context(), []string{added.Path})[added.Path].state)}})
}

// removeProject takes the entry out of the list. The folder is not touched.
func (e *engine) removeProject(w http.ResponseWriter, r *http.Request, s *settings, id string) {
	var in struct{}
	if err := readScheduleBody(w, r, &in); err != nil {
		respondError(w, r, err)
		return
	}
	disk, tag, err := e.changeProjects(r, s, func(disk projectsDisk) (projectsDisk, error) {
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

// projectSource returns the path of the folder that a new project is for.
func projectSource(from *projectFrom) (string, error) {
	switch {
	case from == nil:
		return "", fieldError("invalid_project", "from", "Say where the folder is, such as {\"kind\":\"folder\",\"path\":\"/srv/shop\"}.")
	case from.Kind == projectFromNothing || from.Kind == projectFromClone:
		return "", fieldError("invalid_project", "from", "This release makes a project only for a folder that is there already. Send the kind \"folder\" with its path.")
	case from.Kind != projectFromFolder:
		return "", fieldError("invalid_project", "from", "The kind of from is \"folder\".")
	}
	return from.Path, nil
}

// checkProject makes the project of a request, or says what is wrong with it.
// It looks at the folder, so it runs inside inFolderTime. The folder must be
// there: NightAgent does not make the folder of a project.
func checkProject(ctx context.Context, pending *settings, have []project, in projectInput, from string) (project, error) {
	name := strings.TrimSpace(in.Name)
	switch {
	case name == "":
		return project{}, fieldError("invalid_project", "name", "Give the project a name.")
	case utf8.RuneCountInString(name) > projectNameRunes:
		return project{}, fieldError("invalid_project", "name", "A project name has at most 80 characters.")
	case strings.ContainsFunc(name, unicode.IsControl):
		return project{}, fieldError("invalid_project", "name", "A project name cannot have a line break or another control character.")
	}
	id := in.ID
	if id == "" {
		if id = projectIDOf(name); !sourceIDPattern.MatchString(id) {
			return project{}, fieldError("invalid_project", "id", "No ID can be made from this name. Send an id that starts with a small letter and has only small letters, digits and hyphens.")
		}
	}
	if !sourceIDPattern.MatchString(id) {
		return project{}, fieldError("invalid_project", "id", "A project ID starts with a small letter and has at most 32 small letters, digits and hyphens.")
	}
	folder, real, err := projectFolder(ctx, pending, from)
	if err != nil {
		return project{}, err
	}
	// The folder of another project can be on a share that does not answer. Each
	// is looked at for no longer than folderCheckTime, and one that does not
	// answer is compared by its written path.
	folders := make([]string, len(have))
	for i, other := range have {
		folders[i] = other.Path
	}
	facts := lookAtFolders(ctx, folders)
	for _, other := range have {
		switch {
		case other.ID == id:
			return project{}, newScheduleError(http.StatusConflict, "project_exists", "A project with this ID already exists.").at("id")
		case foldedName(other.Name) == foldedName(name):
			return project{}, newScheduleError(http.StatusConflict, "project_exists", "A project with this name already exists.").at("name")
		case strings.EqualFold(facts[other.Path].real, real):
			return project{}, newScheduleError(http.StatusConflict, "project_exists", "The project "+other.Name+" already has this folder.").at("path")
		}
	}
	if len(have) >= projectsMax {
		return project{}, newScheduleError(http.StatusConflict, "too_many", "NightAgent keeps at most 50 projects. Remove one first.")
	}
	return newProject(id, name, folder, time.Now().UTC().Truncate(time.Second)), nil
}

// projectFolder checks the folder of a new project and returns it cleaned,
// with the path its links lead to. Only a folder that the folder picker could
// open can be a project, so not a hidden one and not one that holds keys.
func projectFolder(ctx context.Context, pending *settings, sent string) (string, string, error) {
	switch {
	case !filepath.IsAbs(sent):
		return "", "", fieldError("invalid_project", "path", "Send the full path of the folder, such as /srv/shop.")
	case len(sent) > outputDirBytes:
		return "", "", fieldError("invalid_project", "path", "The path of a folder has at most 1024 bytes.")
	case slices.Contains(strings.Split(filepath.ToSlash(sent), "/"), ".."):
		return "", "", fieldError("invalid_project", "path", "The path of a folder cannot have a \"..\" in it.")
	case strings.ContainsFunc(sent, unsafeOutputRune):
		return "", "", fieldError("invalid_project", "path", "The path of a folder cannot have a control character or a brace in it.")
	}
	folder := filepath.Clean(sent)
	if link := danglingLink(folder); link != "" {
		return "", "", fieldError("invalid_project", "path", link+" is a link to nothing. Correct or remove the link first.")
	}
	root, _, real, err := openPlace(ctx, pending, folder)
	if root != nil {
		_ = root.Close()
	}
	if errors.Is(err, errPlaceRefused) {
		return "", "", newScheduleError(http.StatusForbidden, "place_refused", "A project cannot be in this folder. Use a folder that is not hidden, in the Data folder, beside the settings file, in the home folder or on a disk of its own.")
	}
	if err != nil {
		return "", "", err
	}
	switch lookAtFolder(folder).state {
	case folderMissing:
		return "", "", fieldError("invalid_project", "path", "This folder does not exist. Create it first.")
	case folderNotFolder:
		return "", "", fieldError("invalid_project", "path", "This is a file, not a folder.")
	case folderDenied:
		return "", "", newScheduleError(http.StatusForbidden, "denied", "NightAgent runs as "+serviceAccount()+" and may not open this folder.")
	}
	return folder, real, nil
}

// projectIDOf makes an ID from a name: small letters and digits stay, and
// every run of other characters is one hyphen.
func projectIDOf(name string) string {
	var id strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			id.WriteRune(r)
		case id.Len() > 0 && !strings.HasSuffix(id.String(), "-"):
			id.WriteByte('-')
		}
	}
	cut := id.String()
	if len(cut) > 32 {
		cut = cut[:32]
	}
	return strings.TrimRight(cut, "-")
}
