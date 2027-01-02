package main

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	projectNameRunes        = 120
	projectDescriptionRunes = 4000
)

// projectInput is the body of POST /api/projects. What a client cannot set
// (managed, origin, state) is no property of it, so sending one is refused.
type projectInput struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Machine     string            `json:"machine"`
	From        *projectFrom      `json:"from"`
	Description string            `json:"description"`
	Context     string            `json:"context"`
	Decisions   string            `json:"decisions"`
	Defaults    projectDefaults   `json:"defaults"`
	OneAtATime  *bool             `json:"one_at_a_time"`
	Temporary   *projectTemporary `json:"temporary"`
	DryRun      bool              `json:"dry_run"`
}

// projectFrom says where the folder of a new project comes from. In this
// release it is there already, or NightAgent makes an empty one.
type projectFrom struct {
	Kind string `json:"kind"`
	Path string `json:"path"`
	URL  string `json:"url"`
}

// projectAdded is the answer of an add: the item, and what the user should
// know about its folder.
type projectAdded struct {
	projectItem
	Warnings []string `json:"warnings"` // never nil, so the answer has []
}

// projectSource returns the path of the folder that a new project is for, or ""
// for one that NightAgent makes.
func projectSource(from *projectFrom) (string, error) {
	switch {
	case from == nil:
		return "", fieldError("invalid_project", "from", "Say where the folder is, such as {\"kind\":\"folder\",\"path\":\"/srv/shop\"}, or send {\"kind\":\"empty\"} for a new empty folder.")
	case from.Kind == projectFromClone:
		return "", fieldError("invalid_project", "from", "This release cannot clone a project. Clone it yourself, then send the kind \"folder\" with its path.")
	case from.Kind == projectFromNothing && (from.Path != "" || from.URL != ""):
		return "", fieldError("invalid_project", "from", "NightAgent chooses the place of a new empty folder. Send the kind \"empty\" without a path or a url.")
	case from.Kind != projectFromFolder && from.Kind != projectFromNothing:
		return "", fieldError("invalid_project", "from", "The kind of from is \"folder\" or \"empty\".")
	}
	return from.Path, nil
}

// projectDevices are the names that Windows keeps for devices. A folder of
// such a name cannot be made there, and a managed project is a folder named
// by its ID.
var projectDevices = regexp.MustCompile(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])$`)

// reservedProjectID says whether an ID cannot be the ID of a project: none
// and new are words of the front matter and of the address of the page.
func reservedProjectID(id string) bool {
	return id == "none" || id == "new" || projectDevices.MatchString(id)
}

// checkProjectName returns the name without the space around it, or says why
// it is no name.
func checkProjectName(sent string) (string, error) {
	name := strings.TrimSpace(sent)
	switch {
	case name == "":
		return "", fieldError("invalid_project", "name", "Give the project a name.")
	case utf8.RuneCountInString(name) > projectNameRunes:
		return "", fieldError("invalid_project", "name", "A project name has at most 120 characters.")
	case strings.ContainsFunc(name, unicode.IsControl):
		return "", fieldError("invalid_project", "name", "A project name cannot have a line break or another control character.")
	}
	return name, nil
}

// checkUnmanaged refuses what only a folder that NightAgent made can have.
func checkUnmanaged(temporary *projectTemporary, context string) error {
	switch {
	case temporary != nil:
		return fieldError("invalid_project", "temporary", "Not possible for an existing folder. NightAgent only deletes folders that it made itself.")
	case context == "managed":
		return fieldError("invalid_project", "context", "Not possible for an existing folder. Send the path of a folder, or leave context empty.")
	}
	return nil
}

// checkProjectDetails checks the properties that an add and a change both
// have, apart from the name.
func checkProjectDetails(description, context, decisions string, defaults projectDefaults) error {
	refuse := func(field, message string) error { return fieldError("invalid_project", field, message) }
	switch {
	case strings.ContainsFunc(context, unicode.IsControl):
		return refuse("context", "The context folder is a path without control characters.")
	case slices.Contains(strings.Split(filepath.ToSlash(context), "/"), ".."):
		return refuse("context", "The path of the context folder cannot have a \"..\" in it.")
	case utf8.RuneCountInString(description) > projectDescriptionRunes:
		return refuse("description", "A description has at most 4,000 characters.")
	case decisions != "" && !slices.Contains(projectDecisions, decisions):
		return refuse("decisions", "The decisions are strict, normal or loose.")
	case defaults.Timeout != "" && !positiveDuration(defaults.Timeout):
		return refuse("defaults.timeout", "The timeout is a time above zero, such as 1h or 90m, or empty to use Settings.")
	case defaults.MaxRetries != nil && *defaults.MaxRetries < 0:
		return refuse("defaults.max_retries", "The retries are 0 or more. Leave them out to use Settings.")
	}
	return nil
}

// withDetails returns p with the properties of an add or a change. What is
// left out gets its default.
func (p project) withDetails(description, context, decisions string, defaults projectDefaults, oneAtATime *bool) project {
	p.Description, p.Context = description, context
	p.Decisions = projectNormal
	if decisions != "" {
		p.Decisions = decisions
	}
	p.Defaults = defaults
	p.Defaults.ExtraArgs = append([]string{}, defaults.ExtraArgs...)
	p.OneAtATime = oneAtATime == nil || *oneAtATime
	return p
}

// checkMadeFor says what the folder of a new project cannot have.
func (in projectInput) checkMadeFor() error {
	if in.From.Kind != projectFromNothing {
		return checkUnmanaged(in.Temporary, in.Context)
	}
	return checkTemporaryDays(in.Temporary)
}

// checkTemporaryDays checks the days of a project that can be temporary. nil is
// one that stays.
func checkTemporaryDays(temporary *projectTemporary) error {
	if temporary != nil && (temporary.Days < 1 || temporary.Days > 365) {
		return fieldError("invalid_project", "temporary.days", "A temporary project has 1 to 365 days without activity.")
	}
	return nil
}

// projectOf makes the project of a body without its folder, or says which
// property is wrong. It looks at nothing on the disk. projectSource has checked
// from already.
func projectOf(in projectInput) (project, error) {
	refuse := func(field, message string) (project, error) {
		return project{}, fieldError("invalid_project", field, message)
	}
	name, err := checkProjectName(in.Name)
	if err != nil {
		return project{}, err
	}
	id := in.ID
	if id == "" {
		if id = projectIDOf(name); !sourceIDPattern.MatchString(id) {
			return refuse("id", "No ID can be made from this name. Send an id that starts with a small letter and has only small letters, digits and hyphens.")
		}
	}
	switch {
	case !sourceIDPattern.MatchString(id):
		return refuse("id", "A project ID starts with a small letter and has at most 32 small letters, digits and hyphens.")
	case reservedProjectID(id):
		return refuse("id", "The ID "+id+" is reserved. Send another id.")
	case in.Machine != "":
		return refuse("machine", "This release makes a project only on this machine. Leave machine empty.")
	}
	if err := in.checkMadeFor(); err != nil {
		return project{}, err
	}
	if err := checkProjectDetails(in.Description, in.Context, in.Decisions, in.Defaults); err != nil {
		return project{}, err
	}
	p := newProject(id, name, "", projectNow().UTC().Truncate(time.Second))
	p.Origin.Kind, p.Managed = in.From.Kind, in.From.Kind == projectFromNothing
	p.Temporary = in.Temporary
	return p.withDetails(in.Description, in.Context, in.Decisions, in.Defaults, in.OneAtATime), nil
}

// projectNow is the clock of created, edited and last_run_at. Tests replace it.
var projectNow = time.Now

// projectIDTaken refuses the ID of another project. That of a removed one
// stays taken, because old runs name it.
func projectIDTaken(have []project, id string) error {
	i := slices.IndexFunc(have, func(p project) bool { return p.ID == id })
	switch {
	case i < 0:
		return nil
	case have[i].State == projectStateRemoved:
		return newScheduleError(http.StatusConflict, "id_exists", "A removed project had this ID, and an ID is never used again. Send another id.").at("id")
	}
	return newScheduleError(http.StatusConflict, "id_exists", "A project with this ID already exists.").at("id")
}

// checkProject gives p its folder and says what the user should know about
// it, or why it cannot be a project. It looks at folders, so it runs inside
// inFolderTime. The folder must be there: NightAgent does not make it.
func checkProject(ctx context.Context, s, pending *settings, have []project, p project, from string) (projectAdded, error) {
	real, state, err := projectFolder(s, pending, from)
	if err != nil {
		return projectAdded{}, err
	}
	// A removed project has given up its folder. The folder of another one can be
	// on a share that does not answer. All looks together take no longer than
	// folderCheckTime, so that they end within the time of the add, and a folder
	// without an answer is compared by its stored path.
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	facts := lookAtProjectFolders(ctx, have)
	warnings := []string{}
	for i, other := range have {
		if other.State == projectStateRemoved {
			continue
		}
		switch there := facts[i].real; {
		case strings.EqualFold(there, real):
			return projectAdded{}, newScheduleError(http.StatusConflict, "folder_taken", "The project "+other.Name+" already has this folder.").at("path")
		case containsFold(there, real):
			warnings = append(warnings, "This folder is inside the folder of the project "+other.Name+", "+other.Path+".")
		case containsFold(real, there):
			warnings = append(warnings, "The folder of the project "+other.Name+" is inside this folder.")
		}
	}
	p.Path = real
	return projectAdded{projectItem{project: p, Status: projectStatus{Folder: projectFolderStatus(state)}}, warnings}, nil
}

// ownFolders are the folders that NightAgent itself works in or keeps keys
// in. A project can be neither one of them, nor inside one, nor around one.
// The Data folder is not one of them: a folder in it beside the others can be
// a project, and the Data folder itself is refused through the folders in it.
func ownFolders(s *settings) []string {
	folders := []string{configFolder(s), absolutePath(filepath.Dir(projectsPath(s)))}
	for _, key := range checkedFolders {
		if path := folderPath(s, key); path != "" && key != "share" {
			folders = append(folders, path)
		}
	}
	return append(folders, secretFolders(s)...)
}

// projectFolder checks the folder of a new project. It returns the path that
// its links lead to, which is what a project stores, and the state that
// lookAtFolder found there. Nothing in the folder is changed.
func projectFolder(s, pending *settings, sent string) (string, string, error) {
	refuse := func(message string) (string, string, error) {
		return "", "", fieldError("invalid_project", "path", message)
	}
	switch {
	case !filepath.IsAbs(sent):
		return refuse("Send the full path of the folder, such as /srv/shop.")
	case slices.Contains(strings.Split(filepath.ToSlash(sent), "/"), ".."):
		return refuse("The path of a folder cannot have a \"..\" in it.")
	}
	folder := filepath.Clean(sent)
	if _, err := os.Lstat(folder); errors.Is(err, syscall.ENAMETOOLONG) {
		return refuse("The system finds this path too long.")
	}
	if link := danglingLink(folder); link != "" {
		// A link whose target is below a closed folder cannot be followed
		// either, but the access is missing and the link is not broken.
		if _, err := os.Stat(link); errors.Is(err, fs.ErrPermission) {
			return "", "", deniedFolder().at("path")
		}
		return refuse(link + " is a link to nothing. Correct or remove the link first.")
	}
	real := resolvedFolder(folder)
	switch {
	case strings.ContainsFunc(sent, unsafeProjectRune) || strings.ContainsFunc(real, unsafeProjectRune):
		return refuse("The path of a folder cannot have a control character in it.")
	case filepath.Dir(real) == real:
		return refuse("The whole disk cannot be a project.")
	}
	// The settings that a restart puts in force count too: their folders are
	// NightAgent's own from then on.
	own := ownFolders(s)
	if pending != nil && pending != s {
		own = append(own, ownFolders(pending)...)
	}
	if message := overlapsOwn(own, real); message != "" {
		return refuse(message)
	}
	found := lookAtFolder(real)
	switch found.state {
	case folderMissing:
		return refuse("This folder does not exist. Create it first.")
	case folderNotFolder:
		return refuse("This is a file, not a folder.")
	case folderDenied:
		return "", "", deniedFolder().at("path")
	}
	return real, found.state, nil
}

// unsafeProjectRune is a rune that a path cannot have: the ones of
// unsafeOutputRune, but a brace is a letter of a folder name here.
func unsafeProjectRune(r rune) bool { return r != '{' && r != '}' && unsafeOutputRune(r) }

// projectChecks bounds the looks at folders of projects. It is not
// folderChecks: a look that does not come back keeps its key there, so many
// projects on a dead share would use up its 64 keys, and no folder of
// Settings could be looked at. It has no limit of its own, because a folder
// that is stuck is not looked at twice and the list has an end.
var projectChecks = &folderGate{}

// projectLooks lets at most 32 folders of projects be waited for at a time.
var projectLooks = make(chan struct{}, 32)

// lookAtProjectFolders looks at each folder by itself, for no longer than
// folderCheckTime each, so that one that does not answer cannot make another
// one "unchecked". The facts are in the order of the projects. The folder of a
// removed or trashed project is not looked at.
func lookAtProjectFolders(ctx context.Context, projects []project) []folderFacts {
	found := make([]folderFacts, len(projects))
	var wait sync.WaitGroup
	for i, p := range projects {
		if p.State != projectStateRemoved && p.State != projectStateTrashed {
			wait.Go(func() { found[i] = lookAtProjectFolder(ctx, p) })
		}
	}
	wait.Wait()
	return found
}

// folderReplaced is the state of a folder in the place of the one that
// NightAgent made.
const folderReplaced = "replaced"

// lookAtProject is lookAtFolder, and for a folder that NightAgent made also a
// look whether it is still that one.
func lookAtProject(p project) folderFacts {
	facts := lookAtFolder(p.Path)
	if p.Managed && p.State == projectActive && projectFolderStatus(facts.state) == "ok" {
		if state, err := lookAtMadeFolder(p); err != nil {
			facts.state = state
		}
	}
	return facts
}

func lookAtProjectFolder(ctx context.Context, p project) folderFacts {
	path := p.Path
	none := folderFacts{path: path, real: path, state: folderNoAnswer}
	select {
	case projectLooks <- struct{}{}:
		defer func() { <-projectLooks }()
	case <-ctx.Done():
		return none
	}
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	var facts folderFacts
	if projectChecks.answer(ctx, path, func() error { facts = lookAtProject(p); return nil }) != nil {
		return none // facts belongs to the look, which can still run
	}
	return facts
}

// overlapsOwn says which of NightAgent's own folders the folder real overlaps
// and in which direction, or "" when it is apart from all of them. Of the
// folders around real it names the nearest one.
func overlapsOwn(own []string, real string) string {
	inside, around := "", ""
	for _, path := range own {
		switch path = resolvedFolder(path); {
		case strings.EqualFold(path, real):
			return "NightAgent uses this folder itself."
		case containsFold(path, real) && len(path) > len(inside):
			inside = path
		case containsFold(real, path) && around == "":
			around = path
		}
	}
	switch {
	case inside != "":
		return "This folder is inside " + inside + ", which NightAgent uses itself."
	case around != "":
		return "This folder contains " + around + ", which NightAgent uses itself."
	}
	return ""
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
