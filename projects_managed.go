package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// The projects folder, folders.projects, is where NightAgent will make and
// delete the folders of projects. openManagedRoot and managedRoot decide
// whether it may touch that folder at all.

const (
	// projectsMark is the file in the projects folder that shows whose folder
	// it is. It holds the id that projects.json has as managed_root_id.
	projectsMark = ".nightagent-projects"
	// projectsMarkNew is the mark while it is written.
	projectsMarkNew = projectsMark + ".new"
)

// projectsRootID is the form of the id: 16 bytes as small hex digits.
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
}

func projectsRules(s *settings) []projectsRule {
	rules := []projectsRule{
		{folderPath(s, "share"), true, "must be a folder of its own, not folders.share or a folder around it"},
		{configFolder(s), true, "must not be the folder of the configuration file or a folder around it"},
	}
	for _, key := range checkedFolders {
		if path := folderPath(s, key); path != "" && key != "share" && key != "projects" {
			rules = append(rules, projectsRule{path, false, "must be separate from folders." + key})
		}
	}
	for _, path := range secretFolders(s) {
		rules = append(rules, projectsRule{path, false, "must be separate from the folder that holds keys for NightAgent"})
	}
	return rules
}

// checkedProjectsFolder is the full path of the projects folder when it is
// apart from the other folders, compared as written and with links resolved.
func checkedProjectsFolder(s *settings) (string, error) {
	return projectsFolderApart(s, projectsRules(s))
}

func projectsFolderApart(s *settings, rules []projectsRule) (string, error) {
	if s.str("folders", "projects") == "" {
		return "", errors.New("folders.projects must name a folder")
	}
	own := folderPath(s, "projects")
	paths := []string{own}
	for _, rule := range rules {
		paths = append(paths, rule.path)
	}
	real := resolvedAll(paths)
	for _, rule := range rules {
		around := containsFold(own, rule.path) || containsFold(real[own], real[rule.path])
		inside := containsFold(rule.path, own) || containsFold(real[rule.path], real[own])
		if around || inside && !rule.inside {
			return "", errors.New("folders.projects " + rule.text)
		}
	}
	return own, nil
}

// resolvedAll is resolvedInTime for all paths at once, so that many folders on
// a share that does not answer take no longer than one.
func resolvedAll(paths []string) map[string]string {
	real := make([]string, len(paths))
	var wait sync.WaitGroup
	for i, path := range paths {
		wait.Go(func() { real[i] = resolvedInTime(path) })
	}
	wait.Wait()
	result := make(map[string]string, len(paths))
	for i, path := range paths {
		result[path] = real[i]
	}
	return result
}

// managedFolder is the path of the projects folder for a use of it. Then the
// rules hold for the default folder too, and also for the folders of sources.
func managedFolder(s *settings) (string, error) {
	rules := projectsRules(s)
	for _, config := range s.sourceList() {
		for _, item := range sourcePaths(config, s) {
			rules = append(rules, projectsRule{absolutePath(item.path), false, "must be separate from sources." + item.id + "." + item.key})
		}
	}
	path, err := projectsFolderApart(s, rules)
	if err != nil {
		return "", rootUnavailable(fmt.Sprintf("The projects folder %s cannot be used: %v. Choose another folder for it in the settings.", folderPath(s, "projects"), err), err)
	}
	return path, nil
}

var (
	errMarkMissing  = errors.New("the mark of the projects folder is missing")
	errMarkDamaged  = errors.New("the mark of the projects folder is damaged")
	errMarkOther    = errors.New("the projects folder has the mark of another list")
	errRootNotEmpty = errors.New("the projects folder has files and no mark")
	errRootTaken    = errors.New("the projects folder has files and a mark that no list knows")
)

// openManagedRoot opens the projects folder for a change, when its mark has the
// id of projects.json. It writes nothing. The caller works only through the
// root, so that it stays in the folder that was checked, and closes it.
//
// The disk of the folder may not answer, so callers run this and managedRoot
// inside inFolderTime. A call that is late can still end after that. When it
// made the mark, the next managedRoot takes that mark.
func openManagedRoot(s *settings, id string) (*os.Root, error) {
	path, err := managedFolder(s)
	if err != nil {
		return nil, err
	}
	root, err := openRootFolder(path)
	if err != nil {
		return nil, knownRootRefused(path, err)
	}
	found, err := readProjectsMark(root)
	if err == nil && found != id {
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
// never replaced.
func managedRoot(s *settings, disk projectsDisk) (*os.Root, projectsDisk, error) {
	if disk.RootID != "" {
		root, err := openManagedRoot(s, disk.RootID)
		return root, disk, err
	}
	path, err := managedFolder(s)
	if err != nil {
		return nil, disk, err
	}
	if err = os.MkdirAll(path, 0750); err != nil {
		return nil, disk, newRootRefused(path, err)
	}
	root, err := openRootFolder(path)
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

// openRootFolder looks before it opens, because the open of a pipe in the place
// of the folder would wait for a writer.
func openRootFolder(path string) (*os.Root, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: path, Err: syscall.ENOTDIR}
	}
	return os.OpenRoot(path)
}

// readProjectsMark returns the id in the mark. Only a regular file is a mark,
// and what is read is the file that was looked at, also when the name changes
// meanwhile.
func readProjectsMark(root *os.Root) (string, error) {
	before, err := root.Lstat(projectsMark)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errMarkMissing
	case err != nil:
		return "", err
	case !before.Mode().IsRegular():
		return "", errMarkDamaged
	}
	file, err := root.OpenFile(projectsMark, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	after, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(before, after) {
		return "", errMarkDamaged
	}
	content, err := io.ReadAll(io.LimitReader(file, 64))
	if err != nil {
		return "", err
	}
	id, whole := strings.CutSuffix(string(content), "\n")
	if !whole || !projectsRootID.MatchString(id) {
		return "", errMarkDamaged
	}
	return id, nil
}

// firstProjectsMark returns the id of a folder that no list knows yet. It makes
// the mark in an empty folder. A good mark that is alone was made by a call
// that ended before the list was saved, so it is taken.
func firstProjectsMark(root *os.Root) (string, error) {
	files, err := hasOtherFiles(root)
	if err != nil {
		return "", err
	}
	_, err = readProjectsMark(root)
	missing := errors.Is(err, errMarkMissing)
	switch {
	case files && missing:
		return "", errRootNotEmpty
	case files:
		return "", errRootTaken
	case missing:
		err = writeProjectsMark(root)
	}
	if err != nil {
		return "", err
	}
	// A mark that is taken may not be on the disk yet either.
	if err = syncRoot(root); err != nil {
		return "", err
	}
	return readProjectsMark(root)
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
	return slices.ContainsFunc(names, func(name string) bool { return name != projectsMark && name != projectsMarkNew }), nil
}

// writeProjectsMark makes a mark with a new id. The name of the mark appears
// only when the whole file is on the disk.
func writeProjectsMark(root *os.Root) error {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return err
	}
	if err := root.Remove(projectsMarkNew); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := root.OpenFile(projectsMarkNew, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = file.WriteString(hex.EncodeToString(id) + "\n")
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return root.Rename(projectsMarkNew, projectsMark)
}

func syncRoot(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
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
	case errors.Is(err, fs.ErrNotExist):
		return "The projects folder " + path + " does not exist."
	case errors.Is(err, syscall.ENOTDIR):
		return "The projects folder " + path + " is a file, or is below one."
	case errors.Is(err, fs.ErrPermission):
		return "NightAgent runs as " + serviceAccount() + " and may not read and write the projects folder " + path + "."
	}
	return "NightAgent cannot use the projects folder " + path + "."
}
