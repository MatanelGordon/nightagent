package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"
)

// A prompt that names a project works in the folder of that project, or its
// attempt ends. It never works in another folder: an agent that nobody watches
// does more harm in the wrong place than a step that failed.

// errProjectID is the issue of a project: that is no project ID.
var errProjectID = errors.New("project must be the ID of a project, such as web-shop, or empty")

// projectID is project of the front matter, or "" for no project: a missing
// key, nothing, null, ~ or "". Any other value counts by its text, so that the
// IDs null and true can be written.
func (o overrides) projectID() (id string, err error) {
	node := o.Project
	if node.Kind == yaml.AliasNode { // a yaml.Node field gets the alias, not what it stands for
		node = *node.Alias
	}
	switch {
	case node.Kind == 0:
		return "", nil
	case node.Kind != yaml.ScalarNode:
		return "", errProjectID
	case node.Value == "", node.ShortTag() == "!!null" && slices.Contains([]string{"~", "null", "Null", "NULL"}, node.Value):
		return "", nil
	case !sourceIDPattern.MatchString(node.Value) || reservedProjectID(node.Value):
		return "", errProjectID
	}
	return node.Value, nil
}

// hasProject says that the prompt names a project, also by a value that is no ID.
func (o overrides) hasProject() bool {
	id, err := o.projectID()
	return id != "" || err != nil
}

// projectIssue is what is wrong with project of a prompt, or with its workdir
// beside a project, or "". Whether the project exists is asked when it runs: a
// prompt can wait longer than a project lives.
func projectIssue(o overrides) string {
	id, err := o.projectID()
	switch {
	case err != nil:
		return err.Error()
	case id != "" && o.Workdir != "" && !filepath.IsLocal(o.Workdir):
		return "workdir must be a folder inside the project"
	}
	return ""
}

// projectProblem is why the project of a prompt cannot be used.
type projectProblem struct {
	why  string // for the event
	path string // the folder it is about, or ""
	text string // for a person
}

// attemptWorkdir is the folder that an attempt works in. Without a project it
// is stepWorkdir, without a look at the disk. With one it is the folder of the
// project, or the workdir in it, as it was checked just now, and both the
// project and the step have a record of it by then (projects_pin.go). in gets
// that project and its defaults. When the session of in worked in another
// folder, in has none any more. It looks at the disk, so it runs outside the
// lock of the engine.
func (e *engine) attemptWorkdir(ctx context.Context, s *settings, j job, in *attemptInput, o overrides) (string, error) {
	if !o.hasProject() {
		return stepWorkdir(s, o), nil
	}
	for {
		p, place, problem := e.projectWorkdir(ctx, s, o)
		switch {
		case ctx.Err() != nil: // canceled, or NightAgent stops: that says nothing about the project
			return "", ctx.Err()
		case problem != nil:
			return "", e.projectRefused(j, o, p, problem)
		}
		if e.projectStarts(p) != nil {
			continue // the list changed since, or cannot be saved: the next look says which
		}
		in.project, in.defaults = p, p.Defaults
		return place.folder, e.pinProject(ctx, s, j, in, pinOf(p.ID, p, place, nil))
	}
}

// projectRefused is the reason of an attempt whose project cannot be used, in
// the log and on the step too.
func (e *engine) projectRefused(j job, o overrides, p project, problem *projectProblem) error {
	id, _ := o.projectID()
	reason := "was not started, because its project " + id + " cannot be used: " + problem.text
	err := errors.New("the prompt " + reason)
	f := fields{"project": id, "why": problem.why, "err": err}
	if problem.path != "" {
		f["path"] = problem.path
	}
	e.pinProblem(j, pinOf(id, p, projectPlace{}, problem))
	events.emit(projectUnavailable, where{Run: j.run, Step: j.step}, outputName(j.step, "")+" "+reason, f)
	return err
}

func (e *engine) projectWorkdir(ctx context.Context, s *settings, o overrides) (project, projectPlace, *projectProblem) {
	disk, fault := e.projectsNow()
	p, problem := listedProject(s, disk.Projects, fault, o)
	if problem != nil {
		return p, projectPlace{}, problem
	}
	place, problem := lookedUpProject(ctx, s, p, o.Workdir)
	return p, place, problem
}

// listedProject is the project that the prompt names, with what the list knows
// of it, and why it cannot be used, or nil. fault is why there is no list. It
// does not look at the disk and takes no lock, so the start uses it too.
func listedProject(s *settings, list []project, fault error, o overrides) (project, *projectProblem) {
	id, err := o.projectID()
	switch {
	case err != nil:
		return project{}, &projectProblem{why: "unknown", text: err.Error()}
	case fault != nil:
		return project{}, &projectProblem{why: "list_unreadable", text: fault.Error()}
	}
	i := slices.IndexFunc(list, func(p project) bool { return p.ID == id })
	if i < 0 {
		return project{}, &projectProblem{why: "unknown", text: "there is no project with this ID"}
	}
	p := list[i]
	switch {
	case p.State != projectActive:
		return p, projectStateProblem(p.State)
	case p.Machine != "":
		return p, &projectProblem{why: "machine", text: "its folder is on another machine, where this release cannot work"}
	case throughSSH(s):
		return p, &projectProblem{why: "ssh", text: "the harness runs on another machine through nightagent-ssh, and the folder is on this one"}
	}
	return p, nil
}

// projectStateProblem is why a project that is not active cannot be used.
func projectStateProblem(state string) *projectProblem {
	switch state {
	case projectStateRemoved:
		return &projectProblem{why: "removed", text: "it was removed"}
	case projectTrashing, projectStateTrashed, projectDeleting:
		return &projectProblem{why: "trashed", text: "it is in the trash"}
	}
	return &projectProblem{why: "not_ready", text: "it is not ready"}
}

// throughSSH says that the harness runs on another machine, in a folder that
// nightagent-ssh chooses there. Any mention of the wrapper counts, because it
// can be quoted in the text of a shell command.
func throughSSH(s *settings) bool {
	return slices.ContainsFunc(slices.Concat(s.list("harness", "command"), s.list("harness", "resume_command")), func(arg string) bool {
		return strings.Contains(arg, "nightagent-ssh")
	})
}

// projectPlace is what a look at a project found.
type projectPlace struct {
	folder string // to work in: that of the project, or the workdir in it
	inode  uint64 // of the folder of the project, or 0 when it has none
}

// projectLook looks at the folder of a step. Tests replace it.
var projectLook = checkedProjectFolder

// overdueLooks has the looks that nobody waits for any more, by path and
// workdir: a channel that is closed when the look ends.
var overdueLooks sync.Map

// lookedUpProject is projectLook for no longer than twice folderCheckTime,
// because a disk that sleeps needs a moment and a dead share never answers. Each
// step has a look of its own, so that two steps cannot use up each other's time.
// But no look starts while an overdue one still hangs at the same folder: each
// would keep one more thread of the service.
func lookedUpProject(ctx context.Context, s *settings, p project, workdir string) (projectPlace, *projectProblem) {
	limit, path := 2*folderCheckTime, p.Path
	silent := &projectProblem{why: "no_answer", path: path, text: fmt.Sprintf("its folder %s did not answer within %s: check that the disk or the network share is there", path, limit)}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	key := path + "\n" + workdir
	if overdue, ok := overdueLooks.Load(key); ok {
		select {
		case <-overdue.(chan struct{}):
			overdueLooks.CompareAndDelete(key, overdue)
		case <-ctx.Done():
			return projectPlace{}, silent
		}
	}
	// The look can go on after this function, so it reads a copy of s and writes
	// only variables that are read when it ended.
	look, own, ended := projectLook, &settings{file: s.file, values: cloneConfig(s.values)}, make(chan struct{})
	var place projectPlace
	var problem *projectProblem
	go func() {
		defer close(ended)
		place, problem = look(own, p, workdir)
	}()
	select {
	case <-ended:
		return place, problem
	case <-ctx.Done():
		overdueLooks.Store(key, ended)
		return projectPlace{}, silent
	}
}

// checkedProjectFolder is the folder to work in, with its links resolved: that
// of the project, or the workdir in it, and the inode of the first. The stored
// path had its links resolved when it was saved, so one that leads elsewhere
// now is another folder. A folder that NightAgent made must still be that one:
// another inode there is never only a lost session.
func checkedProjectFolder(s *settings, p project, workdir string) (projectPlace, *projectProblem) {
	path := p.Path
	if !filepath.IsAbs(path) { // projects.json is read without a check of the path
		return projectPlace{}, &projectProblem{why: "moved", path: path, text: fmt.Sprintf("it has no full path of a folder, only %q", path)}
	}
	if problem := projectPlaceProblem("its folder", path); problem != nil {
		return projectPlace{}, problem
	}
	real, err := filepath.EvalSymlinks(path)
	switch {
	case err != nil:
		return projectPlace{}, &projectProblem{why: "moved", path: path, text: "its folder " + path + " cannot be followed to its place: " + err.Error()}
	case real != filepath.Clean(path):
		return projectPlace{}, &projectProblem{why: "moved", path: path, text: "its folder " + path + " now leads to " + real + ", which is another folder"}
	}
	if reason := ownFolderReason(s, p, real); reason != "" {
		return projectPlace{}, &projectProblem{why: "own_folder", path: path, text: "its folder " + path + " is not allowed: " + reason}
	}
	if p.Managed {
		if problem := madeFolderProblem(p); problem != nil {
			return projectPlace{}, problem
		}
	}
	place := projectPlace{folder: real, inode: folderInode(real)}
	if workdir == "" {
		return place, nil
	}
	folder, problem := checkedProjectWorkdir(real, workdir)
	if problem != nil {
		return projectPlace{}, problem
	}
	place.folder = folder
	return place, nil
}

// madeFolderProblem is why the folder of a managed project is not surely the one
// that NightAgent made, or nil.
func madeFolderProblem(p project) *projectProblem {
	state, err := lookAtMadeFolder(p)
	switch {
	case err == nil:
		return nil
	case state == folderReplaced:
		return &projectProblem{why: state, path: p.Path, text: "its folder " + p.Path + " is not the one that NightAgent made: bring that one back, with the folder around it"}
	}
	return &projectProblem{why: state, path: p.Path, text: "NightAgent could not check that its folder " + p.Path + " is the one that it made: " + err.Error()}
}

// ownFolderReason says which folder of NightAgent is in the way of the folder
// real of the project, or "". One that NightAgent made may lie where the projects
// folder may.
func ownFolderReason(s *settings, p project, real string) string {
	if !p.Managed {
		return strings.TrimSuffix(strings.Replace(overlapsOwn(ownFolders(s), real), "This folder", "it", 1), ".")
	}
	for _, rule := range projectsRules(s, resolvedFolder) {
		if other := resolvedFolder(rule.path); rule.broken(real, other) {
			return "it is not apart from " + other + ", which NightAgent uses itself"
		}
	}
	return ""
}

// checkedProjectWorkdir is the folder that workdir names in the project, whose
// folder is real. No link may lead out of it.
func checkedProjectWorkdir(real, workdir string) (string, *projectProblem) {
	path := filepath.Join(real, workdir)
	outside := func(leads string) *projectProblem {
		return &projectProblem{why: "outside", path: path, text: "its workdir " + path + " leads out of the project, to " + leads}
	}
	if !filepath.IsLocal(workdir) {
		return "", outside(path)
	}
	folder, err := filepath.EvalSymlinks(path)
	if err == nil && !contains(real, folder) {
		return "", outside(folder)
	}
	if problem := projectPlaceProblem("its workdir", path); problem != nil {
		return "", problem
	}
	if err != nil {
		return "", &projectProblem{why: "denied", path: path, text: "its workdir " + path + " cannot be followed to its place: " + err.Error()}
	}
	return folder, nil
}

// projectPlaceProblem is why nobody can work in the folder at path, or nil. One that
// NightAgent may only read is fine.
func projectPlaceProblem(name, path string) *projectProblem {
	switch lookAtFolder(path).state {
	case folderReady, folderReadOnly:
		return nil
	case folderMissing:
		return &projectProblem{why: "missing", path: path, text: name + " " + path + " is missing"}
	case folderNotFolder:
		return &projectProblem{why: "not_folder", path: path, text: name + " " + path + " is a file, not a folder"}
	}
	return &projectProblem{why: "denied", path: path, text: "NightAgent may not open " + name + " " + path}
}
