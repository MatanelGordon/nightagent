package main

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"time"
)

// projectChange is the body of PUT /api/projects/{id}. It replaces what can
// be edited. A pointer tells a property that was left out from one that was
// sent empty. The properties that cannot change may be sent with the value
// that they have.
type projectChange struct {
	ID          *string           `json:"id"`
	Machine     *string           `json:"machine"`
	Managed     *bool             `json:"managed"`
	Origin      *projectOrigin    `json:"origin"`
	Name        *string           `json:"name"`
	Path        *string           `json:"path"`
	Description string            `json:"description"`
	Context     string            `json:"context"`
	Decisions   string            `json:"decisions"`
	Defaults    projectDefaults   `json:"defaults"`
	OneAtATime  *bool             `json:"one_at_a_time"`
	Temporary   *projectTemporary `json:"temporary"`
}

func projectRevisionChanged() *scheduleError {
	return newScheduleError(http.StatusPreconditionFailed, "revision_changed", "This project changed since it was opened. Read it again and repeat your change.")
}

// sameOrigin compares the time of an origin as a moment, not as text.
func sameOrigin(a, b projectOrigin) bool {
	if a.Kind != b.Kind || a.URL != b.URL || (a.At == nil) != (b.At == nil) {
		return false
	}
	return a.At == nil || a.At.Equal(*b.At)
}

// fixedFieldError refuses a fixed property that was sent with another value.
func (in projectChange) fixedFieldError(old project) error {
	refuse := func(field string) error {
		return fieldError("invalid_project", field, "The "+field+" of a project cannot change. Leave it out, or send it as it is.")
	}
	switch {
	case in.ID != nil && *in.ID != old.ID:
		return refuse("id")
	case in.Machine != nil && *in.Machine != old.Machine:
		return refuse("machine")
	case in.Managed != nil && *in.Managed != old.Managed:
		return refuse("managed")
	case in.Origin != nil && !sameOrigin(*in.Origin, old.Origin):
		return refuse("origin")
	}
	return nil
}

// checkTemporary says whether old can have the temporary of the change. Only a
// folder that NightAgent made can be temporary or have a managed context.
func (in projectChange) checkTemporary(old project) error {
	switch {
	case !old.Managed:
		return checkUnmanaged(in.Temporary, in.Context)
	case in.Temporary != nil && (in.Temporary.Days < 1 || in.Temporary.Days > 365):
		return fieldError("invalid_project", "temporary.days", "A temporary project is deleted after 1 to 365 days.")
	}
	return nil
}

// fieldsOf returns old with what the change replaces, except for the path.
func (in projectChange) fieldsOf(old project) (project, error) {
	if in.Name == nil {
		return project{}, fieldError("invalid_project", "name", "Give the project a name.")
	}
	name, err := checkProjectName(*in.Name)
	if err != nil {
		return project{}, err
	}
	if err = in.checkTemporary(old); err != nil {
		return project{}, err
	}
	if err = checkProjectDetails(in.Description, in.Context, in.Decisions, in.Defaults); err != nil {
		return project{}, err
	}
	next := old.withDetails(in.Description, in.Context, in.Decisions, in.Defaults, in.OneAtATime)
	next.Name = name
	next.Temporary = nil
	if in.Temporary != nil {
		days := *in.Temporary
		next.Temporary = &days
	}
	return next, nil
}

// projectChanges names the properties that differ, in a fixed order.
func projectChanges(a, b project) []string {
	names := []string{}
	for _, c := range []struct {
		name string
		same bool
	}{
		{"name", a.Name == b.Name},
		{"path", a.Path == b.Path},
		{"description", a.Description == b.Description},
		{"context", a.Context == b.Context},
		{"decisions", a.Decisions == b.Decisions},
		{"defaults", reflect.DeepEqual(a.Defaults, b.Defaults)},
		{"one_at_a_time", a.OneAtATime == b.OneAtATime},
		{"temporary", reflect.DeepEqual(a.Temporary, b.Temporary)},
	} {
		if !c.same {
			names = append(names, c.name)
		}
	}
	return names
}

// changedPath gives next its folder. The stored path is not looked at again,
// so a project whose folder is gone can still be edited. Another path gets the
// checks of an add, without the project itself.
func changedPath(ctx context.Context, s, pending *settings, disk projectsDisk, old, next project, sent *string) (project, []string, error) {
	switch {
	case sent == nil:
		return next, nil, fieldError("invalid_project", "path", "Send the full path of the folder, such as /srv/shop.")
	case *sent == old.Path:
		return next, []string{}, nil
	case old.Managed:
		return next, nil, fieldError("invalid_project", "path", "The folder of a project that NightAgent made cannot move.")
	}
	others := slices.DeleteFunc(slices.Clone(disk.Projects), func(p project) bool { return p.ID == old.ID })
	checked, err := inFolderTime(ctx, "project "+*sent, func(ctx context.Context) (projectAdded, error) {
		return checkProject(ctx, s, pending, others, next, *sent)
	})
	return checked.project, checked.Warnings, err
}

// changeProject replaces what can be edited of a project. Under the lock of
// the projects it checks the tag, so that of two changes with one tag only one
// is kept. A change that changes nothing is answered and not saved.
func (e *engine) changeProject(w http.ResponseWriter, r *http.Request, s, pending *settings, id string) {
	if err := projectAddressID(id); err != nil {
		respondError(w, r, err)
		return
	}
	var in projectChange
	if err := readScheduleBody(w, r, &in); err != nil {
		respondError(w, r, err)
		return
	}
	sent, err := requiredTag(r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	var edited project
	var changes, warnings []string
	_, err = e.changeProjects("change", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.State != projectStateRemoved })
		if i < 0 {
			return disk, projectNotFound()
		}
		old := disk.Projects[i]
		switch {
		case projectTag(old) != `"`+sent+`"`:
			return disk, projectRevisionChanged()
		case old.State != projectActive:
			return disk, newScheduleError(http.StatusConflict, "not_ready", "This project is not ready to change yet. Try again when it is active.")
		}
		if err := in.fixedFieldError(old); err != nil {
			return disk, err
		}
		next, err := in.fieldsOf(old)
		if err != nil {
			return disk, err
		}
		if next, warnings, err = changedPath(r.Context(), s, pending, disk, old, next, in.Path); err != nil {
			return disk, err
		}
		edited, changes = next, projectChanges(old, next)
		if len(changes) == 0 {
			edited = old
			return disk, errNotSaved
		}
		edited.Edited = projectNow().UTC().Truncate(time.Second)
		list := slices.Clone(disk.Projects)
		list[i] = edited
		return projectsDisk{Version: projectsVersion, Projects: list}, nil
	})
	if err != nil {
		respondError(w, r, err)
		return
	}
	if len(changes) > 0 {
		events.emit(projectChanged, where{}, edited.Name+" was changed", fields{"project": edited.ID, "changes": changes})
	}
	// The folder is looked at after the save, so that the lock is not held for it.
	w.Header().Set("ETag", projectTag(edited))
	respond(w, projectAdded{projectItems(r.Context(), []project{edited})[0], nonNil(warnings)})
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
