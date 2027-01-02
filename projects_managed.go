package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"syscall"
)

// The projects folder, folders.projects, is where NightAgent makes the folders
// of projects (projects_make.go). openManagedRoot and managedRoot decide
// whether it may touch that folder at all.

const (
	// projectsMark is the file in the projects folder that shows whose folder
	// it is. It holds the id that projects.json has as managed_root_id.
	projectsMark = ".nightagent-projects"
	// projectsMarkNew is the mark while it is written.
	projectsMarkNew = projectsMark + ".new"
)

// projectsRootID is the form of the id, and of the token of a box: 16 bytes as
// small hex digits.
var projectsRootID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// projectsFolderChosen says whether somebody set folders.projects. Until then
// its default is not compared with the other folders, because the settings of
// an earlier release can have one of them at that place.
func projectsFolderChosen(s *settings) bool {
	return s.str("folders", "projects") != "projects" || s.env["folders.projects"] != ""
}

// projectsRule keeps the projects folder apart from path. It may never be path
// or be around it.
type projectsRule struct {
	path   string
	inside bool   // it may be inside path
	text   string // what the setting must do
	real   bool   // path has its links resolved already
}

// broken says that the projects folder, or a folder in it, is not apart from
// other, which is path as written or with its links resolved.
func (rule projectsRule) broken(folder, other string) bool {
	return containsFold(folder, other) || containsFold(other, folder) && !rule.inside
}

func projectsRules(s *settings, resolve func(string) string) []projectsRule {
	rules := []projectsRule{
		{path: folderPath(s, "share"), inside: true, text: "must be a folder of its own, not folders.share or a folder around it"},
		{path: configFolder(s), inside: true, text: "must not be the folder of the configuration file or a folder around it"},
	}
	for _, key := range checkedFolders {
		if path := folderPath(s, key); path != "" && key != "share" && key != "projects" {
			rules = append(rules, projectsRule{path: path, text: "must be separate from folders." + key})
		}
	}
	for _, path := range secretFoldersBy(s, resolve) {
		rules = append(rules, projectsRule{path: path, text: "must be separate from the folder that holds keys for NightAgent"})
	}
	return rules
}

// checkedProjectsFolder is the full path of the projects folder when it is
// apart from the other folders, compared as written and with links resolved. A
// folder that does not answer counts as written, so that the settings still
// load. managedFolder checks it again without that.
func checkedProjectsFolder(s *settings) (string, error) {
	path, _, err := projectsFolderApart(s, projectsRules(s, resolvedInTime), resolvedInTime)
	return path, err
}

// projectsFolderApart returns the full path of the projects folder, as written
// and with its links resolved.
func projectsFolderApart(s *settings, rules []projectsRule, resolve func(string) string) (path, real string, err error) {
	if s.str("folders", "projects") == "" {
		return "", "", errors.New("folders.projects must name a folder")
	}
	own := folderPath(s, "projects")
	paths := []string{own}
	for _, rule := range rules {
		if !rule.real {
			paths = append(paths, rule.path)
		}
	}
	reals := resolvedAll(paths, resolve)
	for _, rule := range rules {
		other := rule.path
		if !rule.real {
			other = reals[rule.path]
		}
		if rule.broken(own, rule.path) || rule.broken(reals[own], other) {
			return "", "", errors.New("folders.projects " + rule.text)
		}
	}
	return own, reals[own], nil
}

// resolvedAll resolves all paths at once, so that many folders on a share that
// does not answer take no longer than one.
func resolvedAll(paths []string, resolve func(string) string) map[string]string {
	real := make([]string, len(paths))
	var wait sync.WaitGroup
	for i, path := range paths {
		wait.Go(func() { real[i] = resolve(path) })
	}
	wait.Wait()
	result := make(map[string]string, len(paths))
	for i, path := range paths {
		result[path] = real[i]
	}
	return result
}

// projectsFolderMarked says whether the folder has the mark, so that it is in
// use also when nobody chose it. A folder that does not answer has none.
func projectsFolderMarked(s *settings) bool {
	path := filepath.Join(folderPath(s, "projects"), projectsMark)
	ctx, cancel := context.WithTimeout(context.Background(), folderCheckTime)
	defer cancel()
	marked := false
	err := folderWork.answer(ctx, "mark "+path, func() error {
		info, err := os.Lstat(path)
		marked = err == nil && info.Mode().IsRegular()
		return nil
	})
	return err == nil && marked // marked belongs to the look, which can still run after an error
}

// managedFolder is the path of the projects folder for a use of it, as written
// and with its links resolved. Then the rules hold for the default folder too,
// and also for the folders of sources and of the projects that NightAgent did
// not make. It waits for every folder that it compares: one that does not
// answer must not count as apart. Only the folders of projects are not looked
// at, because their links were resolved when they were saved.
func managedFolder(s *settings, projects []project) (path, real string, err error) {
	rules := projectsRules(s, resolvedFolder)
	for _, config := range s.sourceList() {
		for _, item := range sourcePaths(config, s) {
			rules = append(rules, projectsRule{path: absolutePath(item.path), text: "must be separate from sources." + item.id + "." + item.key})
		}
	}
	for _, p := range projects {
		if !p.Managed && p.State != projectStateRemoved {
			rules = append(rules, projectsRule{path: p.Path, text: "must be separate from the folder of the project " + p.Name, real: true})
		}
	}
	path, real, err = projectsFolderApart(s, rules, resolvedFolder)
	if err != nil {
		return "", "", rootUnavailable(fmt.Sprintf("The projects folder %s cannot be used: %v. Choose another folder for it in the settings.", folderPath(s, "projects"), err), err)
	}
	return path, real, nil
}

var (
	errMarkMissing  = errors.New("the mark of the projects folder is missing")
	errMarkDamaged  = errors.New("the mark of the projects folder is damaged")
	errMarkOther    = errors.New("the projects folder has the mark of another list")
	errRootNotEmpty = errors.New("the projects folder has files and no mark")
	errRootTaken    = errors.New("the projects folder has files and a mark that no list knows")
	errRootLink     = errors.New("the path of the projects folder has a link to nothing")
	errRootPending  = errors.New("another projects folder waits for a restart")
	errRootMoved    = errors.New("the path of the projects folder changed during the check")
)

// openManagedRoot opens the projects folder for a change, when its mark has the
// id of projects.json. It writes nothing. The caller works only through the
// root, so that it stays in the folder that was checked, and closes it. The
// caller also logs the error, because the answer leaves out the cause.
//
// The disk of the folder may not answer, so callers run this and managedRoot
// inside inFolderTime. A call that is late can still end after that. When it
// made the mark, the next managedRoot takes that mark, and it never replaces
// one that another call made meanwhile.
func openManagedRoot(s *settings, disk projectsDisk) (*os.Root, error) {
	path, real, err := managedFolder(s, disk.Projects)
	if err != nil {
		return nil, err
	}
	root, err := openRootFolder(path, real)
	if err != nil {
		return nil, knownRootRefused(path, err)
	}
	found, err := readProjectsMark(root)
	if err == nil && found != disk.RootID {
		err = errMarkOther
	}
	if err != nil {
		_ = root.Close()
		return nil, knownRootRefused(path, err)
	}
	return root, nil
}

// managedRoot is openManagedRoot, and for the first managed project it makes
// the folder and the mark. It returns the list with the id, which the caller
// saves before it makes anything in the folder. An id that the list has is
// never replaced, so the first use waits for a restart when pending, the saved
// settings, have another projects folder or one that cannot be used.
func managedRoot(s, pending *settings, disk projectsDisk) (*os.Root, projectsDisk, error) {
	if disk.RootID != "" {
		root, err := openManagedRoot(s, disk)
		return root, disk, err
	}
	path, real, err := firstRootFolder(s, pending, disk)
	if err != nil {
		return nil, disk, err
	}
	if err = makeRootFolder(path, real); err != nil {
		return nil, disk, newRootRefused(path, err)
	}
	root, err := openRootFolder(path, real)
	if err != nil {
		return nil, disk, newRootRefused(path, err)
	}
	id, err := firstProjectsMark(root)
	if err != nil {
		_ = root.Close()
		return nil, disk, newRootRefused(path, err)
	}
	disk.RootID = id
	return root, disk, nil
}

// firstRootFolder is managedFolder for the first managed project.
func firstRootFolder(s, pending *settings, disk projectsDisk) (path, real string, err error) {
	path, real, err = managedFolder(s, disk.Projects)
	if err != nil || pending == nil || pending == s {
		return path, real, err
	}
	next, _, err := managedFolder(pending, disk.Projects)
	if err != nil {
		return "", "", err
	}
	if next != path {
		return "", "", rootUnavailable("The projects folder is "+path+" until NightAgent is restarted, and "+next+" after that. Restart NightAgent first.", errRootPending)
	}
	return path, real, nil
}

// checkFirstRoot says whether managedRoot could make the first use of the
// folder, and makes and writes nothing. It returns the path with its links
// resolved.
func checkFirstRoot(s, pending *settings, disk projectsDisk) (string, error) {
	path, real, err := firstRootFolder(s, pending, disk)
	if err != nil {
		return "", err
	}
	if danglingLink(path) != "" {
		return "", newRootRefused(path, errRootLink)
	}
	root, err := openRootFolder(path, real)
	if errors.Is(err, fs.ErrNotExist) {
		if !folderCreatable(real) {
			return "", newRootRefused(path, fs.ErrPermission)
		}
		return real, nil
	}
	if err != nil {
		return "", newRootRefused(path, err)
	}
	defer func() { _ = root.Close() }()
	missing, err := lacksFirstMark(root)
	if missing {
		err = syscall.Access(real, mayWrite) // the mark is still to be written
	}
	if err != nil {
		return "", newRootRefused(path, err)
	}
	return real, nil
}

// makeRootFolder makes the folder when it is missing. The names of the folders
// that it made are on the disk when it ends. Otherwise a power loss could leave
// a list with the id of a folder that is gone.
func makeRootFolder(path, real string) error {
	if danglingLink(path) != "" {
		return errRootLink
	}
	var made []string
	for dir := real; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		made = append(made, dir)
	}
	if err := os.MkdirAll(real, 0750); err != nil {
		return err
	}
	for _, dir := range made {
		if err := sharedSync(syncFolder(filepath.Dir(dir))); err != nil {
			return err
		}
	}
	return nil
}

// openRootFolder opens real, the folder that the rules were checked for, and
// not what path leads to by then. It looks before it opens, because the open
// of a pipe in the place of the folder would wait for a writer.
func openRootFolder(path, real string) (*os.Root, error) {
	info, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: real, Err: syscall.ENOTDIR}
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, err
	}
	if resolvedFolder(path) != real || resolvedFolder(real) != real {
		_ = root.Close()
		return nil, errRootMoved
	}
	return root, nil
}

// readProjectsMark returns the id in the mark.
func readProjectsMark(root *os.Root) (string, error) { return readToken(root, projectsMark) }

// firstMarks lets one first mark at a time be made, because all use the name
// projectsMarkNew.
var firstMarks sync.Mutex

// firstProjectsMark returns the id of a folder that no list knows yet. It makes
// the mark in an empty folder. A good mark that is alone is taken, because a
// call that ended before the list was saved leaves one. It can also be that of
// another NightAgent with no project there; see docs/DECISIONS.md.
func firstProjectsMark(root *os.Root) (string, error) {
	firstMarks.Lock()
	defer firstMarks.Unlock()
	missing, err := lacksFirstMark(root)
	if missing {
		err = writeProjectsMark(root)
	}
	if err != nil {
		return "", err
	}
	// A mark that is taken may not be on the disk yet either.
	if err = sharedSync(syncIn(root, ".")); err != nil {
		return "", err
	}
	return readProjectsMark(root)
}

// lacksFirstMark says whether the folder has no mark yet, or why it cannot be
// the folder of the first managed project.
func lacksFirstMark(root *os.Root) (bool, error) {
	files, err := hasOtherFiles(root)
	if err != nil {
		return false, err
	}
	_, err = readProjectsMark(root)
	missing := errors.Is(err, errMarkMissing)
	switch {
	case files && missing:
		return false, errRootNotEmpty
	case files:
		return false, errRootTaken
	case missing:
		return true, nil
	}
	return false, err
}

// hasOtherFiles says whether the folder has more than the mark and a mark that
// was not finished.
func hasOtherFiles(root *os.Root) (bool, error) {
	dir, err := root.Open(".")
	if err != nil {
		return false, err
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(3) // One more than the two that do not count.
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return slices.ContainsFunc(names, notProjectsMark), nil
}

// notProjectsMark says whether a name in the projects folder is content: neither
// the mark nor one that was not finished.
func notProjectsMark(name string) bool { return name != projectsMark && name != projectsMarkNew }

// linkMark gives the finished file the name of the mark. Tests replace it.
var linkMark = func(root *os.Root) error { return root.Link(projectsMarkNew, projectsMark) }

// writeProjectsMark makes a mark with a new id. The name of the mark appears
// only when the whole file is on the disk. A mark that appeared meanwhile stays
// as it is, because a list can have its id, so the caller reads which one is
// there.
func writeProjectsMark(root *os.Root) (err error) {
	id, err := newToken()
	if err != nil {
		return err
	}
	if err := root.Remove(projectsMarkNew); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err = writeToken(root, projectsMarkNew, id); err != nil {
		return err
	}
	defer func() {
		if err != nil { // What is left does not count as content, but the disk can be full.
			_ = root.Remove(projectsMarkNew)
		}
	}()
	err = linkMark(root)
	switch {
	case errors.Is(err, fs.ErrExist):
		err = nil
	case errors.Is(err, syscall.EPERM), errors.Is(err, syscall.ENOTSUP), errors.Is(err, syscall.ENOSYS):
		// This file system has no second names. Between this look and the rename
		// only another NightAgent could make a mark.
		if _, err = root.Lstat(projectsMark); errors.Is(err, fs.ErrNotExist) {
			return root.Rename(projectsMarkNew, projectsMark)
		}
	}
	if err != nil {
		return err
	}
	return root.Remove(projectsMarkNew)
}

// knownRootRefused is the refusal of a folder whose id is in the list.
func knownRootRefused(path string, err error) error {
	return rootUnavailable(rootProblem(path, err)+" Check that the disk is mounted. If you moved the folder, move the hidden file "+projectsMark+" with it.", err)
}

// newRootRefused is the refusal of a folder for the first managed project.
func newRootRefused(path string, err error) error {
	return rootUnavailable(rootProblem(path, err)+" Correct this, or choose an empty folder for folders.projects.", err)
}

// rootUnavailable is the answer for the user. The cause is in the error for a
// log, and respondError does not send it.
func rootUnavailable(message string, cause error) error {
	return fmt.Errorf("%w (%w)", newScheduleError(http.StatusServiceUnavailable, "root_unavailable", message+" NightAgent makes and deletes nothing there."), cause)
}

// rootProblem says what is wrong with the projects folder at path.
func rootProblem(path string, err error) string {
	switch {
	case errors.Is(err, errMarkMissing):
		return "The projects folder " + path + " has no hidden file " + projectsMark + ", which shows that it is the folder of this NightAgent."
	case errors.Is(err, errMarkOther):
		return "The hidden file " + projectsMark + " in the projects folder " + path + " has another ID than the list of projects."
	case errors.Is(err, errMarkDamaged):
		return "The hidden file " + projectsMark + " in the projects folder " + path + " is damaged."
	case errors.Is(err, errRootNotEmpty):
		return "The projects folder " + path + " is not empty, and NightAgent did not make it."
	case errors.Is(err, errRootTaken):
		return "The projects folder " + path + " belongs to another NightAgent, or to a list of projects that was lost."
	case errors.Is(err, errRootLink):
		return "The path of the projects folder " + path + " has a link to nothing in it."
	case errors.Is(err, errRootMoved):
		return "The path of the projects folder " + path + " changed while NightAgent looked at it."
	case errors.Is(err, syscall.EROFS):
		return "The disk of the projects folder " + path + " can only be read."
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "There is no space left for the projects folder " + path + "."
	case errors.Is(err, fs.ErrNotExist):
		return "The projects folder " + path + " does not exist."
	case errors.Is(err, syscall.ENOTDIR):
		return "The projects folder " + path + " is a file, or is below one."
	case errors.Is(err, fs.ErrPermission):
		return "NightAgent runs as " + serviceAccount() + " and may not read and write the projects folder " + path + "."
	}
	return "NightAgent cannot use the projects folder " + path + "."
}
