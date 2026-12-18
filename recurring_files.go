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
		if strings.HasPrefix(name, ".") {
			continue
		}
		if known := slices.Contains([]string{schedulePromptFile, scheduleSettingsFile, scheduleScriptFile}, name); !known {
			extra = fmt.Sprintf("Remove the unexpected file %s before saving changes here.", safeEntryName(name))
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
	defer os.RemoveAll(staged)
	if err := stageDefinition(staged, live, files); err != nil {
		return err
	}
	if previous == "" {
		return renameDurably(staged, live)
	}
	if err := renameDurably(live, replaced); err != nil {
		return err
	}
	// Someone may have edited the folder since its revision was checked.
	displaced, err := readDisplaced(transactions, id)
	if err == nil && (displaced.Revision != previous || displaced.Protected != "") {
		err = errRevisionChanged()
	}
	if err == nil {
		err = renameDurably(staged, live)
	}
	if err != nil {
		return errors.Join(err, renameDurably(replaced, live))
	}
	return discardReplaced(replaced, live)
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

func stageDefinition(staged, live string, files scheduleFiles) error {
	if err := os.RemoveAll(staged); err != nil {
		return err
	}
	mode := os.FileMode(0750)
	if info, err := os.Stat(live); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.Mkdir(staged, 0750); err != nil {
		return err
	}
	for _, file := range files.byName() {
		if file.content == nil {
			continue
		}
		if err := atomic(filepath.Join(staged, file.name), file.content, 0640); err != nil {
			return err
		}
	}
	return os.Chmod(staged, mode)
}

// readDisplaced reads a replaced folder under its original ID, so its revision
// can be compared with the one it had before the move.
func readDisplaced(transactions, id string) (definition, error) {
	d, err := readDefinition(transactions, id+replacedSuffix)
	if err != nil {
		return definition{}, err
	}
	d.Revision = scheduleRevision(id, d.Files)
	return d, nil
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

// recoverTransactions finishes saves that a crash interrupted. If the new folder
// was published, the old one is discarded. Otherwise the old one is restored.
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
		path := filepath.Join(transactions, entry.Name())
		if id, replaced := strings.CutSuffix(entry.Name(), replacedSuffix); replaced {
			live := filepath.Join(root, id)
			if _, err = os.Lstat(live); errors.Is(err, fs.ErrNotExist) {
				err = renameDurably(path, live)
			} else {
				err = discardReplaced(path, live)
			}
			if err != nil {
				return err
			}
			continue
		}
		if err = os.RemoveAll(path); err != nil {
			return err
		}
	}
	return nil
}
