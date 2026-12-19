package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const (
	maxScanIssues = 50
	// Staged and replaced folders live here, hidden from discovery and on the
	// same filesystem, so every step of a save is a rename.
	transactionsFolder = ".transactions"
	stagedSuffix       = ".new"
	replacedSuffix     = ".old"
)

// scanIssue describes an entry of the scheduled folder that cannot be a schedule.
type scanIssue struct {
	Entry string         `json:"entry"`
	Issue *scheduleError `json:"issue"`
}

func validScheduleID(id string) bool {
	return scheduleIDPattern.MatchString(id) && !reservedScheduleID.MatchString(id)
}

// scanSchedules reads every definition. A broken folder becomes a definition with
// an issue, so it never hides its healthy neighbours.
func scanSchedules(root string) (map[string]definition, []scanIssue, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, nil, err
	}
	found, issues := map[string]definition{}, []scanIssue{}
	report := func(entry, message string) {
		if len(issues) < maxScanIssues {
			issues = append(issues, scanIssue{Entry: safeEntryName(entry), Issue: newScheduleError(http.StatusConflict, "unsafe_definition", message)})
		}
	}
	for _, entry := range entries {
		id := entry.Name()
		if strings.HasPrefix(id, ".") {
			continue
		}
		if !validScheduleID(id) {
			report(id, "Use a folder named with lowercase letters, digits and dashes.")
			continue
		}
		d, err := readDefinition(root, id)
		if errors.Is(err, fs.ErrNotExist) { // Removed since the listing.
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		found[id] = d
		if d.Issue == nil && d.Protected != "" {
			report(id, d.Protected)
		}
	}
	return found, issues, nil
}

// safeEntryName escapes control characters and bounds the length for display.
func safeEntryName(name string) string {
	quoted := strconv.Quote(name)
	quoted = quoted[1 : len(quoted)-1]
	if len(quoted) > maxScheduleNameRunes {
		quoted = quoted[:maxScheduleNameRunes] + "..."
	}
	return quoted
}

// readDefinition loads one schedule folder. It returns fs.ErrNotExist when the
// folder is missing and reports anything unsafe inside it as an issue.
func readDefinition(root, id string) (definition, error) {
	dir := filepath.Join(root, id)
	info, err := os.Lstat(dir)
	if err != nil {
		return definition{}, err
	}
	if !info.IsDir() {
		return unsafeDefinition(id, "This entry is not a folder."), nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return unsafeDefinition(id, "The folder cannot be read."), nil
	}
	contents := map[string][]byte{}
	extra := ""
	for _, entry := range entries {
		name := entry.Name()
		// A save can always move a hidden file along, but not every hidden folder.
		if strings.HasPrefix(name, ".") && !entry.IsDir() {
			continue
		}
		if known := slices.Contains([]string{schedulePromptFile, scheduleSettingsFile, scheduleScriptFile}, name); !known {
			extra = fmt.Sprintf("Remove the unexpected entry %s before saving changes here.", safeEntryName(name))
			continue
		}
		content, err := readScheduleFile(filepath.Join(dir, name))
		if err != nil {
			return unsafeDefinition(id, name+" must be a readable regular file."), nil
		}
		contents[name] = content
	}
	d := parseDefinition(id, scheduleFiles{Prompt: contents[schedulePromptFile], Settings: contents[scheduleSettingsFile], Script: contents[scheduleScriptFile]})
	if d.Issue != nil && d.Issue.Code == "too_large" {
		d.Protected = d.Issue.Message
	}
	if extra != "" {
		d.Protected = extra
	}
	return d, nil
}

func unsafeDefinition(id, reason string) definition {
	return definition{
		ID: id, Protected: reason, Issue: newScheduleError(http.StatusConflict, "unsafe_definition", reason),
		Revision: scheduleRevision(id, scheduleFiles{Settings: []byte(reason)}),
	}
}

// readScheduleFile refuses links and special files, and reads just enough to
// notice a file over the limit.
func readScheduleFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return io.ReadAll(io.LimitReader(f, maxScheduleFileBytes+1))
}

// publishDefinition replaces a schedule folder as a whole. previous is the
// revision being replaced, or empty to create a new folder.
func publishDefinition(root, id string, files scheduleFiles, previous string) error {
	transactions := filepath.Join(root, transactionsFolder)
	live := filepath.Join(root, id)
	staged, replaced := filepath.Join(transactions, id+stagedSuffix), filepath.Join(transactions, id+replacedSuffix)
	if err := os.MkdirAll(transactions, 0750); err != nil {
		return err
	}
	if err := recoverTransactions(root); err != nil { // An earlier save may have failed halfway.
		return err
	}
	if exists(replaced) {
		return newScheduleError(http.StatusConflict, "unsafe_definition", "An earlier save of this schedule is unfinished. Keep what you need from its folders in "+transactionsFolder+", then remove them.")
	}
	defer func() {
		if !exists(replaced) { // Otherwise recovery would take this save for a published one.
			os.RemoveAll(staged)
		}
	}()
	if err := stageDefinition(staged, live, files); err != nil {
		return err
	}
	if previous == "" {
		return renameDurably(staged, live)
	}
	if err := swapFolders(staged, live, replaced, previous); err != nil {
		if !exists(live) {
			err = errors.Join(err, renameDurably(replaced, live))
		}
		return err
	}
	if err := discardReplaced(replaced, live); err != nil { // The save itself is complete.
		noteUnfinished(id, replaced, err)
	}
	return nil
}

// createDefinition adds a schedule folder from outside the service. The staged copy
// stays out of the transactions folder, which the service cleans up.
func createDefinition(root, id string, files scheduleFiles) error {
	live := filepath.Join(root, id)
	if exists(live) {
		return errIDExists()
	}
	staged, err := os.MkdirTemp(root, ".new-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staged)
	if err = stageDefinition(staged, live, files); err != nil {
		return err
	}
	return renameDurably(staged, live)
}

func swapFolders(staged, live, replaced, previous string) error {
	if err := renameDurably(live, replaced); err != nil {
		return err
	}
	// Someone may have edited the folder since its revision was checked.
	displaced, err := readDefinition(filepath.Dir(replaced), filepath.Base(replaced))
	if err != nil {
		return err
	}
	if scheduleRevision(filepath.Base(live), displaced.Files) != previous || displaced.Protected != "" {
		return errRevisionChanged()
	}
	return renameDurably(staged, live)
}

// discardReplaced removes the previous folder after its hidden entries, which are
// not part of a definition, have moved to the new one.
func discardReplaced(replaced, live string) error {
	entries, err := os.ReadDir(replaced)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			if err = os.Rename(filepath.Join(replaced, entry.Name()), filepath.Join(live, entry.Name())); err != nil {
				return err
			}
		}
	}
	return os.RemoveAll(replaced)
}

// stageDefinition writes the new folder with the permissions of the live one, so
// a save never locks out the people who share it.
func stageDefinition(staged, live string, files scheduleFiles) error {
	if err := os.RemoveAll(staged); err != nil {
		return err
	}
	if err := os.Mkdir(staged, 0750); err != nil {
		return err
	}
	for _, file := range files.byName() {
		if file.content == nil {
			continue
		}
		if err := atomic(filepath.Join(staged, file.name), file.content, modeOf(filepath.Join(live, file.name), 0640)); err != nil {
			return err
		}
	}
	return os.Chmod(staged, modeOf(live, modeOf(staged, 0750)))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func modeOf(path string, fallback os.FileMode) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return fallback
	}
	return info.Mode() & (os.ModePerm | os.ModeSetgid)
}

func errIDExists() *scheduleError {
	return newScheduleError(http.StatusConflict, "id_exists", "A schedule with this ID already exists.").at("id")
}

func errRevisionChanged() *scheduleError {
	return newScheduleError(http.StatusPreconditionFailed, "revision_changed", "This schedule changed since it was opened.")
}

func renameDurably(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	return errors.Join(syncDir(filepath.Dir(from)), syncDir(filepath.Dir(to)))
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// recoverTransactions finishes saves that a crash interrupted. A save that cannot
// be finished stays where it is and only affects its own schedule.
func recoverTransactions(root string) error {
	transactions := filepath.Join(root, transactionsFolder)
	entries, err := os.ReadDir(transactions)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(strings.TrimSuffix(entry.Name(), stagedSuffix), replacedSuffix)
		if err := recoverTransaction(filepath.Join(root, id), filepath.Join(transactions, id)); err != nil {
			noteUnfinished(id, filepath.Join(transactions, entry.Name()), err)
		}
	}
	return nil
}

// noteUnfinished writes schedule.save_unfinished for a folder of a save that
// stays behind.
func noteUnfinished(id, folder string, err error) {
	events.emit(scheduleSaveUnfinished, where{Schedule: id}, "An interrupted save of the schedule "+id+" could not be finished or cleaned up: "+err.Error(), fields{"folder": folder, "err": err})
}

// recoverTransaction restores the old folder if the new one was never published,
// and discards it otherwise.
func recoverTransaction(live, transaction string) error {
	staged, replaced := transaction+stagedSuffix, transaction+replacedSuffix
	if exists(replaced) {
		settle := discardReplaced
		switch {
		case !exists(live):
			settle = renameDurably
		case exists(staged): // Someone wrote the folder again, so the old one is the only copy.
			return errors.New("the folder was written again since, so both versions stay in " + filepath.Dir(transaction))
		}
		if err := settle(replaced, live); err != nil {
			return err
		}
	}
	return os.RemoveAll(staged)
}
