package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The folders of the settings: where each one is, what is there, and what is
// wrong with it. The page, a save and doctor use the same check.

// checkedFolders are the folders of the section folders, the Data folder first.
var checkedFolders = []string{"share", "inbox", "scheduled", "context", "results", "responses", "logs", "archive", "projects"}

// usedFolders are the checkedFolders without a projects folder that nobody chose.
func usedFolders(s *settings) []string {
	if projectsFolderChosen(s) {
		return checkedFolders
	}
	return slices.DeleteFunc(slices.Clone(checkedFolders), func(key string) bool { return key == "projects" })
}

// folderNames are the names on the Settings page.
var folderNames = map[string]string{
	"share": "Data folder", "inbox": "Inbox", "scheduled": "Schedules", "context": "Shared context",
	"results": "Results", "responses": "Reports", "logs": "NightAgent’s logs", "archive": "History",
	"projects": "Projects folder",
}

const (
	folderReady     = "ready"
	folderMissing   = "missing"
	folderReadOnly  = "read_only"
	folderNotFolder = "not_folder"
	folderDenied    = "denied"     // NightAgent may not open it
	folderNoAnswer  = "no_answer"  // the disk or its server does not respond
	folderOff       = "off"        // no path, so the folder is not used
	folderOffVolume = "off_volume" // in a container, but lost with it

	folderCheckNames = 1000
	folderSlow       = 500 * time.Millisecond
)

// folderCheckTime is how long one look at a folder may take. Tests shorten it.
var folderCheckTime = 2 * time.Second

// folderIssue is one sentence about a folder. An error stops a save that
// changes the folder; a warning does not.
type folderIssue struct {
	Level string `json:"level"` // error or warning
	Text  string `json:"text"`
}

// folderReport is one folder as the page shows it.
type folderReport struct {
	Key         string        `json:"key"`
	Value       string        `json:"value"`
	Path        string        `json:"path"`
	InUse       string        `json:"in_use,omitempty"` // the path until the restart, when it differs
	Environment string        `json:"environment,omitempty"`
	State       string        `json:"state"`
	Entries     int           `json:"entries"`
	MoreEntries bool          `json:"more_entries,omitempty"`
	FreeBytes   uint64        `json:"free_bytes,omitempty"`
	Network     string        `json:"network,omitempty"`
	OtherDisk   bool          `json:"other_disk,omitempty"` // not the disk of the Data folder
	CanCreate   bool          `json:"can_create,omitempty"`
	Issues      []folderIssue `json:"issues"`
}

// folderChange is what a save does to one folder.
type folderChange struct {
	Key         string `json:"key"`
	From        string `json:"from"`
	To          string `json:"to"`
	Follows     bool   `json:"follows,omitempty"` // it moves only because the Data folder does
	Creates     bool   `json:"creates,omitempty"`
	Stays       int    `json:"stays"` // entries that remain in the old folder
	MoreEntries bool   `json:"more_entries,omitempty"`
}

type foldersView struct {
	Account   string         `json:"account"`
	Restart   string         `json:"restart,omitempty"`
	Container *containerView `json:"container"`
	Folders   []folderReport `json:"folders"`
	Changes   []folderChange `json:"changes"`
	Problem   string         `json:"problem,omitempty"` // a rule about something else than one folder
}

// folderPath is the full path of a folder, or "" for a context that is off.
func folderPath(s *settings, key string) string {
	switch {
	case key == "share":
		return absolutePath(s.path(s.str("folders", "share")))
	case key == "context" && s.str("folders", "context") == "":
		return ""
	}
	return absolutePath(s.folder(key))
}

// folderFacts is what a look at a path found.
type folderFacts struct {
	path      string
	real      string // with links resolved
	link      bool   // the path itself is a link, not a folder above it
	state     string
	entries   int
	more      bool
	free      uint64
	device    uint64
	took      time.Duration
	creatable bool // missing, and its nearest folder can be written to
	marked    bool // it has the mark of a projects folder
	filled    bool // it has more than such a mark
}

// lookAtFolder looks at a path without changing anything there.
func lookAtFolder(path string) folderFacts {
	started := time.Now()
	facts := folderFacts{path: path, real: resolvedFolder(path)}
	if own, err := os.Lstat(path); err == nil {
		facts.link = own.Mode()&fs.ModeSymlink != 0
	}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		facts.state, facts.creatable = folderMissing, folderCreatable(path)
	case errors.Is(err, syscall.ENOTDIR), err == nil && !info.IsDir():
		facts.state = folderNotFolder
	case err != nil:
		facts.state = folderDenied
	default:
		facts.state = facts.read(path, info)
	}
	facts.took = time.Since(started)
	return facts
}

const (
	mayRead  = 4 | 1 // to list a folder and to open what is in it
	mayWrite = 2 | 1
)

func (f *folderFacts) read(path string, info fs.FileInfo) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		f.device = uint64(stat.Dev)
	}
	var disk syscall.Statfs_t
	if syscall.Statfs(path, &disk) == nil {
		f.free = uint64(disk.Bsize) * uint64(disk.Bavail)
	}
	if syscall.Access(path, mayRead) != nil {
		return folderDenied
	}
	dir, err := os.Open(path)
	if err != nil {
		return folderDenied
	}
	defer func() { _ = dir.Close() }()
	names, err := dir.Readdirnames(folderCheckNames + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return folderDenied
	}
	mark, err := os.Lstat(filepath.Join(path, projectsMark))
	f.marked = err == nil && mark.Mode().IsRegular()
	f.filled = slices.ContainsFunc(names, notProjectsMark)
	f.entries, f.more = min(len(names), folderCheckNames), len(names) > folderCheckNames
	if syscall.Access(path, mayWrite) != nil {
		return folderReadOnly
	}
	return folderReady
}

// folderCreatable says whether the nearest folder above a missing path can be
// written to. A link to nothing is in the way of a new folder.
func folderCreatable(path string) bool {
	if _, err := os.Lstat(path); err == nil {
		return false
	}
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		info, err := os.Stat(parent)
		if err == nil {
			return info.IsDir() && syscall.Access(parent, mayWrite) == nil
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(parent) == parent {
			return false
		}
	}
}

// folderChecks bounds the looks at folders that a person can type.
var folderChecks = &folderGate{max: 64}

// lookAtFolders looks at all paths at once and waits for each no longer than
// folderCheckTime, because a network share can block for good.
func lookAtFolders(ctx context.Context, paths []string) map[string]folderFacts {
	ctx, cancel := context.WithTimeout(ctx, folderCheckTime)
	defer cancel()
	found := make([]folderFacts, len(paths))
	var wait sync.WaitGroup
	for i, path := range paths {
		wait.Add(1)
		go func() {
			defer wait.Done()
			var facts folderFacts
			err := folderChecks.answer(ctx, "check "+path, func() error { facts = lookAtFolder(path); return nil })
			if err != nil { // facts belongs to the check, which can still run.
				found[i] = folderFacts{path: path, real: path, state: folderNoAnswer}
				return
			}
			found[i] = facts
		}()
	}
	wait.Wait()
	result := map[string]folderFacts{}
	for _, facts := range found {
		result[facts.path] = facts
	}
	return result
}

// checkFolders describes the folders of s. before are the saved settings, which
// the changes are compared with, and running are those in use.
func checkFolders(ctx context.Context, s, before, running *settings) foldersView {
	paths := []string{}
	for _, item := range []*settings{s, before, running} {
		for _, key := range checkedFolders {
			if path := folderPath(item, key); path != "" && !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	facts := lookAtFolders(ctx, paths)
	secrets := secretFolders(s)
	mounts := mountPoints()
	view := foldersView{Account: serviceAccount(), Container: containerOf(s), Folders: []folderReport{}, Changes: []folderChange{}}
	view.Restart = restartCommand(view.Container)
	places := folderPlaces(ctx, s)
	for _, key := range checkedFolders {
		path := folderPath(s, key)
		report := folderReport{Key: key, Value: s.str("folders", key), Path: path, Environment: s.env["folders."+key], State: folderOff, Issues: []folderIssue{}}
		if used := folderPath(running, key); used != path && used != "" {
			report.InUse = used
		}
		if path != "" {
			found := facts[path]
			report.State, report.Entries, report.MoreEntries, report.FreeBytes = found.state, found.entries, found.more, found.free
			_, refused := placeOf(places, found.real)
			report.CanCreate = found.state == folderMissing && found.creatable && refused == nil
			data := facts[folderPath(s, "share")]
			report.OtherDisk = key != "share" && found.device != 0 && data.device != 0 && found.device != data.device
			if mount, ok := mountOf(mounts, found.real); ok {
				report.Network = networkType(mount.Type)
			}
			if slices.ContainsFunc(secrets, func(secret string) bool { return contains(secret, found.real) }) {
				report.State, report.Entries, report.MoreEntries, report.CanCreate = folderDenied, 0, false, false
				report.Issues = append(report.Issues, folderIssue{"error", "This folder holds keys for NightAgent. Choose another folder."})
			} else {
				// A folder inside a Data folder that is not on a volume says nothing
				// new, unless this save chooses it.
				chosen := key == "share" || s.str("folders", key) != before.str("folders", key)
				if c := view.Container; c != nil && !c.onVolume(found.real) && (chosen || !contains(data.real, found.real)) {
					report.State, report.CanCreate = folderOffVolume, false
				}
				report.Issues = append(pathIssues(key, found, report, view), overlapIssues(s, key, facts)...)
				if key == "projects" { // A save does not make it. The first project in it does.
					report.CanCreate = false
					if found.filled && !found.marked {
						report.Issues = append(report.Issues, folderIssue{"error", fmt.Sprintf("%s is not empty, and NightAgent did not make it. Choose an empty folder or a new name.", found.path)})
					}
				}
				if used := folderPath(running, "archive"); key == "archive" && path != used && facts[used].real != found.real && contains(facts[used].real, found.real) {
					report.Issues = append(report.Issues, folderIssue{"error", fmt.Sprintf("It is inside the History folder in use, %s, and NightAgent copies that one here. Choose a folder outside it.", used)})
				}
			}
		}
		if key == "projects" && !projectsFolderUsed(s, facts) {
			report.Issues = []folderIssue{}
		}
		view.Folders = append(view.Folders, report)
	}
	for i, key := range checkedFolders {
		from, to := folderPath(before, key), folderPath(s, key)
		if from == to {
			continue
		}
		follows := before.str("folders", key) == s.str("folders", key)
		if key == "projects" && follows && facts[from].state == folderMissing {
			continue
		}
		view.Changes = append(view.Changes, folderChange{
			Key: key, From: from, To: to, Follows: follows, Creates: view.Folders[i].CanCreate,
			Stays: facts[from].entries, MoreEntries: facts[from].more,
		})
	}
	return view
}

// projectsFolderUsed says whether the projects folder counts as a folder of
// NightAgent: somebody chose it, or NightAgent has put its mark there.
func projectsFolderUsed(s *settings, facts map[string]folderFacts) bool {
	return projectsFolderChosen(s) || facts[folderPath(s, "projects")].marked
}

// mustWrite are the folders that no run works without.
var mustWrite = []string{"inbox", "results", "responses", "archive"}

// noLink are the folders that are opened only when they are not a link.
var noLink = []string{"context", "archive"}

// pathIssues says what is wrong with the path of one folder by itself.
func pathIssues(key string, found folderFacts, report folderReport, view foldersView) []folderIssue {
	issues := []folderIssue{}
	add := func(level, text string, args ...any) {
		issues = append(issues, folderIssue{Level: level, Text: fmt.Sprintf(text, args...)})
	}
	writing := "warning"
	if slices.Contains(mustWrite, key) {
		writing = "error"
	}
	switch report.State {
	case folderOffVolume:
		add("error", "%s is not on a volume of the container. Files there are lost when the container is made again.%s", found.path, view.Container.volumeHint())
	case folderNotFolder:
		add("error", "%s is a file, or is below one. Choose a folder.", found.path)
	case folderDenied:
		add("error", "NightAgent runs as %s and may not open %s. Give that account access, or choose another folder.", view.Account, found.path)
	case folderNoAnswer:
		add("error", "%s does not answer. Check that the disk or the network share is there.", found.path)
	case folderReadOnly:
		if key != "context" {
			add(writing, "NightAgent runs as %s and may not write to %s. Give that account write access, or choose another folder.", view.Account, found.path)
		}
	case folderMissing:
		if !report.CanCreate {
			add("error", "%s does not exist, and NightAgent cannot create it there. Create it yourself and give %s write access.", found.path, view.Account)
		}
	}
	if found.link && slices.Contains(noLink, key) && (found.state == folderReady || found.state == folderReadOnly) {
		add("error", "%s is a link, which NightAgent does not follow here. Choose the folder itself: %s.", found.path, found.real)
	}
	if report.Network != "" && found.took > folderSlow {
		add("warning", "This network share (%s) took %.1f s to answer. Every run waits for it.", report.Network, found.took.Seconds())
	}
	return issues
}

// mustBeApart says whether NightAgent uses key only while it is neither inside
// other nor around it. See checkScheduledFolder, checkedContextFolder and
// checkedProjectsFolder. overlapIssues asks about the projects folder only when
// it is in use.
func mustBeApart(s *settings, key, other string) bool {
	runs := slices.Contains(shareFolders, other)
	switch key {
	case "scheduled":
		return runs && s.flag("recurring", "enabled")
	case "context":
		return (runs || other == "scheduled") && (s.contextSet || s.env["folders.context"] != "")
	case "projects":
		return true
	}
	return false
}

// overlapIssues says which other folders are the same as this one, inside it
// or around it. Only the Data folder may hold others. A projects folder that is
// not in use overlaps nothing.
func overlapIssues(s *settings, key string, facts map[string]folderFacts) []folderIssue {
	var issues []folderIssue
	own, data := facts[folderPath(s, key)], facts[folderPath(s, "share")]
	others := checkedFolders[1:]
	if !projectsFolderUsed(s, facts) {
		others = slices.DeleteFunc(slices.Clone(others), func(other string) bool { return other == "projects" })
	}
	if key == "share" {
		for _, other := range others {
			path := folderPath(s, other)
			switch real := facts[path].real; {
			case filepath.IsAbs(s.str("folders", other)) && real == own.real:
				issues = append(issues, folderIssue{"error", folderNames[other] + " uses this folder itself. Choose a folder that is around it, or another one."})
			case other == "projects" && real != own.real && contains(real, own.real):
				issues = append(issues, folderIssue{"error", fmt.Sprintf("It is inside the projects folder, %s. Keep them apart.", path)})
			}
		}
		return issues
	}
	if own.real == data.real {
		return append(issues, folderIssue{"error", "This is the Data folder itself. Choose a folder of its own for " + folderNames[key] + "."})
	}
	if key == "projects" && contains(own.real, data.real) {
		issues = append(issues, folderIssue{"error", fmt.Sprintf("The Data folder, %s, is inside it. Keep them apart.", data.path)})
	}
	level := func(other string) string {
		if mustBeApart(s, key, other) || mustBeApart(s, other, key) {
			return "error"
		}
		return "warning"
	}
	for _, other := range others {
		path := folderPath(s, other)
		if other == key || path == "" {
			continue
		}
		place, holds := "folder of "+folderNames[other], contains
		if other == "projects" {
			place = "projects folder"
		}
		if key == "projects" || other == "projects" { // As checkedProjectsFolder compares them.
			holds = containsFold
		}
		switch real := facts[path].real; {
		case real == own.real:
			issues = append(issues, folderIssue{"error", fmt.Sprintf("%s uses this folder too. Each needs its own.", folderNames[other])})
		case holds(real, own.real):
			issues = append(issues, folderIssue{level(other), fmt.Sprintf("It is inside the %s, %s. Keep them apart.", place, path)})
		case holds(own.real, real):
			issues = append(issues, folderIssue{level(other), fmt.Sprintf("The %s, %s, is inside it. Keep them apart.", place, path)})
		}
	}
	return issues
}

var folderKey = regexp.MustCompile(`folders\.([a-z]+)`)

// refuse adds what the rules of the settings say about the draft, unless a
// folder that the draft changes says already what is wrong.
func (view *foldersView) refuse(err error) {
	if err == nil {
		return
	}
	for i, report := range view.Folders {
		if report.problem() != "" && slices.ContainsFunc(view.Changes, func(change folderChange) bool { return change.Key == view.Folders[i].Key }) {
			return
		}
	}
	view.Problem = folderKey.ReplaceAllStringFunc(err.Error(), func(key string) string {
		return cmp.Or(folderNames[strings.TrimPrefix(key, "folders.")], key)
	})
}

func (r folderReport) problem() string {
	for _, issue := range r.Issues {
		if issue.Level == "error" {
			return issue.Text
		}
	}
	return ""
}

// serviceAccount names the account that NightAgent runs as.
func serviceAccount() string {
	id := strconv.Itoa(os.Geteuid())
	account, err := user.LookupId(id)
	if err != nil || strings.TrimSpace(account.Username) == "" {
		return "user " + id
	}
	return account.Username
}

// restartCommand is how to restart this installation, or "" when NightAgent
// cannot know. systemd gives every service an INVOCATION_ID.
func restartCommand(c *containerView) string {
	switch {
	case c != nil && c.Runtime == "Docker":
		return "docker compose restart nightagent"
	case c == nil && os.Getenv("INVOCATION_ID") != "":
		return "sudo systemctl restart nightagent"
	}
	return ""
}
