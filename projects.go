package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"
)

// projectsVersion is the version of projects.json. A change of what a field
// means raises it, so that a release that does not know it refuses the file.
const projectsVersion = 1

// project is a named folder that prompts can work in, as projects.json holds
// it. Every field is written, so a reader never has to guess a default.
type project struct {
	ID          string            `json:"id"`      // fixed once made
	Name        string            `json:"name"`    //
	Machine     string            `json:"machine"` // "" is this machine
	Path        string            `json:"path"`    // absolute and cleaned
	Description string            `json:"description"`
	Context     string            `json:"context"`
	Decisions   string            `json:"decisions"` // strict, normal or loose
	Defaults    projectDefaults   `json:"defaults"`
	OneAtATime  bool              `json:"one_at_a_time"`
	Managed     bool              `json:"managed"` // true only if NightAgent made the folder
	Origin      projectOrigin     `json:"origin"`
	Temporary   *projectTemporary `json:"temporary"` // nil is a project that stays
	State       string            `json:"state"`     // of the project, not of its folder
	// Box is how NightAgent knows the folder that it made again, or nil for a
	// folder that it did not make. Only NightAgent sets it, and no answer, log
	// line or error has its token.
	Box *projectBox `json:"box,omitempty"`
	// LastRunAt is when an attempt in the project last began or ended. It is not
	// the last field, so that its whole line can be taken out of the file by hand.
	LastRunAt *time.Time `json:"last_run_at,omitempty"`
	// Clock is what the sweeps know of a temporary project (projects_clock.go). Only
	// NightAgent sets it, no answer has it, and a change replaces the pointer.
	Clock *projectClock `json:"clock,omitempty"`
	// Trash is where the folder is in the trash (projects_trash.go). No answer has it.
	Trash *projectTrash `json:"trash,omitempty"`
	// Deleted is the record of a removed project whose files NightAgent deleted.
	Deleted *projectDeleted `json:"deleted,omitempty"`
	Created time.Time       `json:"created"`
	Edited  time.Time       `json:"edited"`
}

// projectDefaults are the front matter keys of the same names. An empty value
// uses Settings.
type projectDefaults struct {
	Model      string   `json:"model"`
	Timeout    string   `json:"timeout"`
	MaxRetries *int     `json:"max_retries"` // nil uses Settings
	ExtraArgs  []string `json:"extra_args"`  // never nil, so the file has []
}

// projectOrigin says where the folder came from. It is only shown.
type projectOrigin struct {
	Kind string     `json:"kind"`
	URL  string     `json:"url,omitempty"`
	At   *time.Time `json:"at,omitempty"`
}

type projectTemporary struct {
	Days int `json:"days"`
}

// projectClock is what the sweeps know of a temporary project. It is never
// changed in place.
type projectClock struct {
	TriedAt    time.Time       `json:"tried_at"`              // the last try to measure, also one that failed
	MeasuredAt *time.Time      `json:"measured_at,omitempty"` // the last one that worked; when it is not TriedAt, the last try failed
	Why        string          `json:"why,omitempty"`         // why the last try failed: time, replaced or unreadable
	Bytes      int64           `json:"bytes"`
	Files      int64           `json:"files"`
	Newest     *time.Time      `json:"newest,omitempty"`  // the newest time of a file or folder
	Warning    *projectWarning `json:"warning,omitempty"` // nil outside a warning
	// Held are the words of projects_held.go that held the project when a sweep last
	// looked. It is empty until the time of the project is over.
	Held []string `json:"held,omitempty"`
}

// projectTrash is what is known of a folder in the trash, or on its way there or
// back. It is never changed in place, and it is nil outside the trash.
type projectTrash struct {
	Name string `json:"name"` // of the box in .trash: the ID, a hyphen and 16 small hex digits
	Why  string `json:"why"`  // expired or user
	// Print is the print of the walk before the move (projects_clock.go). The box must
	// still have it after the move, and again before it is deleted.
	Print string    `json:"print"`
	Bytes int64     `json:"bytes"`
	Files int64     `json:"files"`
	At    time.Time `json:"at"` // when the move began, and then when it ended
	// Stays says that the box could not go back because its old name was taken. It
	// waits for a decision of the user and is never deleted by itself.
	Stays bool `json:"stays,omitempty"`
	// Restoring says that a restore began and has not ended.
	Restoring bool `json:"restoring,omitempty"`
	// These come from the sweeps that count the days in the trash (projects_delete.go).
	// A file of the release before has none of them.
	Due  time.Time `json:"due,omitzero"`     // when the days are over
	Seen time.Time `json:"seen_at,omitzero"` // the last sweep that saw the folder there
	Days int       `json:"days,omitempty"`   // projects.trash_days when Due was counted
	// Held are the words of what keeps the folder in the trash, or stopped its
	// deletion, when a sweep last looked.
	Held []string `json:"held,omitempty"`
	// Deleting is when the last look before the deletion began. A file that is newer
	// was not in that look.
	Deleting time.Time `json:"deleting_at,omitzero"`
}

// projectDeleted is what stays of a project whose files NightAgent deleted for good.
type projectDeleted struct {
	At           time.Time `json:"at"`
	Bytes        int64     `json:"bytes"`
	Files        int64     `json:"files"`
	Why          string    `json:"why"` // grace_over
	LastActivity time.Time `json:"last_activity"`
}

type projectWarning struct {
	At     time.Time `json:"at"`      // when this warning began, later by the time in which nobody could see it
	SeenAt time.Time `json:"seen_at"` // the last sweep that saw it
	Days   int       `json:"days"`    // projects.warn_days when it began
	Last   time.Time `json:"last"`    // the last activity it was given for, not cut to now
}

const (
	projectCreating     = "creating"
	projectFailed       = "failed"
	projectActive       = "active"
	projectTrashing     = "trashing"
	projectDeleting     = "deleting"
	projectStateRemoved = "removed"
	projectStateTrashed = "trashed"
	projectNormal       = "normal"
	projectFromFolder   = "folder"
	projectFromNothing  = "empty"
	projectFromClone    = "clone"
)

var (
	projectStates    = []string{projectCreating, projectFailed, projectActive, projectTrashing, projectStateTrashed, projectDeleting, projectStateRemoved}
	projectDecisions = []string{"strict", projectNormal, "loose"}
	projectOrigins   = []string{projectFromFolder, projectFromNothing, projectFromClone}
)

// newProject is a project for a folder that is there already, with the
// defaults of every other field.
func newProject(id, name, path string, created time.Time) project {
	return project{
		ID: id, Name: name, Path: path, Decisions: projectNormal, Defaults: projectDefaults{ExtraArgs: []string{}},
		OneAtATime: true, Origin: projectOrigin{Kind: projectFromFolder}, State: projectActive, Created: created, Edited: created,
	}
}

// isTemporary says whether the clock of the project runs. An entry that was
// edited by hand to something else never ends by itself.
func (p project) isTemporary() bool {
	return p.Managed && p.Box != nil && p.Box.Token != "" && p.State == projectActive && p.Machine == "" && p.Temporary != nil && checkTemporaryDays(p.Temporary) == nil
}

// latestTime is the last time that JSON can write.
var latestTime = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)

// roundedUp is t in UTC to the second, never earlier than t. A time that JSON
// cannot write becomes latestTime, which holds the project: a save that fails would
// stop all projects.
func roundedUp(t time.Time) time.Time {
	up := t.UTC().Truncate(time.Second)
	if up.Before(t) {
		up = up.Add(time.Second)
	}
	if year := up.Year(); year < 1 || year > 9999 {
		return latestTime
	}
	return up
}

type projectsDisk struct {
	Version int `json:"version"`
	// RootID is the id in the mark of the projects folder (projects_managed.go),
	// or "" while NightAgent has made no project folder.
	RootID   string    `json:"managed_root_id,omitempty"`
	Projects []project `json:"projects"`
}

// projectEntry is an entry as a file can have it. The first shape of the file,
// which no release had, named the folder "folder" and had only id, name and
// created beside it.
type projectEntry struct {
	project
	Folder *string `json:"folder"`
}

// stored returns the project of an entry. An entry of the first shape gets the
// defaults, and its folder as it is written: it is not resolved here, because
// a share may not answer.
func (entry projectEntry) stored() (project, error) {
	p := entry.project
	if entry.Folder != nil {
		// The first shape had nothing else, so an entry with more is a hand
		// edit whose other fields the defaults would overwrite.
		if !reflect.DeepEqual(p, project{ID: p.ID, Name: p.Name, Created: p.Created}) {
			return project{}, errors.New("has folder and fields of the later shape")
		}
		return newProject(p.ID, p.Name, *entry.Folder, p.Created), nil
	}
	switch {
	case !slices.Contains(projectStates, p.State):
		return project{}, fmt.Errorf("has the unknown state %q", p.State)
	case !slices.Contains(projectDecisions, p.Decisions):
		return project{}, fmt.Errorf("has the unknown decisions %q", p.Decisions)
	case !slices.Contains(projectOrigins, p.Origin.Kind):
		return project{}, fmt.Errorf("has the unknown origin %q", p.Origin.Kind)
	case p.Box != nil && !projectsRootID.MatchString(p.Box.Token): // the error goes to the log, so it has no token
		return project{}, errors.New("has a box whose token is not 32 small hex digits")
	case p.State == projectTrashing && p.Trash == nil: // the move could not be ended, and nobody could ask for it
		return project{}, errors.New("has the state trashing and no trash, so its folder cannot be found")
	case p.State == projectDeleting && p.Trash == nil:
		return project{}, errors.New("has the state deleting and no trash, so its folder cannot be found")
	}
	if p.Defaults.ExtraArgs == nil {
		p.Defaults.ExtraArgs = []string{}
	}
	return p, nil
}

// projectsPath is the file of the projects. It is beside the queue, in a
// folder that run loading skips because its name starts with a dot.
func projectsPath(s *settings) string {
	return filepath.Join(s.folder("results"), ".projects", "projects.json")
}

// readProjects returns the projects of the file. A missing file is an empty
// list, and a read makes neither the file nor its folder. A file of another
// version, with an unknown key, with an ID that NightAgent does not write (empty,
// malformed or repeated), with a token that it does not write, with the state trashing
// or deleting and no trash, or with a state, decisions or origin that this release does
// not know is an error and stays as it is. A file of the first shape is read too, and
// the next save writes it in this shape.
func readProjects(s *settings) (projectsDisk, error) {
	empty := projectsDisk{Version: projectsVersion, Projects: []project{}}
	b, err := os.ReadFile(projectsPath(s))
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var file struct {
		Version  int            `json:"version"`
		RootID   *string        `json:"managed_root_id"`
		Projects []projectEntry `json:"projects"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&file); err != nil {
		return empty, err
	}
	if file.Version != projectsVersion {
		return empty, fmt.Errorf("unsupported projects version %d", file.Version)
	}
	disk := projectsDisk{Version: file.Version, Projects: make([]project, len(file.Projects))}
	if file.RootID != nil {
		if disk.RootID = *file.RootID; !projectsRootID.MatchString(disk.RootID) {
			return empty, fmt.Errorf("the managed_root_id %q is not 32 small hex digits", disk.RootID)
		}
	}
	for i, entry := range file.Projects {
		p, err := entry.stored()
		if err != nil {
			return empty, fmt.Errorf("project %d %w", i+1, err)
		}
		disk.Projects[i] = p
		if !sourceIDPattern.MatchString(p.ID) {
			return empty, fmt.Errorf("project %d has the ID %q, which is not a project ID", i+1, p.ID)
		}
		if slices.ContainsFunc(disk.Projects[:i], func(other project) bool { return other.ID == p.ID }) {
			return empty, fmt.Errorf("the project ID %q is there more than once", p.ID)
		}
	}
	return disk, nil
}

// writeProjects replaces the file. Tests replace it to make a save fail. The
// caller holds projectSaves.
var writeProjects = saveProjects

func saveProjects(s *settings, disk projectsDisk) error {
	if err := os.MkdirAll(filepath.Dir(projectsPath(s)), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return err
	}
	return atomic(projectsPath(s), b, 0600)
}

// projectTag is the ETag of what a user can edit in a project. The state, the
// status, the box, the clock and the times are not in it, so a folder that goes
// missing, a sweep, or a change of another project leaves it as it is.
func projectTag(p project) string {
	b, _ := json.Marshal(struct {
		ID          string            `json:"id"`
		Name        string            `json:"name"`
		Path        string            `json:"path"`
		Description string            `json:"description"`
		Context     string            `json:"context"`
		Decisions   string            `json:"decisions"`
		Defaults    projectDefaults   `json:"defaults"`
		OneAtATime  bool              `json:"one_at_a_time"`
		Temporary   *projectTemporary `json:"temporary"`
	}{p.ID, p.Name, p.Path, p.Description, p.Context, p.Decisions, p.Defaults, p.OneAtATime, p.Temporary})
	return `"` + digest(b) + `"`
}

// projectsTag is the ETag of the whole stored list.
func projectsTag(disk projectsDisk) string {
	b, _ := json.Marshal(disk)
	return `"` + digest(b) + `"`
}

// loadProjects reads projects.json once, at the start. A file that cannot be
// read does not stop the service: it stays as it is, and every request about
// projects is refused until a restart reads a good one.
func (e *engine) loadProjects() {
	disk, err := readProjects(e.s)
	if err != nil {
		e.failProjects(e.s, err, "read")
		return
	}
	e.mu.Lock()
	e.projects = disk
	e.mu.Unlock()
}

// failProjects sets the fault. Nothing clears it but a restart. action is
// "read" for the file at the start, or the change that could not be saved.
func (e *engine) failProjects(s *settings, err error, action string) {
	path := projectsPath(s)
	message := "NightAgent cannot read the projects in " + path + ". Correct or move the file, then restart NightAgent. See the service log."
	if action != "read" {
		message = "NightAgent could not save the projects in " + path + ". Check the free space and permissions of the results folder, then restart NightAgent."
	}
	fault := newScheduleError(http.StatusServiceUnavailable, "projects_unavailable", message)
	e.mu.Lock()
	first := e.projectsFault == nil
	if first {
		e.projectsFault = fault
	}
	e.mu.Unlock()
	switch {
	case !first:
	case action == "read":
		events.emit(projectStateFailed, where{}, "The projects could not be loaded, so no project changes until NightAgent is restarted", fields{"file": path, "err": savedError(path, err)})
	default:
		events.emit(projectSaveFailed, where{}, "A change of the projects could not be saved", fields{"file": path, "action": action, "err": savedError(path, err)})
	}
}

// projectsNow is a copy of the list, or the fault. Entries are never changed
// in place, so the copy of the slice is enough.
func (e *engine) projectsNow() (projectsDisk, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.projectsFault != nil {
		return projectsDisk{}, e.projectsFault
	}
	return projectsDisk{Version: projectsVersion, RootID: e.projects.RootID, Projects: slices.Clone(e.projects.Projects)}, nil
}
