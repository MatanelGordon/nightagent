package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"syscall"
	"time"
)

// A harness keeps its sessions by folder, so a session goes on only in the
// folder it worked in. Each step pins that folder in run.json.

// projectMovedNote is the note of a step whose session stayed in another folder.
const projectMovedNote = "The folder of the project changed, so a new session starts"

// stepProject is the project of a step, as run.json pins it. Path and Inode are
// of the folder of the project. With Workdir they say where the saved session
// worked. A pin is never changed in place.
type stepProject struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Machine string `json:"machine"` // "" is this machine
	Path    string `json:"path"`
	Inode   uint64 `json:"inode,omitempty"` // 0 until the folder was looked at
	// Workdir is the folder in the project that the harness works in, with its
	// links followed, or "" for the folder of the project itself. It has no inode:
	// a checkout of another branch and back makes such a folder again.
	Workdir string `json:"workdir,omitempty"`
	Problem string `json:"problem,omitempty"` // why the project could not be used
}

// pinOf is the pin of a project with what is known of it. place is empty when
// nobody looked at the folder.
func pinOf(id string, p project, place projectPlace, problem *projectProblem) stepProject {
	pin := stepProject{ID: id, Name: p.Name, Machine: p.Machine, Path: p.Path, Inode: place.inode}
	if place.folder != p.Path {
		pin.Workdir = place.folder
	}
	if problem != nil {
		pin.Problem = problem.text
	}
	return pin
}

// pinAtStart is the pin of a step of a new run, or nil for a prompt without a
// project. The caller holds e.mu, so nothing looks at the disk and the pin has
// no inode yet.
func (e *engine) pinAtStart(o overrides) *stepProject {
	id, err := o.projectID()
	if id == "" || err != nil {
		return nil
	}
	p, problem := listedProject(e.s, e.projects.Projects, e.projectsFault, o)
	pin := pinOf(id, p, projectPlace{}, problem)
	return &pin
}

// elsewhere says that now is another folder than the pinned one. What is not
// known of the pinned folder says nothing.
func (pin *stepProject) elsewhere(now stepProject) bool {
	if pin == nil || pin.Path == "" {
		return false
	}
	if pin.Machine != now.Machine || pin.Path != now.Path {
		return true
	}
	looked := pin.Inode != 0 && now.Inode != 0
	return looked && (pin.Inode != now.Inode || pin.Workdir != now.Workdir)
}

// projectMoved says that the list has another folder for the project of the
// step than its pin. The caller holds e.mu.
func (e *engine) projectMoved(p *step) bool {
	if p.Project == nil || e.projectsFault != nil {
		return false
	}
	i := slices.IndexFunc(e.projects.Projects, func(q project) bool { return q.ID == p.Project.ID && q.State == projectActive })
	return i >= 0 && p.Project.elsewhere(pinOf(p.Project.ID, e.projects.Projects[i], projectPlace{}, nil))
}

// pinProject keeps on the step the folder that its attempt is about to work in,
// in run.json first. A saved session of another folder is dropped with it, also
// from in. A step that was canceled meanwhile is left as it is. A state that
// cannot be saved is an error: the harness is not started.
func (e *engine) pinProject(ctx context.Context, s *settings, j job, in *attemptInput, pin stepProject) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil {
		return nil
	}
	p := r.getStep(j.step)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case terminal(p.Status):
		return context.Canceled
	case p.Project != nil && *p.Project == pin:
		return nil
	}
	before := *p
	before.Events = slices.Clone(p.Events)
	lost := in.session != "" && p.Project.elsewhere(pin)
	p.Project = &pin
	if lost && !e.dropSession(s, r, p) || !lost && e.persist(r) != nil {
		*p = before
		in.cancel(errStateNotSaved)
		return errStateNotSaved
	}
	if lost {
		in.session, in.told = "", nil
	}
	return nil
}

// dropSession saves the step without its session and says why, or reports
// false. The step is at work before and after it.
func (e *engine) dropSession(s *settings, r *run, p *step) bool {
	p.Session, p.Told = "", nil
	return transition(r, p, change{
		event: stepSessionLost, state: "running", note: projectMovedNote,
		message: stepTitle(p) + " starts a new session, because the folder of its project is another one than before",
		fields:  fields{"harness": harnessName(s), "err": "the folder of the project is another one than before"},
		save:    func() error { return e.persist(r) },
	}, time.Now())
}

// pinProblem keeps on the step why its project cannot be used now. The place of
// the pin stays, because the saved session worked there. The end of the attempt
// saves it.
func (e *engine) pinProblem(j job, pin stepProject) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := e.getRun(j.run)
	if r == nil || r.getStep(j.step) == nil || pin.ID == "" {
		return
	}
	p := r.getStep(j.step)
	if terminal(p.Status) {
		return
	}
	if p.Project != nil && p.Project.Path != "" {
		problem := pin.Problem
		pin = *p.Project
		pin.Problem = problem
	}
	p.Project = &pin
}

// folderInode is the inode of the folder at path, or 0 when it has none.
func folderInode(path string) uint64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return inodeOf(info)
}

func inodeOf(info os.FileInfo) uint64 {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return stat.Ino
	}
	return 0
}

// errProjectChanged says that a project is not as it was when it was looked at.
var errProjectChanged = errors.New("the project changed since it was looked at")

// projectStarts saves that an attempt begins in the project, as long as it is
// still the one that was looked at. The caller does not hold e.mu.
func (e *engine) projectStarts(found project) error {
	_, err := e.changeProjects("run", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(p project) bool {
			return p.ID == found.ID && p.State == projectActive && p.Path == found.Path && p.Machine == found.Machine
		})
		if i < 0 {
			return disk, errProjectChanged
		}
		return ranNow(disk, i), nil
	})
	return err
}

// projectRan saves that an attempt in the project of the prompt ended. An entry
// that was removed meanwhile stays as it is. The caller does not hold e.mu.
func (e *engine) projectRan(o overrides) {
	id, err := o.projectID()
	if id == "" || err != nil {
		return
	}
	// A save that fails is in the log and stops the projects. The attempt has
	// its outcome already, and keeps it.
	_, _ = e.changeProjects("run", func(disk projectsDisk) (projectsDisk, error) {
		i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id && p.State == projectActive })
		if i < 0 {
			return disk, errNotSaved
		}
		return ranNow(disk, i), nil
	})
}

// ranNow is the list with the time of now as last_run_at of the project at i.
func ranNow(disk projectsDisk, i int) projectsDisk {
	now := projectNow().UTC().Truncate(time.Second)
	disk.Projects = slices.Clone(disk.Projects)
	disk.Projects[i].LastRunAt = &now
	return disk
}
