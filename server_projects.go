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
	ID     string `json:"id"`
	Name   string `json:"name"`
	Folder string `json:"folder"`
}

// projectItem is a project with the state of its folder, in the words of GET
// /api/folders.
type projectItem struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Folder  string    `json:"folder"`
	Created time.Time `json:"created"`
	State   string    `json:"state"`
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
// looked at together, each for no longer than folderCheckTime.
func projectsView(ctx context.Context, s *settings, disk projectsDisk, tag string) map[string]any {
	paths := make([]string, len(disk.Projects))
	for i, p := range disk.Projects {
		paths[i] = p.Folder
	}
	facts := lookAtFolders(ctx, paths)
	items := make([]projectItem, len(disk.Projects))
	for i, p := range disk.Projects {
		items[i] = projectItem{ID: p.ID, Name: p.Name, Folder: p.Folder, Created: p.Created, State: facts[p.Folder].state}
	}
	return map[string]any{"etag": tag, "saved_in": projectsPath(s), "items": items}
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
		var err error
		added, err = inFolderTime(r.Context(), "project "+in.Folder, func(ctx context.Context) (project, error) {
			return checkProject(ctx, pending, disk.Projects, in)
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
	respond(w, projectItem{ID: added.ID, Name: added.Name, Folder: added.Folder, Created: added.Created, State: lookAtFolders(r.Context(), []string{added.Folder})[added.Folder].state})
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

// checkProject makes the project of a request, or says what is wrong with it.
// It looks at the folder, so it runs inside inFolderTime. The folder must be
// there: NightAgent does not make the folder of a project.
func checkProject(ctx context.Context, pending *settings, have []project, in projectInput) (project, error) {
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
	folder, real, err := projectFolder(ctx, pending, in.Folder)
	if err != nil {
		return project{}, err
	}
	// The folder of another project can be on a share that does not answer. Each
	// is looked at for no longer than folderCheckTime, and one that does not
	// answer is compared by its written path.
	folders := make([]string, len(have))
	for i, other := range have {
		folders[i] = other.Folder
	}
	facts := lookAtFolders(ctx, folders)
	for _, other := range have {
		switch {
		case other.ID == id:
			return project{}, newScheduleError(http.StatusConflict, "project_exists", "A project with this ID already exists.").at("id")
		case foldedName(other.Name) == foldedName(name):
			return project{}, newScheduleError(http.StatusConflict, "project_exists", "A project with this name already exists.").at("name")
		case strings.EqualFold(facts[other.Folder].real, real):
			return project{}, newScheduleError(http.StatusConflict, "project_exists", "The project "+other.Name+" already has this folder.").at("folder")
		}
	}
	if len(have) >= projectsMax {
		return project{}, newScheduleError(http.StatusConflict, "too_many", "NightAgent keeps at most 50 projects. Remove one first.")
	}
	return project{ID: id, Name: name, Folder: folder, Created: time.Now().UTC().Truncate(time.Second)}, nil
}

// projectFolder checks the folder of a new project and returns it cleaned,
// with the path its links lead to. Only a folder that the folder picker could
// open can be a project, so not a hidden one and not one that holds keys.
func projectFolder(ctx context.Context, pending *settings, sent string) (string, string, error) {
	switch {
	case !filepath.IsAbs(sent):
		return "", "", fieldError("invalid_project", "folder", "Send the full path of the folder, such as /srv/shop.")
	case len(sent) > outputDirBytes:
		return "", "", fieldError("invalid_project", "folder", "The path of a folder has at most 1024 bytes.")
	case slices.Contains(strings.Split(filepath.ToSlash(sent), "/"), ".."):
		return "", "", fieldError("invalid_project", "folder", "The path of a folder cannot have a \"..\" in it.")
	case strings.ContainsFunc(sent, unsafeOutputRune):
		return "", "", fieldError("invalid_project", "folder", "The path of a folder cannot have a control character or a brace in it.")
	}
	folder := filepath.Clean(sent)
	if link := danglingLink(folder); link != "" {
		return "", "", fieldError("invalid_project", "folder", link+" is a link to nothing. Correct or remove the link first.")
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
		return "", "", fieldError("invalid_project", "folder", "This folder does not exist. Create it first.")
	case folderNotFolder:
		return "", "", fieldError("invalid_project", "folder", "This is a file, not a folder.")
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
