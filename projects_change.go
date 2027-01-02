package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	if !old.Managed {
		return checkUnmanaged(in.Temporary, in.Context)
	}
	return checkTemporaryDays(in.Temporary)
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
	if (next.Temporary == nil) != (old.Temporary == nil) { // what was known belongs to the time before
		next.Clock = nil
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
	gate := &projectGate{}
	_, err = e.changeUnused("change", gate, func(disk projectsDisk) (projectsDisk, error) {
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
		if edited.Path != old.Path { // a run must not go on in another folder
			*gate = projectGate{id: id, path: true}
		}
		edited.Edited = projectNow().UTC().Truncate(time.Second)
		list := slices.Clone(disk.Projects)
		list[i] = edited
		disk.Projects = list
		return disk, nil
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
	respond(w, projectAdded{e.withUse(projectItems(r.Context(), []project{edited}, warnDaysOf(s)))[0], warnings})
}

// heldSchedules are the schedules on the disk. Until release nobody saves one.
type heldSchedules struct {
	found   map[string]definition
	unknown string // why there can be more, or ""
	release func()
}

// holdSchedules reads the schedules while it holds the lock of their files. It
// waits no longer than twice folderCheckTime, because a dead share never answers:
// a look that is late gives the lock back by itself. The caller does not hold e.mu,
// which comes after that lock.
func (e *engine) holdSchedules() heldSchedules {
	e.mu.Lock()
	r := e.recurring
	e.mu.Unlock()
	if r == nil {
		return heldSchedules{unknown: schedulesOff, release: func() {}}
	}
	limit, answer := 2*folderCheckTime, make(chan heldSchedules, 1)
	go func() {
		r.files.Lock()
		held := r.onDisk()
		held.release = r.files.Unlock
		answer <- held
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case held := <-answer:
		return held
	case <-timer.C:
		go func() { (<-answer).release() }()
		return heldSchedules{unknown: fmt.Sprintf("The folder of the schedules did not answer within %s. Check that the disk or the network share is there.", limit), release: func() {}}
	}
}

// onDisk reads the folder of the schedules, after it finished the saves that were
// cut short there. The folder is compared before and after, because a share can go
// away meanwhile. The caller holds r.files.
func (r *recurring) onDisk() heldSchedules {
	if !r.opened() {
		return heldSchedules{unknown: schedulesElsewhere}
	}
	if recoverTransactions(r.root) != nil {
		return heldSchedules{unknown: schedulesUnreadable}
	}
	found, _, err := scanSchedules(r.root)
	if err != nil {
		return heldSchedules{unknown: schedulesUnreadable}
	}
	schedulesScanned()
	held, transactions := heldSchedules{found: found}, filepath.Join(r.root, transactionsFolder)
	saves, err := os.ReadDir(transactions)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		held.unknown = schedulesUnreadable
	}
	for _, save := range saves {
		if id, old := strings.CutSuffix(save.Name(), replacedSuffix); old {
			held.unknown = "An earlier save of the schedule " + id + " is unfinished. Keep what you need from its folders in " + transactions + ", then remove them."
		}
	}
	switch {
	case !r.opened():
		held.unknown = schedulesElsewhere
	case r.away:
		held.unknown = schedulesAway
	}
	return held
}

// schedulesScanned is a test hook: a look at the disk has read the schedules.
var schedulesScanned = func() {}

// opened says that root is still the folder that is held open. A share
// that is not mounted leaves another one, which can have a lock file of its own. The
// folder itself is compared, so that a lock file that somebody removed changes nothing.
// The caller holds r.files.
func (r *recurring) opened() bool {
	return r.folder != nil && isFolderAt(r.folder, r.root)
}

// isFolderAt says that the open folder is the one at the path.
func isFolderAt(folder *os.File, path string) bool {
	held, err := folder.Stat()
	if err != nil {
		return false
	}
	there, err := os.Stat(path)
	return err == nil && os.SameFile(held, there)
}

// projectGate names a project that nothing may use when its change is saved. An
// empty ID is no gate.
type projectGate struct {
	id   string
	path bool // only its folder changes, so only unfinished runs are in the way
}

// projectTextsRead is a test hook: a change has read the texts of the users and has
// not taken e.mu yet.
var projectTextsRead = func() {}

// keepKnownPrompts puts the prompt of the last scan in place of one that is missing
// or empty on the disk: an editor can be saving it just now, and the new text can
// name another project. The next scans accept the change when it stays. The caller
// holds e.mu.
func (e *engine) keepKnownPrompts(uses *projectUses, found map[string]definition) {
	if e.recurring == nil {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(found)) {
		d, item := found[id], e.recurring.items[id]
		if d.unsafe() || item == nil || len(bytes.TrimSpace(d.Files.Prompt)) > 0 || len(bytes.TrimSpace(item.definition.Files.Prompt)) == 0 {
			continue
		}
		d.Files.Prompt = item.definition.Files.Prompt
		found[id] = d
		uses.doubt("The prompt of the schedule " + id + " is being changed. Try again in a moment.")
	}
}

// addAllUsers adds all that uses a project, and what cannot be known for sure. found
// is from readProjectTexts. The caller holds the files of the schedules, which are
// held, and e.mu.
func (e *engine) addAllUsers(uses *projectUses, found map[string]foundText, held heldSchedules) {
	e.addRuns(uses, found)
	e.addQueue(uses, found)
	e.keepKnownPrompts(uses, held.found)
	uses.addSchedules(held.found)
	uses.doubt(held.unknown)
}

// saveUnused saves next, unless something uses the project of the gate. If that
// cannot be known for sure, the project counts as in use. The look and the save are
// one step under e.mu, so that no user is added between them. The locks are taken
// in the order projectSaves (the caller), recurring.files, e.mu.
func (e *engine) saveUnused(s *settings, gate projectGate, next projectsDisk) (refused *scheduleError, err error) {
	var held heldSchedules
	if !gate.path {
		held = e.holdSchedules()
		defer held.release()
	}
	uses, found := &projectUses{byID: map[string]*projectUse{}}, e.readProjectTexts()
	projectTextsRead()
	e.mu.Lock()
	defer e.mu.Unlock()
	if gate.path {
		e.addRuns(uses, found)
	} else {
		e.addAllUsers(uses, found, held)
	}
	if use := uses.of(gate.id); use.used() {
		return projectInUse(use, gate.path), nil
	}
	if err = writeProjects(s, next); err == nil {
		e.projects = next
	}
	return nil, err
}

// projectInUse is the refusal, whose sentence is enough without the list.
func projectInUse(use *projectUse, path bool) *scheduleError {
	nothing, kept := "nothing uses this project", "it was not removed"
	if path {
		nothing, kept = "no unfinished run uses this project", "its folder was not changed"
	}
	var runs, stopping, prompts, schedules []string
	for _, r := range use.Runs {
		switch {
		case r.Stopping:
			stopping = append(stopping, r.Step+" of run "+r.Run)
		case !slices.Contains(runs, r.Run):
			runs = append(runs, r.Run)
		}
	}
	for _, q := range use.Queue {
		prompts = append(prompts, q.Name)
	}
	for _, s := range use.Schedules {
		if !s.Enabled {
			s.Name += " (off)"
		}
		schedules = append(schedules, s.Name)
	}
	var says []string
	say := func(names []string, one, many string) {
		switch {
		case len(names) == 1:
			says = append(says, fmt.Sprintf(one, names[0]))
		case len(names) > 1:
			says = append(says, fmt.Sprintf(many, firstThree(names, ", ", " and %d more")))
		}
	}
	say(runs, "An unfinished run uses it: %s. Wait until it ends, or cancel it.", "Unfinished runs use it: %s. Wait until they end, or cancel them.")
	say(stopping, "A canceled step still works in it: %s. Wait until its harness has stopped. If it does not stop, restart NightAgent.", "Canceled steps still work in it: %s. Wait until their harnesses have stopped. If they do not stop, restart NightAgent.")
	say(prompts, "A prompt of the chain uses it: %s. Remove it or choose another project for it.", "Prompts of the chain use it: %s. Remove them or choose another project for them.")
	say(schedules, "A schedule uses it: %s. Change its prompt.", "Schedules use it: %s. Change their prompts.")
	message := "This project is in use, so " + kept + ". " + strings.Join(says, " ")
	unknown := firstThree(use.Unknown, " ", " There are %d more reasons.")
	switch {
	case len(says) == 0:
		message = "NightAgent cannot be sure that " + nothing + ", so " + kept + ": " + unknown
	case unknown != "":
		message += " NightAgent also cannot be sure that nothing else uses it: " + unknown
	}
	refused := newScheduleError(http.StatusConflict, "project_in_use", message)
	if path {
		refused = refused.at("path")
	}
	refused.InUse = use
	return refused
}

// firstThree joins up to three texts. more says how many are left out.
func firstThree(texts []string, between, more string) string {
	if len(texts) <= 3 {
		return strings.Join(texts, between)
	}
	return strings.Join(texts[:3], between) + fmt.Sprintf(more, len(texts)-3)
}
