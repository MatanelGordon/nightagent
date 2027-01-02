package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
// project, or the workdir in it, as it was checked just now. It looks at the
// disk, so it runs outside the lock of the engine.
func (e *engine) attemptWorkdir(ctx context.Context, s *settings, at where, o overrides) (string, error) {
	if !o.hasProject() {
		return stepWorkdir(s, o), nil
	}
	folder, problem := e.projectWorkdir(ctx, s, o)
	switch {
	case ctx.Err() != nil: // canceled, or NightAgent stops: that says nothing about the project
		return "", ctx.Err()
	case problem == nil:
		return folder, nil
	}
	id, _ := o.projectID()
	reason := "was not started, because its project " + id + " cannot be used: " + problem.text
	err := errors.New("the prompt " + reason)
	f := fields{"project": id, "why": problem.why, "err": err}
	if problem.path != "" {
		f["path"] = problem.path
	}
	events.emit(projectUnavailable, at, outputName(at.Step, "")+" "+reason, f)
	return "", err
}

func (e *engine) projectWorkdir(ctx context.Context, s *settings, o overrides) (string, *projectProblem) {
	p, problem := e.activeProject(o)
	switch {
	case problem != nil:
		return "", problem
	case p.Machine != "":
		return "", &projectProblem{why: "machine", text: "its folder is on another machine, where this release cannot work"}
	case throughSSH(s):
		return "", &projectProblem{why: "ssh", text: "the harness runs on another machine through nightagent-ssh, and the folder is on this one"}
	}
	return lookedUpProject(ctx, s, p.Path, o.Workdir)
}

// activeProject is the project that the prompt names, when it can be used.
func (e *engine) activeProject(o overrides) (project, *projectProblem) {
	id, err := o.projectID()
	if err != nil {
		return project{}, &projectProblem{why: "unknown", text: err.Error()}
	}
	disk, err := e.projectsNow()
	if err != nil {
		return project{}, &projectProblem{why: "list_unreadable", text: err.Error()}
	}
	i := slices.IndexFunc(disk.Projects, func(p project) bool { return p.ID == id })
	if i < 0 {
		return project{}, &projectProblem{why: "unknown", text: "there is no project with this ID"}
	}
	switch disk.Projects[i].State {
	case projectActive:
		return disk.Projects[i], nil
	case projectStateRemoved:
		return project{}, &projectProblem{why: "removed", text: "it was removed"}
	case "trashing", projectStateTrashed, "deleting":
		return project{}, &projectProblem{why: "trashed", text: "it is in the trash"}
	}
	return project{}, &projectProblem{why: "not_ready", text: "it is not ready"}
}

// throughSSH says that the harness runs on another machine, in a folder that
// nightagent-ssh chooses there. Also a command of a shell counts that has the
// wrapper as one of its words.
func throughSSH(s *settings) bool {
	wrapper := func(word string) bool { return filepath.Base(word) == "nightagent-ssh" }
	return slices.ContainsFunc(slices.Concat(s.list("harness", "command"), s.list("harness", "resume_command")), func(arg string) bool {
		return wrapper(arg) || slices.ContainsFunc(strings.Fields(arg), wrapper)
	})
}

// projectLookKey names the look at a folder of a project in projectChecks. It
// is not the bare path, which the looks of the Projects page use.
func projectLookKey(path, workdir string) string {
	return "attempt " + path + "\n" + workdir
}

// lookedUpProject looks at the folder of a project until there is an answer,
// twice folderCheckTime has passed or ctx ends, as patientOutputLook does and
// for the same reasons: a disk that sleeps needs a moment, and a look of
// another step that is overdue must not fail this one.
func lookedUpProject(ctx context.Context, s *settings, path, workdir string) (string, *projectProblem) {
	ctx, cancel := context.WithTimeout(ctx, 2*folderCheckTime)
	defer cancel()
	for {
		folder, problem, err := lookOnceAtProject(ctx, s, path, workdir)
		if err == nil {
			return folder, problem
		}
		select {
		case <-ctx.Done():
			return "", &projectProblem{why: "no_answer", path: path, text: fmt.Sprintf("its folder %s did not answer within %s, nor within %[2]s more: check that the disk or the network share is there", path, folderCheckTime)}
		case <-time.After(outputCheckPause):
		}
	}
}

// lookOnceAtProject is one look of at most folderCheckTime. err says that there
// was no answer. The look can go on after that, so it reads a copy of s and
// writes only variables of its own.
func lookOnceAtProject(ctx context.Context, s *settings, path, workdir string) (folder string, problem *projectProblem, err error) {
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	own := &settings{file: s.file, values: cloneConfig(s.values)}
	var found string
	var refused *projectProblem
	err = projectChecks.answer(ctx, projectLookKey(path, workdir), func() error {
		found, refused = checkedProjectFolder(own, path, workdir)
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return found, refused, nil
}

// checkedProjectFolder is the folder to work in, with its links resolved: that
// of the project, or the workdir in it. The stored path had its links resolved
// when it was saved, so one that leads elsewhere now is another folder.
func checkedProjectFolder(s *settings, path, workdir string) (string, *projectProblem) {
	if !filepath.IsAbs(path) { // projects.json is read without a check of the path
		return "", &projectProblem{why: "moved", path: path, text: fmt.Sprintf("it has no full path of a folder, only %q", path)}
	}
	if problem := projectPlaceProblem("its folder", path); problem != nil {
		return "", problem
	}
	real, err := filepath.EvalSymlinks(path)
	switch {
	case err != nil:
		return "", &projectProblem{why: "moved", path: path, text: "its folder " + path + " cannot be followed to its place: " + err.Error()}
	case real != filepath.Clean(path):
		return "", &projectProblem{why: "moved", path: path, text: "its folder " + path + " now leads to " + real + ", which is another folder"}
	}
	if message := overlapsOwn(ownFolders(s), real); message != "" {
		reason := strings.TrimSuffix(strings.Replace(message, "This folder", "it", 1), ".")
		return "", &projectProblem{why: "own_folder", path: path, text: "its folder " + path + " is not allowed: " + reason}
	}
	if workdir == "" {
		return real, nil
	}
	return checkedProjectWorkdir(real, workdir)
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
