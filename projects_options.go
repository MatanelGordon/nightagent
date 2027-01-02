package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// What a project adds to the prompts that work in it: its defaults, and a
// folder with context of its own.

// withDefaults are the options of a prompt in a project with the defaults d.
// What both leave empty stays empty, and Settings counts there. The extra_args
// of the project stand before those of the prompt. Nothing checks the defaults
// when projects.json is read, so a value that POST refuses counts as empty.
func (o overrides) withDefaults(d projectDefaults) overrides {
	if o.Model == "" {
		o.Model = d.Model
	}
	if o.Timeout == "" && positiveDuration(d.Timeout) {
		o.Timeout = d.Timeout
	}
	if o.MaxRetries == nil && d.MaxRetries != nil && *d.MaxRetries >= 0 {
		o.MaxRetries = d.MaxRetries
	}
	o.ExtraArgs = slices.Concat(d.ExtraArgs, o.ExtraArgs)
	return o
}

// pinnedDefaults are the defaults of the project that the step has pinned, as
// far as the list knows an active one. The caller holds e.mu.
func (e *engine) pinnedDefaults(p *step) projectDefaults {
	if p.Project == nil || e.projectsFault != nil {
		return projectDefaults{}
	}
	i := slices.IndexFunc(e.projects.Projects, func(q project) bool { return q.ID == p.Project.ID && q.State == projectActive })
	if i < 0 {
		return projectDefaults{}
	}
	return e.projects.Projects[i].Defaults
}

// promptProject is what the harness is told of the project of a prompt. It is
// empty for a prompt without one.
type promptProject struct {
	ID, Name string
	Context  string // the context folder, or "" when none is given
}

// toldProject is what the harness is told of p, and why its context folder is
// not given, or nil. A canceled ctx is an error and says nothing about the folder.
func toldProject(ctx context.Context, s *settings, p project) (promptProject, *projectProblem, error) {
	if p.ID == "" {
		return promptProject{}, nil, nil
	}
	folder, problem := projectContext(ctx, s, p)
	if err := ctx.Err(); err != nil {
		return promptProject{}, nil, err
	}
	return promptProject{ID: p.ID, Name: p.Name, Context: folder}, problem, nil
}

// noteContextNotGiven says in the step log why the harness runs without the
// context folder of its project. An empty folder is no fault, so it has no event.
func noteContextNotGiven(j job, id string, problem *projectProblem, write func(string)) {
	if problem == nil {
		return
	}
	write("[NightAgent] The context folder of the project is not given: " + problem.text)
	if problem.why == "empty" {
		return
	}
	events.emit(promptContextUnavailable, where{Run: j.run, Step: j.step},
		outputName(j.step, "")+" runs without the context folder of its project "+id+": "+problem.text,
		fields{"file": problem.path, "project": id, "why": problem.why, "err": errors.New(problem.text)})
}

// managedContext is the context of a project that NightAgent made: the folder
// "context" beside the folder of the project.
const managedContext = "managed"

var (
	// projectContextLook looks at the context folder of a project. Tests replace it.
	projectContextLook = checkedProjectContext
	// projectContextLooks bounds these looks, apart from those at other folders.
	projectContextLooks = &folderGate{}
)

// projectContext is the full path of the context folder of p, with its links
// followed, or "" and why there is none to give. A project without a context
// has no problem. It waits no longer than twice folderCheckTime, because a dead
// share never answers. Steps that ask for one folder at the same moment share
// that time, so that a dead share holds one look and not one for each attempt.
func projectContext(ctx context.Context, s *settings, p project) (string, *projectProblem) {
	if p.Context == "" {
		return "", nil
	}
	limit, path := 2*folderCheckTime, projectContextPath(p)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	// The look can go on after this function, so it reads a copy of s and writes
	// only variables that are read when it ended.
	look, own := projectContextLook, &settings{file: s.file, values: cloneConfig(s.values)}
	var folder string
	var problem *projectProblem
	err := projectContextLooks.answer(ctx, path, func() error { folder, problem = look(own, p); return nil })
	if err != nil {
		return "", &projectProblem{why: "no_answer", path: path, text: fmt.Sprintf("its context folder %s did not answer within %s: check that the disk or the network share is there", path, limit)}
	}
	return folder, problem
}

// projectContextPath is the context folder of p as it is written.
func projectContextPath(p project) string {
	switch {
	case p.Context == managedContext:
		return filepath.Join(filepath.Dir(p.Path), "context")
	case filepath.IsAbs(p.Context):
		return p.Context
	}
	return filepath.Join(p.Path, p.Context)
}

// checkedProjectContext is projectContext without a limit of time. It returns
// the path that it checked, never the written one, which a link can change.
func checkedProjectContext(s *settings, p project) (string, *projectProblem) {
	path := projectContextPath(p)
	refuse := func(why, format string, args ...any) (string, *projectProblem) {
		return "", &projectProblem{why: why, path: path, text: "its context folder " + fmt.Sprintf(format, args...)}
	}
	switch {
	case !filepath.IsAbs(path):
		return refuse("moved", "has no full path, because the project has only %q", p.Path)
	case p.Context == managedContext && !p.Managed:
		return refuse("missing", "%s is not there: NightAgent did not make the folder of this project", path)
	case !filepath.IsAbs(p.Context) && !filepath.IsLocal(p.Context):
		return refuse("outside", "%s leads out of the project, to %[1]s", path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		if problem := projectPlaceProblem("its context folder", path); problem != nil {
			return "", problem
		}
		return refuse("denied", "%s cannot be followed to its place: %v", path, err)
	}
	if strings.ContainsFunc(real, unsafeOutputRune) { // it goes into the text and the arguments
		return refuse("bad_path", "leads to %q, and a brace, a control character or an invisible character in the path is not allowed", real)
	}
	if name := contextLeaves(p, real); name != "" {
		return refuse("outside", "%s leads out of %s, to %s", path, name, real)
	}
	if message := overlapsOwn(foldersApartFrom(s, p, real), real); message != "" {
		return refuse("own_folder", "%s is not allowed: %s", path, strings.TrimSuffix(strings.Replace(message, "This folder", "it", 1), "."))
	}
	if problem := projectPlaceProblem("its context folder", real); problem != nil {
		return "", problem
	}
	switch visible, err := hasVisibleEntry(real); {
	case err != nil:
		return refuse("denied", "%s cannot be read: %v", path, err)
	case !visible:
		return refuse("empty", "%s is empty: names that begin with a dot do not count", path)
	}
	return real, nil
}

// contextLeaves names what the context folder real must stay in and does not,
// or "". A context with a full path may be anywhere.
func contextLeaves(p project, real string) string {
	home, name := p.Path, "the project"
	switch {
	case p.Context == managedContext:
		home, name = filepath.Dir(p.Path), "the folder that NightAgent made for the project"
	case filepath.IsAbs(p.Context):
		return ""
	}
	if home, err := filepath.EvalSymlinks(home); err != nil || !contains(home, real) {
		return name
	}
	return ""
}

// foldersApartFrom are the folders of NightAgent that the context folder real
// must be apart from: all of them. Only a folder in the box of its own project,
// which NightAgent made in folders.projects, may be in that one, and in the
// folder of the configuration file when that is around folders.projects.
func foldersApartFrom(s *settings, p project, real string) []string {
	own := ownFolders(s)
	if !p.Managed {
		return own
	}
	projects := folderPath(s, "projects")
	root := resolvedFolder(projects)
	box, err := filepath.EvalSymlinks(filepath.Dir(p.Path))
	if err != nil || !insideOf(root, box) || !insideOf(box, real) {
		return own
	}
	for _, around := range []string{projects, configFolder(s)} {
		// Only one entry goes: another folder of NightAgent at the same place counts.
		if i := slices.Index(own, around); i >= 0 && contains(resolvedFolder(around), root) {
			own = slices.Delete(own, i, i+1)
		}
	}
	return own
}

// insideOf says that path is in the folder, and not the folder itself.
func insideOf(folder, path string) bool {
	return !strings.EqualFold(folder, path) && contains(folder, path)
}
