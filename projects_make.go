package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A project with a new empty folder is saved as creating before anything of it
// is made, and as active only when its box is finished. So a stop at any point
// leaves something that the next start can finish or undo.

// boxTime is how long the making of a box may take. Tests shorten it.
var boxTime = 10 * time.Second

// boxPlace is where the box of a project is or will be.
type boxPlace struct {
	folder string // the folder work in the box
	rootID string // the id of the projects folder
	inode  uint64 // of folder, or 0 until the box is finished
}

// makesFolder says that NightAgent makes the folder of this project itself.
func (p project) makesFolder() bool { return p.Managed && p.Origin.Kind == projectFromNothing }

// canMakeFolder refuses a folder that no prompt could work in.
func canMakeFolder(s *settings) error {
	if throughSSH(s) {
		return fieldError("invalid_project", "from", "NightAgent cannot make a folder for this project, because the harness runs on another machine through nightagent-ssh, and the folder would be on this one.")
	}
	return nil
}

// addEmptyProject adds a project with a new empty folder. wanted has every
// property but the path and the box.
func (e *engine) addEmptyProject(w http.ResponseWriter, r *http.Request, s, pending *settings, wanted project, dryRun bool) {
	started := time.Now()
	disk, err := e.changeProjects("add", func(disk projectsDisk) (projectsDisk, error) {
		if err := projectIDTaken(disk.Projects, wanted.ID); err != nil {
			return disk, err
		}
		if err := canMakeFolder(s); err != nil {
			return disk, err
		}
		if dryRun {
			place, err := inProjectsFolder(r.Context(), s, func() (boxPlace, error) { return triedBoxPlace(s, pending, disk, wanted.ID) })
			if err != nil {
				return disk, err
			}
			wanted.Path = place.folder
			return disk, errNotSaved
		}
		token, err := newToken()
		if err != nil {
			return disk, err
		}
		place, err := inProjectsFolder(r.Context(), s, func() (boxPlace, error) { return newBoxPlace(s, pending, disk, wanted.ID, false) })
		if err != nil {
			return disk, err
		}
		wanted.State, wanted.Path, wanted.Box = projectCreating, place.folder, &projectBox{Token: token}
		disk.RootID = place.rootID
		disk.Projects = append(disk.Projects, wanted)
		return disk, nil
	})
	switch {
	case err != nil:
		refuseMake(w, r, err)
	case dryRun:
		respond(w, projectAdded{projectItem{project: wanted, Status: projectStatus{Folder: projectFolderStatus(folderMissing)}}, []string{}})
	default:
		e.makeProject(w, r, "add", s, disk, wanted, started, http.StatusCreated)
	}
}

// retryProject makes the folder of a project that failed, with the same token,
// so that it takes what an earlier try finished late.
func (e *engine) retryProject(w http.ResponseWriter, r *http.Request, id string) {
	started := time.Now()
	if err := readScheduleBody(w, r, &struct{}{}); err != nil {
		respondError(w, r, err)
		return
	}
	sent, err := requiredTag(r)
	if err != nil {
		respondError(w, r, err)
		return
	}
	e.mu.Lock()
	s, pending := e.s, e.pending
	e.mu.Unlock()
	var again project
	disk, err := e.changeProjects("retry", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.State != projectStateRemoved })
		if i < 0 {
			return disk, projectNotFound()
		}
		again = disk.Projects[i]
		switch {
		case projectTag(again) != `"`+sent+`"`:
			return disk, projectRevisionChanged()
		case !again.makesFolder() || again.State != projectFailed || again.Box == nil:
			return disk, newScheduleError(http.StatusConflict, "not_ready", "Only a project whose new folder could not be made can be tried again.")
		}
		if err := canMakeFolder(s); err != nil {
			return disk, err
		}
		place, err := inProjectsFolder(r.Context(), s, func() (boxPlace, error) { return newBoxPlace(s, pending, disk, id, true) })
		if err != nil {
			return disk, err
		}
		again.State, again.Path = projectCreating, place.folder
		disk.RootID = place.rootID
		disk.Projects = slices.Clone(disk.Projects)
		disk.Projects[i] = again
		return disk, nil
	})
	if err != nil {
		refuseMake(w, r, err)
		return
	}
	e.makeProject(w, r, "retry", s, disk, again, started, http.StatusOK)
}

// refuseMake answers a create that saved nothing. The answer leaves out why the
// projects folder cannot be used, so that is logged.
func refuseMake(w http.ResponseWriter, r *http.Request, err error) {
	var issue *scheduleError
	if errors.As(err, &issue) && issue.Code == "root_unavailable" {
		failedRequest(r, issue.Status, err)
	}
	respondError(w, r, err)
}

// inProjectsFolder runs a look at the projects folder, whose disk may not answer.
func inProjectsFolder(ctx context.Context, s *settings, do func() (boxPlace, error)) (boxPlace, error) {
	return inFolderTime(ctx, "projects folder "+folderPath(s, "projects"), func(context.Context) (boxPlace, error) { return do() })
}

// newBoxPlace is the place for the box of a project, in a projects folder that
// NightAgent may use. The first time it makes that folder. Unless it is tried
// again, nothing may be at the place yet.
func newBoxPlace(s, pending *settings, disk projectsDisk, id string, again bool) (boxPlace, error) {
	root, disk, err := managedRoot(s, pending, disk)
	if err != nil {
		return boxPlace{}, err
	}
	defer func() { _ = root.Close() }()
	if !again {
		if err = boxPlaceFree(root, id); err != nil {
			return boxPlace{}, err
		}
	}
	return boxPlace{folder: filepath.Join(root.Name(), id, boxWork), rootID: disk.RootID}, boxStep("mark")
}

// triedBoxPlace is newBoxPlace without making or writing anything.
func triedBoxPlace(s, pending *settings, disk projectsDisk, id string) (boxPlace, error) {
	if disk.RootID == "" { // then the folder is empty or is not there
		real, err := checkFirstRoot(s, pending, disk)
		return boxPlace{folder: filepath.Join(real, id, boxWork)}, err
	}
	root, err := openManagedRoot(s, disk)
	if err != nil {
		return boxPlace{}, err
	}
	defer func() { _ = root.Close() }()
	return boxPlace{folder: filepath.Join(root.Name(), id, boxWork)}, boxPlaceFree(root, id)
}

func boxPlaceFree(root *os.Root, id string) error {
	_, err := root.Lstat(id)
	switch {
	case err == nil:
		return newScheduleError(http.StatusConflict, "folder_taken", "The projects folder "+root.Name()+" already has something with the name "+id+". Send another id.").at("id")
	case !errors.Is(err, fs.ErrNotExist):
		return knownRootRefused(root.Name(), err)
	}
	return nil
}

// makeProject makes the box of a project that was saved as creating, saves how
// that went and answers. action names the request in the log. A client that goes
// away does not stop it.
func (e *engine) makeProject(w http.ResponseWriter, r *http.Request, action string, s *settings, disk projectsDisk, p project, started time.Time, status int) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), boxTime)
	defer cancel()
	place, failed := boxInTime(ctx, s, p.ID, func() (boxPlace, error) { return makeBoxIn(s, disk, p) })
	ended := p.made(place, failed) // a create that is late still reads p
	_, err := e.changeProjects(action, func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(q project) bool {
			return q.ID == p.ID && q.State == projectCreating && q.Box != nil && q.Box.Token == p.Box.Token
		})
		if i < 0 {
			return disk, errProjectChanged
		}
		disk.Projects[i] = ended
		return disk, nil
	})
	switch {
	case err != nil && failed != nil:
		respondError(w, r, fmt.Errorf("%w, after the folder of the project could not be made: %v", err, failed))
	case err != nil:
		respondError(w, r, err)
	case failed != nil:
		emitProjectCreateFailed(ended, stageOf(failed), failed)
		issue := newScheduleError(http.StatusServiceUnavailable, "create_failed", boxProblem(folderPath(s, "projects"), p, failed)+" The project is in the list as not made. Correct this, then press Try again there.")
		issue.Retryable = true
		respondError(w, r, issue)
	default:
		emitProjectCreated(ended, time.Since(started))
		respondAdded(w, projectAdded{projectItems(r.Context(), []project{ended}, warnDaysOf(s))[0], []string{}}, status)
	}
}

// made is the project after its box was made or failed.
func (p project) made(place boxPlace, failed error) project {
	if failed != nil {
		p.State = projectFailed
		return p
	}
	p.State, p.Path, p.Box = projectActive, place.folder, &projectBox{Token: p.Box.Token, Inode: place.inode}
	return p
}

// boxKey is the key of a box in folderWork. All that makes or clears a box uses
// it, so that one that is late never works beside the next one.
func boxKey(s *settings, id string) string {
	return "box " + filepath.Join(folderPath(s, "projects"), id)
}

// boxInTime runs work on the box of one project, but not longer than ctx.
func boxInTime(ctx context.Context, s *settings, id string, do func() (boxPlace, error)) (boxPlace, error) {
	var place boxPlace
	if err := folderWork.answer(ctx, boxKey(s, id), func() (err error) { place, err = do(); return err }); err != nil {
		return boxPlace{}, err // place belongs to do, which can still run
	}
	return place, nil
}

// makeBoxIn makes the box of the project in the projects folder of the list.
func makeBoxIn(s *settings, disk projectsDisk, p project) (boxPlace, error) {
	root, err := openManagedRoot(s, disk)
	if err != nil {
		return boxPlace{}, &boxError{"root", err}
	}
	defer func() { _ = root.Close() }()
	if err = boxStep("root"); err != nil {
		return boxPlace{}, &boxError{"root", err}
	}
	inode, err := makeBox(root, p.ID, p.Box.Token)
	return boxPlace{folder: filepath.Join(root.Name(), p.ID, boxWork), inode: inode}, err
}

// finishBoxIn takes the box that a create finished before NightAgent stopped.
// Else it clears what the create left.
func finishBoxIn(s *settings, disk projectsDisk, p project) (boxPlace, error) {
	if p.Box == nil { // an edit by hand
		return boxPlace{}, errBoxMissing
	}
	root, err := openManagedRoot(s, disk)
	if err != nil {
		return boxPlace{}, err
	}
	defer func() { _ = root.Close() }()
	if err = boxStep("start"); err != nil {
		return boxPlace{}, err
	}
	inode, err := takeBox(root, p.ID, p.Box.Token)
	if err != nil {
		return boxPlace{}, errors.Join(err, clearStaging(root, stagingOf(p.Box.Token)))
	}
	return boxPlace{folder: filepath.Join(root.Name(), p.ID, boxWork), inode: inode}, nil
}

// finishProjects ends the creates that the last stop cut short: a project whose
// box is finished becomes active, and any other one failed. Only the service
// calls it, before any step begins. Without such a project it looks at nothing.
// All looks together take no longer than boxTime.
func (e *engine) finishProjects() {
	disk, err := e.projectsNow()
	if err != nil {
		return // the log has it, and nothing changes until a restart
	}
	e.mu.Lock()
	s := e.s
	e.mu.Unlock()
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), boxTime)
	defer cancel()
	ended, causes := map[string]project{}, map[string]error{}
	for _, p := range disk.Projects {
		if !p.makesFolder() || p.State != projectCreating && p.State != projectFailed {
			continue
		}
		place, failed := boxInTime(ctx, s, p.ID, func() (boxPlace, error) { return finishBoxIn(s, disk, p) })
		if failed != nil && p.State == projectFailed {
			continue // it stays as it is, and a Retry says what is still wrong
		}
		ended[p.ID], causes[p.ID] = p.made(place, failed), failed
	}
	if len(ended) == 0 {
		return
	}
	// A look that is late still reads disk, so the result has a name of its own.
	saved, err := e.changeProjects("start", func(disk projectsDisk) (projectsDisk, error) {
		for i, p := range disk.Projects {
			if next, ok := ended[p.ID]; ok {
				disk.Projects[i] = next
			}
		}
		return disk, nil
	})
	if err != nil {
		return // project.save_failed says it, and the next start tries again
	}
	for _, p := range saved.Projects {
		failed, ok := causes[p.ID]
		switch {
		case ok && failed != nil:
			emitProjectCreateFailed(p, "start", failed)
		case ok:
			emitProjectCreated(p, time.Since(started))
		}
	}
}

// stageOf is the point of a create where the error happened.
func stageOf(err error) string {
	var at *boxError
	switch {
	case errors.As(err, &at):
		return at.stage
	case errors.Is(err, context.DeadlineExceeded):
		return "no_answer"
	}
	return "root"
}

// boxProblem says for a person why the box could not be made in the projects
// folder at path.
func boxProblem(path string, p project, err error) string {
	var issue *scheduleError
	switch {
	case errors.As(err, &issue): // the projects folder itself
		return issue.Message
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("The projects folder %s did not answer within %s. Check that the disk or the network share is there.", path, boxTime)
	case errors.Is(err, errBoxOther):
		return "The projects folder " + path + " already has something with the ID of this project that NightAgent did not make for it."
	case errors.Is(err, errStagingUsed):
		return "The folder " + filepath.Join(path, stagingOf(p.Box.Token)) + " was not finished, and it has something that NightAgent did not put there. Look at it, then remove it yourself."
	}
	return rootProblem(path, err)
}
